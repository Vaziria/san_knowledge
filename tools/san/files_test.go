package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()

	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t",
		"GIT_COMMITTER_EMAIL=t@t")

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()

	err := os.MkdirAll(filepath.Dir(path), 0o755)
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(path, []byte(text), 0o644)
	if err != nil {
		t.Fatal(err)
	}
}

// testRepo is a repo with one root, pkg/a: committed files (one kept with LF
// in git but CRLF on disk), a new file, an ignored one, node_modules, .env
// and a file deleted on disk but still in the index.
func testRepo(t *testing.T) string {
	t.Helper()

	root := t.TempDir()
	git(t, root, "init", "-q")
	git(t, root, "config", "core.autocrlf", "false")

	write(t, filepath.Join(root, ".gitignore"), "pkg/a/out/\n")
	write(t, filepath.Join(root, "pkg/a/main.go"), "package a\n")
	write(t, filepath.Join(root, "pkg/a/run.sh"), "echo hi\n")
	write(t, filepath.Join(root, "pkg/a/gone.txt"), "x\n")
	write(t, filepath.Join(root, "pkg/a/logo.bin"), "\x00\r\n\x01")
	write(t, filepath.Join(root, "other/b.txt"), "not a root\n")
	git(t, root, "add", ".")
	git(t, root, "commit", "-q", "-m", "init")

	// What a Windows checkout with core.autocrlf=true has on disk.
	write(t, filepath.Join(root, "pkg/a/main.go"), "package a\r\n\r\nfunc A() {}\r\n")
	write(t, filepath.Join(root, "pkg/a/new.txt"), "new\r\nfile\r\n")
	write(t, filepath.Join(root, "pkg/a/out/build.txt"), "ignored\n")
	write(t, filepath.Join(root, "pkg/a/web/node_modules/x/index.js"), "x\n")
	write(t, filepath.Join(root, "pkg/a/.env"), "SECRET=1\n")
	write(t, filepath.Join(root, "pkg/a/.env.local"), "SECRET=1\n")
	write(t, filepath.Join(root, "pkg/a/browser_profiles/default/Cookies"), "c\n")

	err := os.Remove(filepath.Join(root, "pkg/a/gone.txt"))
	if err != nil {
		t.Fatal(err)
	}

	return root
}

func TestCollectFiles(t *testing.T) {
	root := testRepo(t)

	files, err := collectFiles(root, []string{"pkg/a"})
	if err != nil {
		t.Fatal(err)
	}

	got := map[string]sentFile{}

	var names []string

	for _, f := range files {
		got[f.Path] = f
		names = append(names, f.Path)
	}

	want := []string{"pkg/a/logo.bin", "pkg/a/main.go", "pkg/a/new.txt", "pkg/a/run.sh"}
	sort.Strings(names)

	if strings.Join(names, " ") != strings.Join(want, " ") {
		t.Fatalf("files %v, want %v", names, want)
	}

	if s := string(got["pkg/a/main.go"].Data); s != "package a\n\nfunc A() {}\n" {
		t.Fatalf("main.go not as a Linux checkout has it: %q", s)
	}

	if s := string(got["pkg/a/new.txt"].Data); s != "new\nfile\n" {
		t.Fatalf("a new text file keeps CRLF: %q", s)
	}

	if s := string(got["pkg/a/logo.bin"].Data); s != "\x00\r\n\x01" {
		t.Fatalf("a binary file was changed: %q", s)
	}

	if got["pkg/a/run.sh"].Mode != 0o755 || got["pkg/a/main.go"].Mode != 0o644 {
		t.Fatalf("modes: run.sh %o main.go %o", got["pkg/a/run.sh"].Mode, got["pkg/a/main.go"].Mode)
	}

	if len(got["pkg/a/main.go"].Hash) != 64 {
		t.Fatal("no sha256")
	}
}

func TestPlanSend(t *testing.T) {
	files := []sentFile{
		{Path: "a/same.txt", Hash: "h1", Data: []byte("1")},
		{Path: "a/changed.txt", Hash: "h2new", Data: []byte("22")},
		{Path: "a/new.txt", Hash: "h3", Data: []byte("333")},
	}
	there := manifest{
		"a/same.txt":    "h1",
		"a/changed.txt": "h2old",
		"a/removed.txt": "h4",
		"b/other.txt":   "h5", // another root: not this run's to delete
		"ab/x.txt":      "h6", // a prefix of a root's name is not inside it
	}

	p := planSend(files, there, []string{"a"})

	var sent []string
	for _, f := range p.Send {
		sent = append(sent, f.Path)
	}

	if strings.Join(sent, " ") != "a/changed.txt a/new.txt" || p.SendLen != 5 || p.Unsent != 1 {
		t.Fatalf("send %v (%d bytes, %d unsent)", sent, p.SendLen, p.Unsent)
	}

	if strings.Join(p.Delete, " ") != "a/removed.txt" {
		t.Fatalf("delete %v", p.Delete)
	}
}

func TestManifestRoundTrip(t *testing.T) {
	files := []sentFile{
		{Path: "a/x y.txt", Hash: strings.Repeat("a", 64)},
		{Path: "a/z.txt", Hash: strings.Repeat("b", 64)},
	}

	m := parseManifest(string(sumLines(files)) + "garbage\n\n")
	if len(m) != 2 || m["a/x y.txt"] != strings.Repeat("a", 64) || m["a/z.txt"] != strings.Repeat("b", 64) {
		t.Fatalf("manifest %v", m)
	}
}

func TestTarRoundTrip(t *testing.T) {
	var b bytes.Buffer

	err := writeTarGz(&b, []tarEntry{
		{Name: "report/piano.log", Data: []byte("log"), Mode: 0o644},
		{Name: "run.log", Data: []byte("run"), Mode: 0o644},
	})
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()

	names, err := readTarGz(&b, dir)
	if err != nil || len(names) != 2 {
		t.Fatalf("names %v err %v", names, err)
	}

	data, err := os.ReadFile(filepath.Join(dir, "report", "piano.log"))
	if err != nil || string(data) != "log" {
		t.Fatalf("%q %v", data, err)
	}
}

func TestReadTarGzRefusesEscapes(t *testing.T) {
	for _, name := range []string{"../evil", "a/../../evil", "/abs", "C:/x"} {
		var b bytes.Buffer

		err := writeTarGz(&b, []tarEntry{{Name: name, Data: []byte("x"), Mode: 0o644}})
		if err != nil {
			t.Fatal(err)
		}

		dir := t.TempDir()

		_, err = readTarGz(&b, filepath.Join(dir, "in"))
		if err == nil {
			t.Fatalf("%q was unpacked", name)
		}

		if _, err := os.Stat(filepath.Join(dir, "evil")); err == nil {
			t.Fatalf("%q landed outside", name)
		}
	}
}

func TestSkipPath(t *testing.T) {
	for p, want := range map[string]bool{
		"web/node_modules/x.js": true, ".env": true, "a/.env.local": true, "browser_profiles/x": true,
		"a/.environment": false, "src/env.ts": false, "main.go": false,
	} {
		if skipPath(p) != want {
			t.Errorf("skipPath(%q) = %v", p, !want)
		}
	}
}
