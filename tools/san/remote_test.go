package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// fakePC is an SSH server in the test: password login for user pdc, and each
// exec request run by bash with HOME set to a temp folder.
type fakePC struct {
	addr string
	key  ssh.Signer
	home string
	bash string
}

func startFakePC(t *testing.T, password string) *fakePC {
	t.Helper()

	bash, err := findBash()
	if err != nil {
		t.Skip(err)
	}

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}

	conf := &ssh.ServerConfig{PasswordCallback: func(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
		if c.User() == "pdc" && string(pw) == password {
			return nil, nil
		}

		return nil, errors.New("wrong password")
	}}
	conf.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = ln.Close() })

	pc := &fakePC{addr: ln.Addr().String(), key: signer, home: t.TempDir(), bash: bash}

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}

			go pc.serve(c, conf)
		}
	}()

	return pc
}

func (pc *fakePC) serve(c net.Conn, conf *ssh.ServerConfig) {
	_, chans, reqs, err := ssh.NewServerConn(c, conf)
	if err != nil {
		_ = c.Close()

		return
	}

	go ssh.DiscardRequests(reqs)

	for nc := range chans {
		if nc.ChannelType() != "session" {
			_ = nc.Reject(ssh.UnknownChannelType, "")

			continue
		}

		ch, creqs, err := nc.Accept()
		if err != nil {
			continue
		}

		go func() {
			for req := range creqs {
				if req.Type != "exec" {
					_ = req.Reply(false, nil)

					continue
				}

				var p struct{ Cmd string }

				_ = ssh.Unmarshal(req.Payload, &p)
				_ = req.Reply(true, nil)

				code := pc.exec(p.Cmd, ch)
				_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ C uint32 }{uint32(code)}))
				_ = ch.Close()

				return
			}
		}()
	}
}

func (pc *fakePC) exec(cmd string, ch ssh.Channel) int {
	c := exec.Command(pc.bash, "-c", cmd)
	c.Env = append(os.Environ(), "HOME="+filepath.ToSlash(pc.home))
	c.Stdin = ch
	c.Stdout = ch
	c.Stderr = ch.Stderr()

	err := c.Run()

	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}

	if err != nil {
		return 255
	}

	return 0
}

func (pc *fakePC) place(password string) sshPlace {
	host, port, _ := net.SplitHostPort(pc.addr)
	n, _ := strconv.Atoi(port)

	return sshPlace{Host: host, User: "pdc", Password: secret(password), Port: n}
}

// isolateHome keeps the test away from the user's ~/.ssh/known_hosts.
func isolateHome(t *testing.T) {
	t.Helper()

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}

func TestDialTrustsOnFirstContactThenChecks(t *testing.T) {
	isolateHome(t)

	pc := startFakePC(t, testPassword)
	root := t.TempDir()

	var out bytes.Buffer

	r, err := dialRemote(root, pc.place(testPassword), &out)
	if err != nil {
		t.Fatal(err)
	}

	got, err := r.output("echo hi; echo $HOME")
	r.close()

	if err != nil || !strings.HasPrefix(got, "hi\n") {
		t.Fatalf("%q %v", got, err)
	}

	if !strings.Contains(out.String(), "first contact with "+pc.addr) {
		t.Fatalf("no first-contact line: %q", out.String())
	}

	kh, err := os.ReadFile(filepath.Join(root, ".san", "known_hosts"))
	if err != nil || !strings.Contains(string(kh), strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pc.key.PublicKey())))) {
		t.Fatalf("%q %v", kh, err)
	}

	// Second time: known, so nothing is said.
	out.Reset()

	r, err = dialRemote(root, pc.place(testPassword), &out)
	if err != nil {
		t.Fatal(err)
	}

	r.close()

	if out.Len() != 0 {
		t.Fatalf("a known host was announced again: %q", out.String())
	}
}

func TestDialRefusesAChangedKey(t *testing.T) {
	isolateHome(t)

	pc := startFakePC(t, testPassword)
	root := t.TempDir()

	_, other, _ := ed25519.GenerateKey(rand.Reader)
	otherSigner, _ := ssh.NewSignerFromKey(other)

	err := appendLine(filepath.Join(root, ".san", "known_hosts"),
		knownhosts.Line([]string{knownhosts.Normalize(pc.addr)}, otherSigner.PublicKey()))
	if err != nil {
		t.Fatal(err)
	}

	_, err = dialRemote(root, pc.place(testPassword), &bytes.Buffer{})

	var un *unreachable
	if !errors.As(err, &un) || !strings.Contains(un.Reason, "CHANGED") {
		t.Fatalf("%v", err)
	}
}

func TestDialWrongPassword(t *testing.T) {
	isolateHome(t)

	pc := startFakePC(t, "the-right-one")

	_, err := dialRemote(t.TempDir(), pc.place(testPassword), &bytes.Buffer{})

	var un *unreachable
	if !errors.As(err, &un) || !strings.Contains(un.Reason, "login was refused") {
		t.Fatalf("%v", err)
	}

	if strings.Contains(err.Error(), testPassword) {
		t.Fatalf("the error shows the password: %v", err)
	}
}

func TestDialNothingListening(t *testing.T) {
	isolateHome(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	addr := ln.Addr().String()
	_ = ln.Close()

	host, port, _ := net.SplitHostPort(addr)
	n, _ := strconv.Atoi(port)

	_, err = dialRemote(t.TempDir(), sshPlace{Host: host, Port: n, User: "pdc", Password: "x"}, &bytes.Buffer{})

	var un *unreachable
	if !errors.As(err, &un) || !strings.Contains(un.Reason, "connection refused") {
		t.Fatalf("%v", err)
	}

	if !strings.Contains(err.Error(), "Nothing ran; --local runs here") {
		t.Fatalf("%v", err)
	}
}

// A run's bundle, unpacked where run.sh expects it: the scripts, the changed
// files, the full list and what to delete.
func TestRunBundleOnThePC(t *testing.T) {
	isolateHome(t)

	pc := startFakePC(t, testPassword)

	r, err := dialRemote(t.TempDir(), pc.place(testPassword), &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}

	defer r.close()

	files := []sentFile{
		{Path: "a/x.txt", Hash: hashOf("x\n"), Data: []byte("x\n"), Mode: 0o644},
		{Path: "a/y.sh", Hash: hashOf("echo y\n"), Data: []byte("echo y\n"), Mode: 0o755},
	}
	pl := planSend(files, manifest{"a/x.txt": hashOf("x\n"), "a/old.txt": "h"}, []string{"a"})

	p := testParams()
	p.Suites = suites[:1]

	bundle, err := runBundle(p, pl, runInfo{Repo: "san_knowledge", Run: p.Run})
	if err != nil {
		t.Fatal(err)
	}

	runDir := `"$HOME"/'san_knowledge_e2e'/runs/` + shq(p.Run)

	err = r.run("mkdir -p "+runDir+" && tar -xzf - -C "+runDir, bytes.NewReader(bundle), &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}

	got, err := r.output("cd " + runDir + " && ls -1 && tar -tzf files.tgz && tr '\\0' '\\n' < delete.lst && cat files.sha256 sent")
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"run.sh", "inner.sh", "Dockerfile", "info.json", "suites", "a/y.sh\n",
		"a/old.txt\n", hashOf("x\n") + "  a/x.txt", "1 sent, 1 unchanged, 1 deleted"} {
		if !strings.Contains(got, want) {
			t.Errorf("the PC's run folder lacks %q:\n%s", want, got)
		}
	}

	if strings.Count(got, "a/x.txt") != 1 {
		t.Errorf("an unchanged file was sent (a/x.txt should be only in files.sha256):\n%s", got)
	}
}

// follow prints the log as it grows and returns the exit file's code.
func TestFollow(t *testing.T) {
	isolateHome(t)

	pollEvery = 20 * time.Millisecond

	pc := startFakePC(t, testPassword)

	r, err := dialRemote(t.TempDir(), pc.place(testPassword), &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}

	defer r.close()

	runDir := `"$HOME"/runs/one`

	err = r.run("mkdir -p "+runDir+" && cd "+runDir+
		" && (for i in 1 2 3; do echo line $i >> run.log; sleep 0.2; done; echo 1 > exit) >/dev/null 2>&1 &", nil, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer

	code, err := follow(context.Background(), r, runDir, "one", &out, true)
	if err != nil || code != 1 {
		t.Fatalf("code %d err %v", code, err)
	}

	if out.String() != "line 1\nline 2\nline 3\n" {
		t.Fatalf("log %q", out.String())
	}
}

// follow without stop (the follow command): Ctrl+C here detaches, says how to
// pick the run up again, and leaves it going.
func TestFollowDetaches(t *testing.T) {
	isolateHome(t)

	pollEvery = 20 * time.Millisecond

	pc := startFakePC(t, testPassword)

	r, err := dialRemote(t.TempDir(), pc.place(testPassword), &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}

	defer r.close()

	runDir := `"$HOME"/runs/two`

	err = r.run("mkdir -p "+runDir+" && echo waiting > "+runDir+"/run.log", nil, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var out bytes.Buffer

	_, err = follow(ctx, r, runDir, "20261210-165745-pc", &out, false)
	if err == nil || !strings.Contains(err.Error(), "detached; the run goes on there: san test e2e follow 20261210-165745-pc") {
		t.Fatalf("%v", err)
	}

	if out.String() != "waiting\n" {
		t.Fatalf("log %q", out.String())
	}

	if strings.Contains(out.String(), "stopping") {
		t.Fatal("follow stopped the run")
	}
}

// writeRun puts a finished run into the fake PC's runs folder, as run.sh and
// inner.sh leave one.
func writeRun(t *testing.T, pc *fakePC, id string) {
	t.Helper()

	dir := filepath.Join(pc.home, "san_knowledge_e2e", "runs", id)
	write(t, filepath.Join(dir, "info.json"), `{"repo":"san_knowledge","run":"`+id+`","suites":["piano","service-worker"],"started":"2026-12-10T16:57:45+07:00"}`)
	write(t, filepath.Join(dir, "run.log"), "16:57:46 → run "+id+"\n  ✗ piano: exit 1 (40s)\n  ✓ service-worker (2s)\n16:58:28 exit 1 after 42s\n")
	write(t, filepath.Join(dir, "exit"), "1\n")
	write(t, filepath.Join(dir, "report", "piano.log"), "FAIL something\n")
	write(t, filepath.Join(dir, "report", "piano.exit"), "1\n")
	write(t, filepath.Join(dir, "report", "piano.seconds"), "40\n")
	write(t, filepath.Join(dir, "report", "service-worker.log"), "ok\n")
	write(t, filepath.Join(dir, "report", "service-worker.exit"), "0\n")
	write(t, filepath.Join(dir, "report", "service-worker.seconds"), "2\n")
}

func TestFollowCommand(t *testing.T) {
	isolateHome(t)

	pollEvery = 20 * time.Millisecond

	pc := startFakePC(t, testPassword)
	host, port, _ := net.SplitHostPort(pc.addr)
	n, _ := strconv.Atoi(port)
	cfg := sshConfig(host, n)
	root := t.TempDir()
	id := "20261210-165745-desktop-1nspskq"

	writeRun(t, pc, id)

	code, out, errOut := san(t, root, cfg, "test", "e2e", "follow", id)
	if code != 1 {
		t.Fatalf("%d %q %q", code, out, errOut)
	}

	for _, want := range []string{
		"→ following run " + id + " on pdc@" + pc.addr + ": piano, service-worker",
		"✗ piano: exit 1 (40s)",
		"✗ 1 of 2 suites failed on pdc@" + pc.addr + ": piano (report: .san/e2e_report/" + id + ")",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}

	dir := filepath.Join(root, reportDir, id)

	log, err := os.ReadFile(filepath.Join(dir, "report", "piano.log"))
	if err != nil || string(log) != "FAIL something\n" {
		t.Fatalf("the report did not come back: %q %v", log, err)
	}

	summary, err := os.ReadFile(filepath.Join(dir, "summary.md"))
	if err != nil || !strings.Contains(string(summary), "in 42s") || !strings.Contains(string(summary), "| service-worker | pass | 2 |") {
		t.Fatalf("%q %v", summary, err)
	}

	code, _, errOut = san(t, root, cfg, "test", "e2e", "follow", "20261210-000000-gone")
	if code != 1 || !strings.Contains(errOut, "no run 20261210-000000-gone on pdc@"+pc.addr) {
		t.Fatalf("a missing run: %d %q", code, errOut)
	}

	for _, args := range [][]string{{"follow"}, {"follow", "../etc"}, {"follow", "a", "b"}} {
		code, _, _ = san(t, root, cfg, append([]string{"test", "e2e"}, args...)...)
		if code != 2 {
			t.Fatalf("%v: %d", args, code)
		}
	}

	code, _, errOut = san(t, root, "", "test", "e2e", "follow", id)
	if code != 2 || !strings.Contains(errOut, "does not have type: ssh") {
		t.Fatalf("type local: %d %q", code, errOut)
	}
}

func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))

	return hex.EncodeToString(sum[:])
}
