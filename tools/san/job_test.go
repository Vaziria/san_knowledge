package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func testParams() jobParams {
	return jobParams{
		Run: "20261210-120000-pc", Dir: "san_knowledge_e2e", SharedLock: "warehouse_revamp_e2e/run.lock",
		Sender: "pc:D:/wargasipil/san_knowledge", Suites: suites, Roots: rootsOf(suites), Headed: true,
		Display: ":0", DisplayNum: "0", Image: runnerImage(), Container: containerPrefix + "20261210-120000-pc",
		CapSeconds: 3600,
	}
}

// bashSyntax checks a script with bash -n.
func bashSyntax(t *testing.T, name string, script []byte) {
	t.Helper()

	bash, err := findBash()
	if err != nil {
		t.Skip(err)
	}

	f := filepath.Join(t.TempDir(), "s.sh")

	err = os.WriteFile(f, script, 0o644)
	if err != nil {
		t.Fatal(err)
	}

	out, err := exec.Command(bash, "-n", filepath.ToSlash(f)).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: bash -n: %v\n%s\n%s", name, err, out, script)
	}
}

func TestJobScriptsParse(t *testing.T) {
	files, err := jobFiles(testParams())
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"run.sh", "inner.sh", "Dockerfile", "suites/piano.sh", "suites/remote-worker.sh",
		"suites/service-worker.sh"} {
		if files[want] == nil {
			t.Fatalf("no %s", want)
		}
	}

	for name, data := range files {
		if strings.HasSuffix(name, ".sh") {
			bashSyntax(t, name, data)
		}

		if bytes.Contains(data, []byte("\r")) {
			t.Fatalf("%s has CR: bash on Linux would trip on it", name)
		}
	}
}

// The job must share warehouse_revamp's lock and keep away from its
// containers, which warehouse removes by the san-e2e- prefix.
func TestJobScriptSharesTheLock(t *testing.T) {
	files, err := jobFiles(testParams())
	if err != nil {
		t.Fatal(err)
	}

	run := string(files["run.sh"])

	for _, want := range []string{
		`LOCK="$HOME"/'warehouse_revamp_e2e/run.lock'`,
		`exec 9>"$LOCK"`,
		`flock -n 9`,
		`cp "$RUNDIR/info.json" "$LOCK.json"`,
		`name=^sk-e2e-`,
		`CONTAINER='sk-e2e-20261210-120000-pc'`,
		`sha256sum --quiet --strict -c "$RUNDIR/files.sha256"`,
		`DISPLAY=':0'`,
		`HEADED=1`,
	} {
		if !strings.Contains(run, want) {
			t.Errorf("run.sh lacks %q", want)
		}
	}

	if strings.Contains(run, "san-e2e-") || strings.HasPrefix(containerPrefix, "san-e2e-") {
		t.Fatal("san-e2e- is warehouse_revamp's container prefix")
	}

	inner := string(files["inner.sh"])
	for _, s := range suites {
		if !strings.Contains(inner, "bash /san-run/suites/"+s.Name+".sh") {
			t.Errorf("inner.sh does not run %s", s.Name)
		}
	}
}

func TestShq(t *testing.T) {
	bash, err := findBash()
	if err != nil {
		t.Skip(err)
	}

	for _, s := range []string{"plain", "it's", "a b", `$HOME "x"`, "`id`"} {
		out, err := exec.Command(bash, "-c", "printf %s "+shq(s)).Output()
		if err != nil || string(out) != s {
			t.Fatalf("shq(%q) -> %q, %v", s, out, err)
		}
	}
}

func TestPickSuites(t *testing.T) {
	all, err := pickSuites(nil)
	if err != nil || len(all) != len(suites) {
		t.Fatalf("%v %v", all, err)
	}

	// Run order is the table's, whatever order the names come in.
	two, err := pickSuites([]string{"service-worker", "piano"})
	if err != nil || strings.Join(suiteNames(two), " ") != "piano service-worker" {
		t.Fatalf("%v %v", suiteNames(two), err)
	}

	_, err = pickSuites([]string{"nope"})
	if err == nil || !strings.Contains(err.Error(), "piano, remote-worker, service-worker") {
		t.Fatalf("%v", err)
	}
}

// Every suite's root exists in this checkout, and its script starts by going
// into it, so a run needs nothing outside the folder it sent.
func TestSuitesStayInTheirRoots(t *testing.T) {
	root := filepath.Join("..", "..")
	seen := map[string]bool{}

	for _, s := range suites {
		if seen[s.Name] {
			t.Fatalf("two suites named %s", s.Name)
		}

		seen[s.Name] = true

		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(s.Root))); err != nil {
			t.Errorf("%s: root %s: %v", s.Name, s.Root, err)
		}

		if !strings.HasPrefix(s.Script, "cd "+s.Root) {
			t.Errorf("%s: script does not start in %s", s.Name, s.Root)
		}

		bashSyntax(t, s.Name, []byte(scriptFor(s)))
	}
}

func TestHeadedNote(t *testing.T) {
	f, tr := false, true
	headed := devConfig{E2E: e2eConfig{Headless: &f}}
	headless := devConfig{E2E: e2eConfig{Headless: &tr}}

	if headedNote(headed, suites) == "" {
		t.Fatal("headless: false with no suite that can show: no warning")
	}

	if headedNote(headless, suites) != "" {
		t.Fatal("a warning for headless: true")
	}

	if headedNote(headed, []suite{{Name: "x", Headed: true}}) != "" {
		t.Fatal("a warning though a suite can show its browser")
	}
}
