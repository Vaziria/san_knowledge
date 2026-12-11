package main

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// san runs the CLI with the repo root and development.yaml given.
func san(t *testing.T, root, config string, args ...string) (int, string, string) {
	t.Helper()

	t.Setenv("SAN_KNOWLEDGE_ROOT", root)

	if config == "" && root == repoRoot {
		// It would read the user's own development.yaml, password and all.
		t.Fatal("a test without a config must use a temp root, not the checkout")
	}

	cfgPath := ""
	if config != "" {
		cfgPath = filepath.Join(t.TempDir(), "development.yaml")

		err := os.WriteFile(cfgPath, []byte(config), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("SAN_DEVCONFIG", cfgPath)

	var out, errOut bytes.Buffer

	code := run(context.Background(), append([]string{"san"}, args...), &out, &errOut)

	return code, out.String(), errOut.String()
}

const repoRoot = "../.."

func sshConfig(host string, port int) string {
	return "e2e_test:\n  type: ssh\n  ssh:\n    host: " + host + "\n    user: pdc\n    password: \"" + testPassword +
		"\"\n    port: " + strconv.Itoa(port) + "\n"
}

func TestListSaysWhere(t *testing.T) {
	code, out, _ := san(t, t.TempDir(), "", "test", "e2e", "list")
	if code != 0 || !strings.Contains(out, "a run goes to this machine (no development.yaml)") {
		t.Fatalf("%d %q", code, out)
	}

	for _, s := range suites {
		if !strings.Contains(out, s.Name) || !strings.Contains(out, s.Root) {
			t.Fatalf("list lacks %s: %q", s.Name, out)
		}
	}

	code, out, _ = san(t, repoRoot, sshConfig("192.168.1.100", 22), "test", "e2e", "list")
	if code != 0 || !strings.Contains(out, "a run goes to the e2e PC pdc@192.168.1.100:22") ||
		strings.Contains(out, testPassword) {
		t.Fatalf("%d %q", code, out)
	}
}

func TestDryRunSendsNothing(t *testing.T) {
	code, out, errOut := san(t, repoRoot, sshConfig("192.0.2.1", 22), "test", "e2e", "run", "--dry-run", "piano")
	if code != 0 {
		t.Fatalf("%d %q %q", code, out, errOut)
	}

	for _, want := range []string{
		"the e2e PC pdc@192.0.2.1:22, in ~/san_knowledge_e2e",
		"~/warehouse_revamp_e2e/run.lock",
		"golang/packages/san_piano",
		"(dry run: nothing ran, nothing was sent)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("dry run lacks %q:\n%s", want, out)
		}
	}

	if strings.Contains(out+errOut, testPassword) {
		t.Fatal("the password printed")
	}

	if strings.Contains(out, "san_remote") {
		t.Fatal("a suite not asked for was listed")
	}

	code, out, _ = san(t, repoRoot, sshConfig("192.0.2.1", 22), "test", "e2e", "run", "--dry-run", "--local")
	if code != 0 || !strings.Contains(out, "→ where: this machine") {
		t.Fatalf("--local: %d %q", code, out)
	}
}

func TestUsageAndConfigErrorsExit2(t *testing.T) {
	code, _, errOut := san(t, t.TempDir(), "", "test", "e2e", "run", "nope")
	if code != 2 || !strings.Contains(errOut, `no suite "nope"`) {
		t.Fatalf("%d %q", code, errOut)
	}

	code, _, errOut = san(t, repoRoot, "e2e_test:\n  type: ssh\n  ssh:\n    host: h\n    user: u\n", "test", "e2e", "list")
	if code != 2 || !strings.Contains(errOut, "e2e_test.ssh.password is empty") {
		t.Fatalf("%d %q", code, errOut)
	}

	code, _, errOut = san(t, repoRoot, "e2e_test:\n  ssh:\n    port: "+testPassword+"\n", "test", "e2e", "list")
	if code != 2 || strings.Contains(errOut, testPassword) {
		t.Fatalf("%d %q", code, errOut)
	}

	code, _, _ = san(t, t.TempDir(), "", "test", "e2e", "run", "--nope")
	if code != 2 {
		t.Fatalf("an unknown flag: %d", code)
	}
}

// An e2e PC that does not answer stops the run with 69 and one line, before
// anything ran there or here.
func TestUnreachablePCExits69(t *testing.T) {
	isolateHome(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	_, port, _ := net.SplitHostPort(ln.Addr().String())
	_ = ln.Close()

	n, _ := strconv.Atoi(port)
	root := copyRepoRoots(t, "piano")

	code, out, errOut := san(t, root, sshConfig("127.0.0.1", n), "test", "e2e", "run", "piano")
	if code != exitUnreachable {
		t.Fatalf("%d %q %q", code, out, errOut)
	}

	if !strings.Contains(errOut, "is not reachable: connection refused") ||
		!strings.Contains(errOut, "Nothing ran; --local runs here") || strings.Contains(out+errOut, testPassword) {
		t.Fatalf("%q", errOut)
	}

	if _, err := os.Stat(filepath.Join(root, reportDir)); err == nil {
		t.Fatal("a report was written for a run that never started")
	}
}

// copyRepoRoots is a temp repo holding a small stand-in for the named
// suites' roots, so a test never writes into the real checkout.
func copyRepoRoots(t *testing.T, names ...string) string {
	t.Helper()

	root := t.TempDir()
	git(t, root, "init", "-q")

	ss, err := pickSuites(names)
	if err != nil {
		t.Fatal(err)
	}

	for _, s := range ss {
		write(t, filepath.Join(root, filepath.FromSlash(s.Root), "README.md"), "stand-in\n")
	}

	return root
}

// Local runs: each suite's script with bash from the root, its log in the
// report, and the verdict and exit code from their results.
func TestLocalRun(t *testing.T) {
	saved := suites

	t.Cleanup(func() { suites = saved })

	suites = []suite{
		{Name: "good", Root: "pkg", Script: "cd pkg\necho \"in $(basename \"$PWD\") place=$SAN_E2E_PLACE exe=$EXE headed=$SAN_E2E_HEADED\"\n"},
		{Name: "bad", Root: "pkg", Script: "cd pkg\necho about to fail\nfalse\necho never\n"},
	}

	root := t.TempDir()
	write(t, filepath.Join(root, "pkg", "x.txt"), "x\n")

	code, out, errOut := san(t, root, "e2e_test:\n  type: local\n  headless: false\n", "test", "e2e", "run")
	if code != 1 {
		t.Fatalf("%d %q %q", code, out, errOut)
	}

	for _, want := range []string{"✓ good", "✗ bad: exit 1", "about to fail", "✗ 1 of 2 suites failed here: bad"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}

	if strings.Contains(out, "never") {
		t.Fatal("the script went on after a failure (set -e)")
	}

	runs, err := os.ReadDir(filepath.Join(root, reportDir))
	if err != nil || len(runs) != 1 {
		t.Fatalf("%v %v", runs, err)
	}

	dir := filepath.Join(root, reportDir, runs[0].Name())

	log, err := os.ReadFile(filepath.Join(dir, "report", "good.log"))
	if err != nil || !strings.Contains(string(log), "in pkg place=local exe="+exeSuffix()+" headed=1") {
		t.Fatalf("%q %v", log, err)
	}

	summary, err := os.ReadFile(filepath.Join(dir, "summary.md"))
	if err != nil || !strings.Contains(string(summary), "| bad | FAIL (exit 1) |") ||
		!strings.Contains(string(summary), "| good | pass |") {
		t.Fatalf("%q %v", summary, err)
	}

	suites = suites[:1]

	code, out, _ = san(t, root, "", "test", "e2e", "run")
	if code != 0 || !strings.Contains(out, "✓ 1 suites passed here") {
		t.Fatalf("%d %q", code, out)
	}
}

// Reports sit under a hidden folder: knowledge sync reads every .md outside
// hidden folders, and a report's summary.md must not land in the graph.
func TestReportsAreUnderAHiddenFolder(t *testing.T) {
	if top := strings.Split(reportDir, "/")[0]; !strings.HasPrefix(top, ".") {
		t.Fatalf("reports go to %s, under %s, which knowledge sync reads", reportDir, top)
	}
}
