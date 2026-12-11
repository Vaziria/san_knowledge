package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

var (
	fakeGHOnce sync.Once
	fakeGHPath string
	fakeGHErr  error
)

// fakeGH builds testdata/fakegh once for all the release tests.
func fakeGH(t *testing.T) string {
	t.Helper()

	fakeGHOnce.Do(func() {
		dir, err := os.MkdirTemp("", "san-fakegh-")
		if err != nil {
			fakeGHErr = err

			return
		}

		fakeGHPath = filepath.Join(dir, "gh"+exeSuffix())

		out, err := exec.Command("go", "build", "-o", fakeGHPath, "./testdata/fakegh").CombinedOutput()
		if err != nil {
			fakeGHErr = errors.New(string(out))
		}
	})

	if fakeGHErr != nil {
		t.Fatal(fakeGHErr)
	}

	return fakeGHPath
}

func TestMain(m *testing.M) {
	code := m.Run()

	if fakeGHPath != "" {
		_ = os.RemoveAll(filepath.Dir(fakeGHPath))
	}

	os.Exit(code)
}

// relEnv is a release test's world: a small repo shaped like San
// Knowledge's (a tower module, the bundle's README.txt and start.bat, the
// extension's folder), its "GitHub" (a bare repo), a stand-in gh and stand-in
// builds that make real Go binaries.
type relEnv struct {
	base, root, origin, ghDir string
	out                       bytes.Buffer
	r                         *releaser
	towerBuilds               int
}

const towerMain = `package main

import (
	"fmt"
	"os"
)

var version = "dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Println("san_tower version " + version)
	}
}
`

func newRelEnv(t *testing.T) *relEnv {
	t.Helper()

	e := &relEnv{base: t.TempDir()}
	e.root = filepath.Join(e.base, "repo")
	e.origin = filepath.Join(e.base, "origin.git")
	e.ghDir = filepath.Join(e.base, "gh")

	// git as on any machine: no user config (autocrlf, signing), a fixed
	// name for commits and tags.
	write(t, filepath.Join(e.base, "gitconfig"), "")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(e.base, "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(k, "t")
	}

	for _, k := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "t@t")
	}

	t.Setenv("FAKEGH_DIR", e.ghDir)
	t.Setenv("FAKEGH_ORIGIN", e.origin)

	git(t, e.base, "init", "-q", "--bare", "--initial-branch=main", e.origin)
	git(t, e.base, "init", "-q", "--initial-branch=main", e.root)

	for name, text := range map[string]string{
		".gitignore":                                     "bin/\ndist/\nnode_modules/\n",
		".github/workflows/release.yml":                  "on:\n  workflow_dispatch:\n",
		"golang/apps/san_tower/go.mod":                   "module example.com/san_tower\n\ngo 1.22\n",
		"golang/apps/san_tower/cmd/san_tower/main.go":    towerMain,
		"golang/apps/san_tower/release/README.txt":       "San Tower\nthe setup\n",
		"golang/apps/san_tower/release/start.bat":        "@echo off\nsan_tower.exe serve\n",
		"golang/packages/san_remote/extension/README.md": "the extension\n",
	} {
		write(t, filepath.Join(e.root, filepath.FromSlash(name)), text)
	}

	git(t, e.root, "add", ".")
	git(t, e.root, "commit", "-q", "-m", "init")
	git(t, e.root, "remote", "add", "origin", e.origin)
	git(t, e.root, "push", "-q", "origin", "main")
	git(t, e.root, "tag", "-a", "v1.9.0", "-m", "v1.9.0")
	git(t, e.root, "push", "-q", "origin", "v1.9.0")

	e.r = &releaser{
		Root:           e.root,
		Work:           filepath.Join(e.base, "work"),
		Out:            &e.out,
		GH:             fakeGH(t),
		BuildTower:     e.tower(true),
		BuildExtension: buildFakeExtension,
		Now:            time.Now,
	}

	return e
}

func (e *relEnv) head(t *testing.T) string {
	t.Helper()

	sha, err := gitOut(e.root, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	return strings.TrimSpace(sha)
}

// tower builds the stand-in tower's three binaries, as build.ps1 names them,
// stamped with the tag unless stamp is false.
func (e *relEnv) tower(stamp bool) func(context.Context, string, string, io.Writer) error {
	return func(ctx context.Context, src, tag string, log io.Writer) error {
		e.towerBuilds++

		for _, b := range [][3]string{
			{"windows", "amd64", "bin/san_tower.exe"},
			{"linux", "amd64", "bin/san_tower"},
			{"linux", "arm64", "bin/san_tower-linux-arm64"},
		} {
			args := []string{"build"}
			if stamp {
				args = append(args, "-ldflags", "-X main.version="+tag)
			}

			cmd := exec.CommandContext(ctx, "go", append(args, "-o", b[2], "./cmd/san_tower")...)
			cmd.Dir = filepath.Join(src, "golang", "apps", "san_tower")
			cmd.Env = append(os.Environ(), "GOOS="+b[0], "GOARCH="+b[1], "CGO_ENABLED=0")
			cmd.Stdout = log
			cmd.Stderr = log

			err := cmd.Run()
			if err != nil {
				return err
			}
		}

		return nil
	}
}

func buildFakeExtension(_ context.Context, src string, _ io.Writer) error {
	dist := filepath.Join(src, filepath.FromSlash(extensionDir), "dist")

	for name, text := range map[string]string{
		"manifest.json":   "{\n  \"manifest_version\": 3,\n  \"name\": \"San Remote\",\n  \"version\": \"0.1.0\",\n  \"key\": \"abc\"\n}\n",
		"background.js":   "console.log(1)\n",
		"icons/icon.svg":  "<svg/>\n",
		"assets/popup.js": "x\n",
	} {
		p := filepath.Join(dist, filepath.FromSlash(name))

		err := os.MkdirAll(filepath.Dir(p), 0o755)
		if err == nil {
			err = os.WriteFile(p, []byte(text), 0o644)
		}

		if err != nil {
			return err
		}
	}

	return nil
}

func TestParseTag(t *testing.T) {
	for _, tag := range []string{"v1.10.0", "v0.0.1", "v2.0.0"} {
		if _, ok := parseTag(tag); !ok {
			t.Errorf("%s refused", tag)
		}
	}

	for _, tag := range []string{"1.10.0", "v1.10", "v01.2.3", "v1.2.3-rc1", "v1.2.3 ", "V1.2.3", ""} {
		if _, ok := parseTag(tag); ok {
			t.Errorf("%q taken", tag)
		}
	}

	a, _ := parseTag("v1.9.0")
	b, _ := parseTag("v1.10.0")

	if !a.less(b) || b.less(a) || a.less(a) {
		t.Fatal("v1.9.0 < v1.10.0 by number, not by text")
	}
}

func TestSetJSONFields(t *testing.T) {
	in := []byte("{\r\n  \"manifest_version\": 3,\r\n  \"version\": \"0.1.0\",\r\n  \"key\": \"a<b\",\r\n  \"list\": [1, 2]\r\n}\r\n")

	out, err := setJSONFields(in, [][2]string{{"version", "1.10.0"}, {"version_name", "v1.10.0"}})
	if err != nil {
		t.Fatal(err)
	}

	want := "{\n  \"manifest_version\": 3,\n  \"version\": \"1.10.0\",\n  \"key\": \"a<b\",\n  \"list\": [\n    1,\n    2\n  ],\n  \"version_name\": \"v1.10.0\"\n}\n"
	if string(out) != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}

	again, err := setJSONFields(out, [][2]string{{"version_name", "v1.11.0"}})
	if err != nil || strings.Count(string(again), "version_name") != 1 || !strings.Contains(string(again), `"v1.11.0"`) {
		t.Fatalf("an existing key is replaced in place: %s %v", again, err)
	}

	_, err = setJSONFields([]byte(`[1]`), nil)
	if err == nil {
		t.Fatal("an array taken as a manifest")
	}
}

func TestStartsOnTagPush(t *testing.T) {
	old := "name: Release\r\n\r\non:\r\n  push:\r\n    tags: ['v*']\r\n\r\njobs:\r\n"
	if !startsOnTagPush(old) {
		t.Fatal("a tag-push trigger not seen")
	}

	for _, wf := range []string{
		"on:\n  workflow_dispatch:\n    inputs:\n      tag:\n        required: true\n",
		"on:\n  push:\n    branches: [main]\njobs:\n",
	} {
		if startsOnTagPush(wf) {
			t.Fatalf("seen in %q", wf)
		}
	}
}

func TestReleaseBuildThenPublish(t *testing.T) {
	e := newRelEnv(t)
	sha := e.head(t)
	ctx := context.Background()

	err := e.r.build(ctx, "v1.10.0")
	if err != nil {
		t.Fatalf("%v\n%s", err, e.out.String())
	}

	out := e.out.String()
	for _, want := range []string{
		"✓ v1.10.0 built from " + sha[:7],
		"tag v1.10.0 made here at " + sha[:7] + "; nothing is on GitHub yet",
		"✓ san_tower-v1.10.0-linux-arm64.tar.gz: a linux/arm64 binary",
		"✓ san_tower-v1.10.0-linux-amd64.tar.gz: san_tower is executable (-rwxr-xr-x)",
		"✓ san_tower-v1.10.0-windows-amd64.zip: built from " + sha[:7] + ", no local changes",
		"✓ san_remote_extension-v1.10.0.zip: the extension's manifest is version 1.10.0 (v1.10.0)",
		"next: san release v1.10.0 --publish",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q", want)
		}
	}

	if runtime.GOARCH == "amd64" && (runtime.GOOS == "windows" || runtime.GOOS == "linux") &&
		!strings.Contains(out, `--version says "san_tower version v1.10.0"`) {
		t.Errorf("the binary for this machine was not run:\n%s", out)
	}

	if t.Failed() {
		t.Fatal(out)
	}

	tagged, err := gitOut(e.root, "rev-parse", "v1.10.0^{commit}")
	if err != nil || strings.TrimSpace(tagged) != sha {
		t.Fatalf("local tag: %q %v", tagged, err)
	}

	if _, err := os.Stat(filepath.Join(e.r.Work, "v1.10.0")); !os.IsNotExist(err) {
		t.Fatalf("the clean checkout was left: %v", err)
	}

	if remoteHas(t, e.origin, "v1.10.0") {
		t.Fatal("the build pushed the tag")
	}

	dir := filepath.Join(e.root, ".san", "release", "v1.10.0")
	checkBundles(t, dir)

	// Publish.
	e.out.Reset()

	err = e.r.publish(ctx, "v1.10.0")
	if err != nil {
		t.Fatalf("%v\n%s", err, e.out.String())
	}

	if !strings.Contains(e.out.String(), "✓ v1.10.0 published: https://github.example/releases/tag/v1.10.0") {
		t.Fatal(e.out.String())
	}

	if !remoteHas(t, e.origin, "v1.10.0") {
		t.Fatal("the tag was not pushed")
	}

	made := filepath.Join(e.ghDir, "releases", "v1.10.0")

	for _, name := range assetNames("v1.10.0") {
		a, _ := os.ReadFile(filepath.Join(dir, name))
		b, err := os.ReadFile(filepath.Join(made, "assets", name))

		if err != nil || !bytes.Equal(a, b) || len(a) == 0 {
			t.Errorf("%s: uploaded differently (%v)", name, err)
		}
	}

	flags, _ := os.ReadFile(filepath.Join(made, "flags.json"))
	for _, want := range []string{`"--latest":"yes"`, `"--verify-tag":"yes"`, `"--title":"San Tower v1.10.0"`, `"-R":"Vaziria/san_knowledge"`} {
		if !strings.Contains(string(flags), want) {
			t.Errorf("gh release create without %s: %s", want, flags)
		}
	}

	notes, _ := os.ReadFile(filepath.Join(made, "notes.md"))
	if string(notes) != releaseNotes("v1.10.0") {
		t.Errorf("notes %q", notes)
	}

	// Once is enough.
	e.out.Reset()

	err = e.r.publish(ctx, "v1.10.0")
	if releaseCode(err) != 2 || !strings.Contains(err.Error(), "GitHub has a release v1.10.0 already") {
		t.Fatalf("a second publish: %v", err)
	}
}

// checkBundles opens the files a build left, as a person and the updater
// would: the folders, the binary's place and bit, start.bat's line endings,
// the extension at the top of its own zip.
func checkBundles(t *testing.T, dir string) {
	t.Helper()

	z, err := zip.OpenReader(filepath.Join(dir, "san_tower-v1.10.0-windows-amd64.zip"))
	if err != nil {
		t.Fatal(err)
	}

	names := map[string][]byte{}

	for _, f := range z.File {
		rc, _ := f.Open()
		data, _ := io.ReadAll(rc)
		rc.Close()

		names[f.Name] = data
	}

	z.Close()

	for _, want := range []string{
		"san_tower/", "san_tower/san_remote_extension/", "san_tower/san_remote_extension/icons/",
		"san_tower/san_tower.exe", "san_tower/README.txt", "san_tower/start.bat",
		"san_tower/san_remote_extension/manifest.json", "san_tower/san_remote_extension/icons/icon.svg",
	} {
		if _, ok := names[want]; !ok {
			t.Errorf("windows zip lacks %s", want)
		}
	}

	if string(names["san_tower/start.bat"]) != "@echo off\r\nsan_tower.exe serve\r\n" {
		t.Errorf("start.bat %q", names["san_tower/start.bat"])
	}

	if string(names["san_tower/README.txt"]) != "San Tower\nthe setup\n" {
		t.Errorf("README.txt %q", names["san_tower/README.txt"])
	}

	f, err := os.Open(filepath.Join(dir, "san_tower-v1.10.0-linux-amd64.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}

	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}

	modes := map[string]int64{}
	tr := tar.NewReader(gz)

	for {
		h, err := tr.Next()
		if err != nil {
			break
		}

		modes[h.Name] = h.Mode
		if h.Typeflag == tar.TypeDir {
			modes[h.Name] |= 1 << 20
		}
	}

	if modes["san_tower/"] != 1<<20|0o755 || modes["san_tower/san_tower"] != 0o755 || modes["san_tower/README.txt"] != 0o644 {
		t.Errorf("tar modes %o %o %o", modes["san_tower/"], modes["san_tower/san_tower"], modes["san_tower/README.txt"])
	}

	if _, ok := modes["san_tower/start.bat"]; ok {
		t.Error("start.bat in a Linux bundle")
	}

	ext, err := readArchive(filepath.Join(dir, "san_remote_extension-v1.10.0.zip"))
	if err != nil {
		t.Fatal(err)
	}

	var top []string
	for _, e := range ext {
		top = append(top, e.Name)
	}

	if strings.Join(top, " ") != "assets/popup.js background.js icons/icon.svg manifest.json" {
		t.Errorf("extension zip %v", top)
	}
}

func remoteHas(t *testing.T, origin, tag string) bool {
	t.Helper()

	return exec.Command("git", "--git-dir", origin, "rev-parse", "-q", "--verify", "refs/tags/"+tag).Run() == nil
}

func TestReleaseRefuses(t *testing.T) {
	cases := []struct {
		name, tag, want string
		arrange         func(t *testing.T, e *relEnv)
	}{
		{"not a tag", "1.10.0", `"1.10.0" is not a release tag`, nil},
		{"pre-release", "v1.10.0-rc1", "is not a release tag", nil},
		{"gh logged out", "v1.10.0", "gh is not logged in", func(t *testing.T, e *relEnv) {
			write(t, filepath.Join(e.ghDir, "logged-out"), "")
		}},
		{"main ahead of GitHub", "v1.10.0", "your main is not GitHub's main (1 ahead, 0 behind)", func(t *testing.T, e *relEnv) {
			write(t, filepath.Join(e.root, "new.txt"), "x\n")
			git(t, e.root, "add", ".")
			git(t, e.root, "commit", "-q", "-m", "not pushed")
		}},
		{"main behind GitHub", "v1.10.0", "(0 ahead, 1 behind)", func(t *testing.T, e *relEnv) {
			other := filepath.Join(e.base, "other")
			git(t, e.base, "clone", "-q", e.origin, other)
			write(t, filepath.Join(other, "new.txt"), "x\n")
			git(t, other, "add", ".")
			git(t, other, "commit", "-q", "-m", "someone else's")
			git(t, other, "push", "-q", "origin", "main")
		}},
		{"tag here", "v1.10.0", "tag v1.10.0 exists here already; to build it again, delete it first: git tag -d v1.10.0",
			func(t *testing.T, e *relEnv) { git(t, e.root, "tag", "v1.10.0") }},
		{"tag on GitHub", "v1.10.0", "tag v1.10.0 is on GitHub already", func(t *testing.T, e *relEnv) {
			git(t, e.root, "tag", "v1.10.0")
			git(t, e.root, "push", "-q", "origin", "v1.10.0")
			git(t, e.root, "tag", "-d", "v1.10.0")
		}},
		{"not newer", "v1.8.5", "v1.8.5 is not newer than v1.9.0, the newest tag", nil},
		{"same as newest", "v1.9.0", "tag v1.9.0 exists here already", nil},
		{"a release already", "v1.10.0", "GitHub has a release v1.10.0 already", func(t *testing.T, e *relEnv) {
			write(t, filepath.Join(e.ghDir, "releases", "v1.10.0", "seq"), "1")
		}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newRelEnv(t)
			if c.arrange != nil {
				c.arrange(t, e)
			}

			err := e.r.build(context.Background(), c.tag)
			if releaseCode(err) != 2 || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v (code %d), want a refusal with %q\n%s", err, releaseCode(err), c.want, e.out.String())
			}

			if e.towerBuilds != 0 {
				t.Fatal("it built anyway")
			}

			if _, err := os.Stat(filepath.Join(e.root, ".san", "release")); !os.IsNotExist(err) {
				t.Fatalf("it wrote .san/release: %v", err)
			}
		})
	}
}

func TestReleaseWarnsWhenTagPushStartsTheWorkflow(t *testing.T) {
	e := newRelEnv(t)
	write(t, filepath.Join(e.root, ".github/workflows/release.yml"), "on:\n  push:\n    tags: ['v*']\n")
	git(t, e.root, "commit", "-q", "-am", "old trigger")
	git(t, e.root, "push", "-q", "origin", "main")

	e.r.BuildTower = func(context.Context, string, string, io.Writer) error { return errors.New("stop here") }

	_ = e.r.build(context.Background(), "v1.10.0")

	if !strings.Contains(e.out.String(), "⚠ release.yml at "+e.head(t)[:7]+" still starts when a tag is pushed") {
		t.Fatal(e.out.String())
	}
}

func TestReleaseBuildFails(t *testing.T) {
	e := newRelEnv(t)

	e.r.BuildTower = func(_ context.Context, _, _ string, log io.Writer) error {
		_, _ = io.WriteString(log, "--- FAIL: TestSomething\nFAIL\texample.com/san_tower\n")

		return errors.New("exit status 1")
	}

	err := e.r.build(context.Background(), "v1.10.0")
	if releaseCode(err) != 1 || !strings.Contains(err.Error(), "the build of v1.10.0 failed; nothing was tagged or published") {
		t.Fatalf("%v", err)
	}

	out := e.out.String()
	if !strings.Contains(out, "✗ exit status 1; the last lines of .san/release/v1.10.0/build.log:") ||
		!strings.Contains(out, "    --- FAIL: TestSomething") {
		t.Fatal(out)
	}

	if _, err := gitOut(e.root, "rev-parse", "-q", "--verify", "refs/tags/v1.10.0"); err == nil {
		t.Fatal("tagged after a failed build")
	}

	if _, err := os.Stat(filepath.Join(e.r.Work, "v1.10.0")); !os.IsNotExist(err) {
		t.Fatalf("the clean checkout was left: %v", err)
	}
}

// A binary not stamped with the tag is caught before anything is tagged
// (`san_tower update` would refuse it: its --version must say the tag).
func TestReleaseChecksCatchAnUnstampedBinary(t *testing.T) {
	e := newRelEnv(t)
	e.r.BuildTower = e.tower(false)

	err := e.r.build(context.Background(), "v1.10.0")
	if releaseCode(err) != 1 || !strings.Contains(err.Error(), "check(s) failed; nothing was tagged or published") {
		t.Fatalf("%v\n%s", err, e.out.String())
	}

	if !strings.Contains(e.out.String(), "✗ san_tower-v1.10.0-linux-arm64.tar.gz: not stamped v1.10.0") {
		t.Fatal(e.out.String())
	}

	if _, err := gitOut(e.root, "rev-parse", "-q", "--verify", "refs/tags/v1.10.0"); err == nil {
		t.Fatal("tagged after failed checks")
	}

	if _, err := os.Stat(filepath.Join(e.root, ".san", "release", "v1.10.0", "release.json")); !os.IsNotExist(err) {
		t.Fatal("release.json written after failed checks, so --publish would take it")
	}
}

// A binary built with files in the checkout that are not committed is not
// "exactly what GitHub has", and is caught.
func TestReleaseChecksCatchLocalChanges(t *testing.T) {
	e := newRelEnv(t)
	build := e.tower(true)

	e.r.BuildTower = func(ctx context.Context, src, tag string, log io.Writer) error {
		write(t, filepath.Join(src, "golang", "apps", "san_tower", "stray.txt"), "not committed\n")

		return build(ctx, src, tag, log)
	}

	err := e.r.build(context.Background(), "v1.10.0")
	if releaseCode(err) != 1 {
		t.Fatalf("%v\n%s", err, e.out.String())
	}

	if !strings.Contains(e.out.String(), `✗ san_tower-v1.10.0-windows-amd64.zip: built from "`+e.head(t)+`" (modified "true")`) {
		t.Fatal(e.out.String())
	}
}

func TestPublishRefuses(t *testing.T) {
	e := newRelEnv(t)
	ctx := context.Background()

	err := e.r.build(ctx, "v1.10.0")
	if err != nil {
		t.Fatalf("%v\n%s", err, e.out.String())
	}

	dir := filepath.Join(e.root, ".san", "release", "v1.10.0")
	zipPath := filepath.Join(dir, "san_remote_extension-v1.10.0.zip")

	err = e.r.publish(ctx, "v1.11.0")
	if releaseCode(err) != 2 || !strings.Contains(err.Error(), "no build of v1.11.0 here (.san/release/v1.11.0): run san release v1.11.0 first") {
		t.Fatalf("no build: %v", err)
	}

	good, _ := os.ReadFile(zipPath)
	write(t, zipPath, string(good)+"x")

	err = e.r.publish(ctx, "v1.10.0")
	if releaseCode(err) != 2 || !strings.Contains(err.Error(), "san_remote_extension-v1.10.0.zip changed or went missing since the build") {
		t.Fatalf("a changed file: %v", err)
	}

	write(t, zipPath, string(good))

	// GitHub's main moves after the build: the build is no longer its main.
	other := filepath.Join(e.base, "other")
	git(t, e.base, "clone", "-q", e.origin, other)
	write(t, filepath.Join(other, "new.txt"), "x\n")
	git(t, other, "add", ".")
	git(t, other, "commit", "-q", "-m", "after the build")
	git(t, other, "push", "-q", "origin", "main")

	err = e.r.publish(ctx, "v1.10.0")
	if releaseCode(err) != 2 || !strings.Contains(err.Error(), "GitHub's main moved since the build") {
		t.Fatalf("main moved: %v", err)
	}

	if remoteHas(t, e.origin, "v1.10.0") {
		t.Fatal("a refused publish pushed the tag")
	}
}

// gh failing after the tag is pushed: a second --publish carries on from
// the pushed tag.
func TestPublishRetriesAfterAFailedUpload(t *testing.T) {
	e := newRelEnv(t)
	ctx := context.Background()

	err := e.r.build(ctx, "v1.10.0")
	if err != nil {
		t.Fatalf("%v\n%s", err, e.out.String())
	}

	write(t, filepath.Join(e.ghDir, "fail-create"), "")

	err = e.r.publish(ctx, "v1.10.0")
	if releaseCode(err) != 1 || !strings.Contains(err.Error(), "the tag is pushed; run --publish again") {
		t.Fatalf("%v", err)
	}

	if !remoteHas(t, e.origin, "v1.10.0") {
		t.Fatal("the tag was not pushed before the upload")
	}

	_ = os.Remove(filepath.Join(e.ghDir, "fail-create"))
	e.out.Reset()

	err = e.r.publish(ctx, "v1.10.0")
	if err != nil {
		t.Fatalf("%v\n%s", err, e.out.String())
	}

	if !strings.Contains(e.out.String(), "tag v1.10.0 is on GitHub already (an earlier --publish pushed it)") {
		t.Fatal(e.out.String())
	}
}

func TestReleaseCLI(t *testing.T) {
	code, _, errOut := san(t, t.TempDir(), "", "release")
	if code != 2 || !strings.Contains(errOut, "release takes one tag, such as v1.10.0") {
		t.Fatalf("%d %q", code, errOut)
	}

	code, out, _ := san(t, t.TempDir(), "", "release", "--help")
	if code != 0 || !strings.Contains(out, "--publish") {
		t.Fatalf("%d %q", code, out)
	}
}

// Decision 4 (2026-12-11): release.yml starts by hand only, with a tag, so a
// tag that san release pushes starts nothing.
func TestReleaseWorkflowStartsByHandOnly(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(repoRoot, ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}

	var wf struct {
		On map[string]struct {
			Inputs map[string]struct {
				Required bool `yaml:"required"`
			} `yaml:"inputs"`
		} `yaml:"on"`
		Jobs map[string]struct {
			Steps []struct {
				Uses string            `yaml:"uses"`
				With map[string]string `yaml:"with"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}

	err = yaml.Unmarshal(data, &wf)
	if err != nil {
		t.Fatal(err)
	}

	if len(wf.On) != 1 || !wf.On["workflow_dispatch"].Inputs["tag"].Required {
		t.Fatalf("triggers %+v, want workflow_dispatch with a required tag only", wf.On)
	}

	if startsOnTagPush(string(data)) || strings.Contains(string(data), "github.ref_name") {
		t.Fatal("release.yml still starts on, or reads, a pushed tag")
	}

	for name, job := range wf.Jobs {
		if len(job.Steps) == 0 || job.Steps[0].Uses != "actions/checkout@v4" || job.Steps[0].With["ref"] != "refs/tags/${{ inputs.tag }}" {
			t.Errorf("job %s does not check out the tag first", name)
		}
	}
}
