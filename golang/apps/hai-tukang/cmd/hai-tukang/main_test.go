package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wargasipil/hai-tukang/internal/accounts"
	"github.com/wargasipil/hai-tukang/internal/db"
	"github.com/wargasipil/hai-tukang/internal/photos"
)

// run runs the command line, returning what it wrote.
func run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := root(strings.NewReader(""), &out).Run(context.Background(), append([]string{"hai-tukang"}, args...))
	return out.String(), err
}

func TestHelpListsTheCommands(t *testing.T) {
	out, err := run(t, "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"serve", "migrate", "admin", "dev"} {
		if !strings.Contains(out, c) {
			t.Errorf("help has no %s:\n%s", c, out)
		}
	}
	out, err = run(t, "dev", "--help")
	if err != nil || !strings.Contains(out, "run") {
		t.Fatalf("dev --help = %q, %v; want its run command", out, err)
	}
}

// Missing flags are refused before any database is opened.
func TestCommandsNeedTheirFlags(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"admin", "create", "--database-url", "postgres://nowhere.invalid/x", "--name", "Pemilik"}, "phone"},
		{[]string{"migrate", "status"}, "database-url"},
		{[]string{"migrate", "down", "--yes"}, "database-url"},
	} {
		os.Unsetenv("DATABASE_URL")
		if _, err := run(t, c.args...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: error %v, want one about %s", c.args, err, c.want)
		}
	}
}

// scratchDatabase is an empty database next to the test database, dropped
// after the test.
func scratchDatabase(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("HAI_TUKANG_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set HAI_TUKANG_TEST_DATABASE_URL to a disposable Hai Tukang test database")
	}
	ctx := context.Background()
	admin, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(admin) })
	name := fmt.Sprintf("hai_tukang_cli_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)") })
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

func TestMigrateUpStatusAndDown(t *testing.T) {
	dsn := scratchDatabase(t)
	step := func(want string, args ...string) string {
		t.Helper()
		out, err := run(t, append(args, "--database-url", dsn)...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		if !strings.Contains(out, want) {
			t.Fatalf("%v wrote:\n%s\nwant %q", args, out, want)
		}
		return out
	}
	step("pending           001_create_accounts.sql", "migrate", "status")
	out := step("applied  015_orders.sql", "migrate")
	if n := strings.Count(out, "applied "); n != 15 {
		t.Fatalf("migrate applied %d, want 15:\n%s", n, out)
	}
	step("nothing to apply: the database is at version 15", "migrate", "up")

	// Down without --yes only says what it would undo.
	out, err := run(t, "migrate", "down", "--database-url", dsn)
	if err == nil || !strings.Contains(out, "015_orders.sql") || strings.Contains(out, "014_") {
		t.Fatalf("migrate down without --yes: %v\n%s\nwant a refusal naming only 015", err, out)
	}
	step("015_orders.sql", "migrate", "status")
	if out := step("undone   015_orders.sql", "migrate", "down", "--yes"); strings.Contains(out, "014_") {
		t.Fatalf("one step down undid more:\n%s", out)
	}
	if out := step("015_orders.sql", "migrate", "status"); !strings.Contains(out, "pending           015_orders.sql") {
		t.Fatalf("status after down:\n%s", out)
	}
	out = step("undone   001_create_accounts.sql", "migrate", "down", "--to", "0", "--yes")
	if n := strings.Count(out, "undone "); n != 14 {
		t.Fatalf("down --to 0 undid %d, want 14:\n%s", n, out)
	}
	step("applied  001_create_accounts.sql", "migrate")
}

func TestServeAnswersAndStopsWhenAsked(t *testing.T) {
	dsn := scratchDatabase(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gdb, err := openMigrated(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(gdb)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	photosDir := t.TempDir()
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, gdb, ln, serverOptions{
			pushContact: "mailto:test@localhost", googleClientID: "client-123.apps.googleusercontent.com", googleVerifier: oneGoogleAccount{},
			photosDir: photosDir,
		})
	}()
	var res *http.Response
	for deadline := time.Now().Add(10 * time.Second); ; {
		if res, err = http.Get("http://" + ln.Addr().String() + "/healthz"); err == nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("GET /healthz = %v, %v; want 200", res, err)
	}
	res.Body.Close()
	// The Google client ID reaches the sign-in screen.
	res, err = http.Post("http://"+ln.Addr().String()+"/haitukang.v1.AccountService/GetSignInOptions", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !strings.Contains(string(body), `"googleClientId":"client-123.apps.googleusercontent.com"`) {
		t.Fatalf("GetSignInOptions = %s, want the Google client ID", body)
	}
	// Sign-in with Google is on, checking tokens with the verifier.
	res, err = http.Post("http://"+ln.Addr().String()+"/haitukang.v1.AccountService/SignInWithGoogle", "application/json", strings.NewReader(`{"idToken":"good"}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"fullName":"Ayu Lestari"`) {
		t.Fatalf("SignInWithGoogle = %d %s, want Google's name for a new account", res.StatusCode, body)
	}
	// Product photos are served from the photos folder.
	key := photos.NewKey()
	if err := os.WriteFile(filepath.Join(photosDir, key), []byte("jpeg"), 0o644); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]int{photos.URL(key): 200, photos.URL(photos.NewKey()): 404} {
		res, err := http.Get("http://" + ln.Addr().String() + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != want || want == 200 && string(body) != "jpeg" {
			t.Fatalf("GET %s = %d %q, want %d", path, res.StatusCode, body, want)
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve after its context ended: %v, want nil", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop")
	}
}

// oneGoogleAccount knows one Google account, with the token "good".
type oneGoogleAccount struct{}

func (oneGoogleAccount) Verify(_ context.Context, token string) (accounts.GoogleIdentity, error) {
	if token != "good" {
		return accounts.GoogleIdentity{}, accounts.ErrInvalidGoogleToken
	}
	return accounts.GoogleIdentity{Subject: fmt.Sprintf("serve-test-%d", time.Now().UnixNano()), Email: "ayu@example.com", Name: "Ayu Lestari"}, nil
}
