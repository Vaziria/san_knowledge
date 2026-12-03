package e2e

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/wargasipil/san_remote"
	workertestv1 "github.com/wargasipil/san_remote/gen/san/remote/workertest/v1"
	"github.com/wargasipil/san_remote/gen/san/remote/workertest/v1/workertestv1connect"
	"github.com/wargasipil/san_remote/server"
)

// TestWorkerServices calls worker services end to end: Go code -> a server
// whose mux has an app route and San Remote mounted under /san_remote ->
// the hub -> Attach -> the real extension's service worker in Playwright's
// Chromium -> Reply pieces -> Go. It needs a TEST build of the extension
// (it serves WorkerTestService and attaches to this test's server, never to
// San Remote on 7476), node, and the extension's npm install (playwright-core):
//
//	cd golang/packages/san_remote/extension
//	VITE_DEFAULT_SERVER=http://127.0.0.1:7586/san_remote VITE_TEST_SERVICES=1 npx vite build --outDir <dir> --emptyOutDir
//	cd ../../../apps/san_remote
//	SAN_REMOTE_WORKER_E2E=1 SAN_REMOTE_E2E_EXTENSION=<dir> go test -run TestWorkerServices -v -timeout 5m ./e2e
//
// SAN_REMOTE_E2E_ADDR changes the server's address (default 127.0.0.1:7586;
// it must match the build's VITE_DEFAULT_SERVER), and
// SAN_REMOTE_E2E_CHROMIUM names another chrome.exe for Playwright.
func TestWorkerServices(t *testing.T) {
	if os.Getenv("SAN_REMOTE_WORKER_E2E") != "1" {
		t.Skip("worker services end to end: set SAN_REMOTE_WORKER_E2E=1 and SAN_REMOTE_E2E_EXTENSION=<test build>")
	}
	dist := os.Getenv("SAN_REMOTE_E2E_EXTENSION")
	if dist == "" {
		t.Fatal("SAN_REMOTE_E2E_EXTENSION must name the unpacked test build of the extension")
	}
	addr := os.Getenv("SAN_REMOTE_E2E_ADDR")
	if addr == "" {
		addr = "127.0.0.1:7586"
	}
	if _, port, _ := net.SplitHostPort(addr); port == "7476" || port == "7478" || !strings.HasPrefix(addr, "127.0.0.1:") {
		t.Fatalf("%s: use a loopback port of the test's own, never San Remote's", addr)
	}

	// The app's server: its own route, and San Remote under a prefix (the
	// user, 2026-12-03: "a").
	hub := server.NewHub(nil)
	mux := http.NewServeMux()
	mux.HandleFunc("/app/hello", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "hello from the app") })
	mux.Handle("/san_remote/", http.StripPrefix("/san_remote", hub.Handler()))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(ln)
	t.Cleanup(func() {
		hub.Close()
		srv.Close()
	})
	base := "http://" + addr + "/san_remote"

	b := startBrowser(t, dist)
	browser := waitForWorker(t, hub)
	t.Logf("attached: %s (%s), services %v", browser.Name, browser.Id, browser.Services)

	c := san_remote.Worker(base, workertestv1connect.NewWorkerTestServiceClient)
	target := san_remote.Target{Browser: browser.Name, Tab: 77}
	ctx := san_remote.WithTarget(context.Background(), target)

	t.Run("unary echo sees the target and the hub as caller", func(t *testing.T) {
		res, err := c.Echo(ctx, connect.NewRequest(&workertestv1.EchoRequest{Text: "halo"}))
		if err != nil {
			t.Fatal(err)
		}
		m := res.Msg
		if m.Text != "halo" || m.Browser != browser.Name || m.Tab != 77 || !m.CallerExternal || m.CallerOrigin != "http://"+addr {
			t.Errorf("echo: %v", m)
		}
		if res.Header().Get("X-Echo") != "halo" {
			t.Errorf("header: %v", res.Header())
		}
		// No target: one browser is attached, and no tab is sent.
		res, err = c.Echo(context.Background(), connect.NewRequest(&workertestv1.EchoRequest{Text: "plain"}))
		if err != nil || res.Msg.Browser != "" || res.Msg.Tab != 0 {
			t.Errorf("no target: %v %v", res, err)
		}
	})

	t.Run("big bodies go both ways in pieces", func(t *testing.T) {
		data := bytes.Repeat([]byte("san remote "), 3<<20/11)
		res, err := c.Echo(ctx, connect.NewRequest(&workertestv1.EchoRequest{Data: data}))
		if err != nil || !bytes.Equal(res.Msg.GetData(), data) {
			t.Fatalf("%d bytes back, %v", len(res.Msg.GetData()), err)
		}
	})

	t.Run("server stream yields every message", func(t *testing.T) {
		st, err := c.Count(ctx, connect.NewRequest(&workertestv1.CountRequest{To: 25, IntervalMs: 2}))
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		var got []int32
		for st.Receive() {
			got = append(got, st.Msg().Number)
		}
		if err := st.Err(); err != nil || len(got) != 25 || got[24] != 25 {
			t.Errorf("got %v, %v", got, err)
		}
	})

	t.Run("cancel stops the worker's method", func(t *testing.T) {
		hctx, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() {
			_, err := c.Hang(hctx, connect.NewRequest(&workertestv1.HangRequest{Id: "e2e-cancel"}))
			done <- err
		}()
		waitOutcome(t, c, "e2e-cancel", "running")
		cancel()
		if err := <-done; connect.CodeOf(err) != connect.CodeCanceled {
			t.Errorf("err = %v", err)
		}
		waitOutcome(t, c, "e2e-cancel", "cancelled")
	})

	t.Run("deadline reaches the worker", func(t *testing.T) {
		dctx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
		defer cancel()
		_, err := c.Hang(dctx, connect.NewRequest(&workertestv1.HangRequest{Id: "e2e-deadline"}))
		if connect.CodeOf(err) != connect.CodeDeadlineExceeded {
			t.Errorf("err = %v", err)
		}
		waitOutcome(t, c, "e2e-deadline", "cancelled")
	})

	t.Run("a method that needs a tab", func(t *testing.T) {
		_, err := c.NeedTab(context.Background(), connect.NewRequest(&workertestv1.NeedTabRequest{}))
		if connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "needs a tab") {
			t.Errorf("no tab: %v", err)
		}
		res, err := c.NeedTab(ctx, connect.NewRequest(&workertestv1.NeedTabRequest{}))
		if err != nil || res.Msg.Tab != 77 {
			t.Errorf("tab 77: %v %v", res, err)
		}
	})

	t.Run("services the worker does not announce are refused", func(t *testing.T) {
		for path, want := range map[string]string{
			"/san.remote.extension.v1.ExtensionService/GetStatus": "does not serve san.remote.extension.v1.ExtensionService",
			"/other.v1.NopeService/Do":                            "does not serve other.v1.NopeService",
		} {
			code, body := post(t, base+path, "")
			if code != http.StatusNotImplemented || !strings.Contains(body, "unimplemented") || !strings.Contains(body, want) {
				t.Errorf("%s: %d %s", path, code, body)
			}
		}
	})

	t.Run("the app's route and the guard", func(t *testing.T) {
		res, err := http.Get("http://" + addr + "/app/hello")
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if string(body) != "hello from the app" {
			t.Errorf("app: %q", body)
		}
		if code, body := post(t, base+"/"+workertestv1connect.WorkerTestServiceName+"/Echo", "http://localhost:5173"); code != http.StatusForbidden {
			t.Errorf("a web page's call: %d %s", code, body)
		}
	})

	t.Run("the worker stopping ends a stream with unavailable", func(t *testing.T) {
		st, err := c.Count(ctx, connect.NewRequest(&workertestv1.CountRequest{To: 100000, IntervalMs: 20}))
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		n := 0
		for st.Receive() {
			if n++; n == 3 {
				b.send(t, "stop-worker", "stopped")
			}
		}
		if connect.CodeOf(st.Err()) != connect.CodeUnavailable {
			t.Errorf("after %d messages: %v", n, st.Err())
		}
	})
}

// browserProc is the Playwright helper (extension/e2e/browser.mjs).
type browserProc struct {
	stdin io.WriteCloser
	lines chan string
}

func startBrowser(t *testing.T, dist string) *browserProc {
	_, file, _, _ := runtime.Caller(0)
	extDir := filepath.Join(filepath.Dir(file), "..", "..", "..", "packages", "san_remote", "extension")
	cmd := osexec.Command("node", filepath.Join("e2e", "browser.mjs"), dist)
	cmd.Dir = extDir
	cmd.Stderr = testWriter{t}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("node e2e/browser.mjs: %v", err)
	}
	b := &browserProc{stdin: stdin, lines: make(chan string, 16)}
	go func() {
		s := bufio.NewScanner(stdout)
		for s.Scan() {
			b.lines <- s.Text()
		}
		close(b.lines)
	}()
	t.Cleanup(func() {
		io.WriteString(stdin, "quit\n")
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			cmd.Process.Kill()
		}
	})
	b.expect(t, "ready ", 60*time.Second)
	return b
}

func (b *browserProc) send(t *testing.T, cmd, want string) {
	if _, err := io.WriteString(b.stdin, cmd+"\n"); err != nil {
		t.Fatal(err)
	}
	b.expect(t, want, 20*time.Second)
}

func (b *browserProc) expect(t *testing.T, prefix string, wait time.Duration) string {
	t.Helper()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case line, ok := <-b.lines:
			if !ok {
				t.Fatalf("the browser helper ended before %q", prefix)
			}
			t.Logf("browser: %s", line)
			if strings.HasPrefix(line, prefix) {
				return line
			}
			if strings.HasPrefix(line, "error ") {
				t.Fatalf("browser helper: %s", line)
			}
		case <-timer.C:
			t.Fatalf("waited %s for %q from the browser helper", wait, prefix)
		}
	}
}

type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Logf("browser stderr: %s", bytes.TrimRight(p, "\n"))
	return len(p), nil
}

// waitForWorker waits for the test build to attach and announce
// WorkerTestService.
func waitForWorker(t *testing.T, hub *server.Hub) *browserInfo {
	until := time.Now().Add(60 * time.Second)
	for time.Now().Before(until) {
		for _, b := range hub.Browsers() {
			if slices.Contains(b.Services, workertestv1connect.WorkerTestServiceName) {
				return &browserInfo{Id: b.Id, Name: b.Name, Services: b.Services}
			}
			if len(hub.Browsers()) > 0 && len(b.Services) == 0 {
				t.Fatalf("browser %s attached without worker services: is %s a test build (VITE_TEST_SERVICES=1)?", b.Name, os.Getenv("SAN_REMOTE_E2E_EXTENSION"))
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("the test build did not attach in 60s: does its VITE_DEFAULT_SERVER match SAN_REMOTE_E2E_ADDR + /san_remote?")
	return nil
}

type browserInfo struct {
	Id, Name string
	Services []string
}

func waitOutcome(t *testing.T, c workertestv1connect.WorkerTestServiceClient, id, want string) {
	t.Helper()
	until := time.Now().Add(10 * time.Second)
	for {
		res, err := c.Outcome(context.Background(), connect.NewRequest(&workertestv1.OutcomeRequest{Id: id}))
		if err == nil && res.Msg.State == want {
			return
		}
		if time.Now().After(until) {
			t.Fatalf("%s: waited 10s for %q, last %v %v", id, want, res, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// post makes a Connect JSON call by hand, optionally as a web page would.
func post(t *testing.T, url, origin string) (int, string) {
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(body)
}
