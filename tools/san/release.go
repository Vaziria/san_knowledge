package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// A release of San Tower and the San Remote extension, built on this
// computer because the GitHub account's Actions jobs do not start (billing).
// `san release <tag>` builds a clean checkout of GitHub's main, packages the
// four files release.yml would, checks them and tags the commit here;
// `san release <tag> --publish` pushes the tag and makes the GitHub release
// from exactly those files. The design is docs/readme.md, "Release".

// releaseRepo is where the tower's releases live: the repository
// `san_tower update` reads (golang/apps/san_tower/internal/update.Repo).
const releaseRepo = "Vaziria/san_knowledge"

// releaseDir holds each build's files, under the repo root. Hidden, so
// knowledge sync does not read it.
const releaseDir = ".san/release"

const (
	towerDir     = "golang/apps/san_tower"
	extensionDir = "golang/packages/san_remote/extension"
	bundleFiles  = "golang/apps/san_tower/release" // README.txt and start.bat
)

// releaseSubmodules are the submodules the tower is built on, checked out at
// their pinned commits (release.yml checks out the same two).
var releaseSubmodules = []string{"golang/packages/san_remote", "golang/packages/san_message"}

// tagRe is a release tag: v1.10.0. Pre-releases are left out: the updater
// only installs GitHub's latest, which is never one.
var tagRe = regexp.MustCompile(`^v(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$`)

type version [3]int

func parseTag(tag string) (version, bool) {
	m := tagRe.FindStringSubmatch(tag)
	if m == nil {
		return version{}, false
	}

	var v version

	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1])
	}

	return v, true
}

func (v version) less(o version) bool {
	for i := range v {
		if v[i] != o[i] {
			return v[i] < o[i]
		}
	}

	return false
}

// releaser runs a release. Tests swap the heavy parts (the builds, gh).
type releaser struct {
	Root string    // the checkout san runs from
	Work string    // where the clean checkout goes; removed after
	Out  io.Writer // progress
	GH   string    // the gh command

	Submodules []string

	// BuildTower builds the UI, vets and tests the tower and builds its three
	// binaries into <src>/golang/apps/san_tower/bin, stamped with tag.
	BuildTower func(ctx context.Context, src, tag string, log io.Writer) error

	// BuildExtension builds the extension into <src>/<extensionDir>/dist.
	BuildExtension func(ctx context.Context, src string, log io.Writer) error

	Now func() time.Time
}

func newReleaser(root string, out io.Writer) (*releaser, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}

	gh := os.Getenv("SAN_GH")
	if gh == "" {
		gh = "gh"
	}

	return &releaser{
		Root:           root,
		Work:           filepath.Join(cache, "san_knowledge", "release"),
		Out:            out,
		GH:             gh,
		Submodules:     releaseSubmodules,
		BuildTower:     buildTower,
		BuildExtension: buildExtension,
		Now:            time.Now,
	}, nil
}

// towerScript is the tower's build script here.
func towerScript() string {
	if runtime.GOOS == "windows" {
		return "build.ps1"
	}

	return "build.sh"
}

// buildTower runs the tower's build script, as release.yml does.
func buildTower(ctx context.Context, src, tag string, log io.Writer) error {
	dir := filepath.Join(src, filepath.FromSlash(towerDir))

	cmd := exec.CommandContext(ctx, "bash", towerScript())
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "pwsh", "-NoProfile", "-File", towerScript())
	}

	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "SAN_TOWER_VERSION="+tag)
	cmd.Stdout = log
	cmd.Stderr = log

	return runTree(cmd)
}

// runTree runs cmd; Ctrl+C stops it and everything it started (go test,
// node), not only the script.
func runTree(cmd *exec.Cmd) error {
	prepareTree(cmd)
	cmd.Cancel = func() error { return killTree(cmd) }

	return cmd.Run()
}

// buildExtension builds the San Remote extension, as release.yml does.
func buildExtension(ctx context.Context, src string, log io.Writer) error {
	dir := filepath.Join(src, filepath.FromSlash(extensionDir))

	for _, args := range [][]string{{"ci", "--no-audit", "--no-fund"}, {"run", "build"}} {
		cmd := exec.CommandContext(ctx, "npm", args...)
		cmd.Dir = dir
		cmd.Stdout = log
		cmd.Stderr = log

		err := runTree(cmd)
		if err != nil {
			return fmt.Errorf("npm %s: %w", strings.Join(args, " "), err)
		}
	}

	return nil
}

// refusal is a release that must not start (exit 2): what is wrong, and what
// to do about it.
type refusal struct{ msg string }

func (r *refusal) Error() string { return r.msg }

func refuse(format string, a ...any) error { return &refusal{fmt.Sprintf(format, a...)} }

// releaseCode is the exit code for a release's error: 2 refused, 1 failed.
func releaseCode(err error) int {
	var r *refusal
	if errors.As(err, &r) {
		return 2
	}

	return 1
}

// git runs git in dir. Fetch and push never ask for a password: they use
// gh's login, and fail instead of prompting.
func (r *releaser) git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{
		"-c", "core.quotepath=off",
		"-c", "credential.helper=",
		"-c", "credential.helper=!" + shellWord(r.GH) + " auth git-credential",
	}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never")

	var stderr bytes.Buffer

	cmd.Stderr = &stderr

	b, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}

	return strings.TrimSpace(string(b)), nil
}

// shellWord quotes s for the sh that git runs a credential helper with.
func shellWord(s string) string {
	if regexp.MustCompile(`^[A-Za-z0-9_./:-]+$`).MatchString(s) {
		return s
	}

	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// gh runs gh against releaseRepo and returns its output, or an error that
// carries what it printed.
func (r *releaser) gh(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, r.GH, args...)
	cmd.Dir = r.Root
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1")

	var stderr bytes.Buffer

	cmd.Stderr = &stderr

	b, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("gh %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}

	return strings.TrimSpace(string(b)), nil
}

func (r *releaser) say(format string, a ...any) {
	fmt.Fprintf(r.Out, format+"\n", a...)
}

// releaseRecord is release.json beside a build's files: what was built, from
// which commit, and the files' checksums, which --publish checks.
type releaseRecord struct {
	Tag    string        `json:"tag"`
	Commit string        `json:"commit"`
	Built  string        `json:"built"`
	Files  []releaseFile `json:"files"`
}

type releaseFile struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// assetNames are a release's files, as release.yml names them and as
// `san_tower update` looks for them.
func assetNames(tag string) []string {
	return []string{
		"san_tower-" + tag + "-windows-amd64.zip",
		"san_tower-" + tag + "-linux-amd64.tar.gz",
		"san_tower-" + tag + "-linux-arm64.tar.gz",
		"san_remote_extension-" + tag + ".zip",
	}
}

// releaseNotes is the text release.yml gives a release.
func releaseNotes(tag string) string {
	return "San Tower " + tag + ", with the San Remote browser extension.\n\n" +
		"- **san_tower-" + tag + "-windows-amd64.zip**: the tower for Windows, start.bat, the extension and a README with the setup.\n" +
		"- **san_tower-" + tag + "-linux-amd64.tar.gz**: the same for Linux.\n" +
		"- **san_tower-" + tag + "-linux-arm64.tar.gz**: the same for 64-bit ARM Linux, such as a Raspberry Pi.\n" +
		"- **san_remote_extension-" + tag + ".zip**: the extension alone (Chrome or Edge 135+: Load unpacked, then turn on Allow User Scripts).\n\n" +
		"Start the tower (`san_tower serve`), open http://127.0.0.1:7477, switch on the Browser Remote Server page, " +
		"install the extension and add a San Remote connection to http://127.0.0.1:7478. The README in the bundle has each step. " +
		"An installed tower updates itself to a newer release with `san_tower update`.\n"
}

// remoteTags are the v-tags on GitHub, name -> the commit each points at.
func (r *releaser) remoteTags(ctx context.Context) (map[string]string, error) {
	text, err := r.git(ctx, r.Root, "ls-remote", "--tags", "origin", "refs/tags/v*")
	if err != nil {
		return nil, err
	}

	tags := map[string]string{}

	for _, line := range strings.Split(text, "\n") {
		sha, ref, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok {
			continue
		}

		name := strings.TrimPrefix(ref, "refs/tags/")
		if peeled, ok := strings.CutSuffix(name, "^{}"); ok {
			tags[peeled] = sha // an annotated tag's commit wins over the tag object
		} else if _, seen := tags[name]; !seen {
			tags[name] = sha
		}
	}

	return tags, nil
}

// fetchOrigin fetches GitHub's main and returns its commit.
func (r *releaser) fetchOrigin(ctx context.Context) (string, error) {
	_, err := r.git(ctx, r.Root, "fetch", "--quiet", "origin", "main")
	if err != nil {
		return "", fmt.Errorf("fetching GitHub's main: %w", err)
	}

	return r.git(ctx, r.Root, "rev-parse", "refs/remotes/origin/main")
}

// fetchMain fetches GitHub's main and returns it, refusing unless this
// checkout's main is the same commit.
func (r *releaser) fetchMain(ctx context.Context) (string, error) {
	theirs, err := r.fetchOrigin(ctx)
	if err != nil {
		return "", err
	}

	ours, err := r.git(ctx, r.Root, "rev-parse", "refs/heads/main")
	if err != nil {
		return "", refuse("this checkout has no main branch")
	}

	if ours != theirs {
		counts, _ := r.git(ctx, r.Root, "rev-list", "--left-right", "--count", "refs/heads/main...refs/remotes/origin/main")
		ahead, behind, _ := strings.Cut(counts, "\t")

		return "", refuse("your main is not GitHub's main (%s ahead, %s behind): push or pull first, "+
			"so the release is exactly what GitHub has", ahead, behind)
	}

	return theirs, nil
}

// build is `san release <tag>`.
func (r *releaser) build(ctx context.Context, tag string) error {
	if _, ok := parseTag(tag); !ok {
		return refuse("%q is not a release tag: want v<major>.<minor>.<patch>, such as v1.10.0", tag)
	}

	commit, err := r.preflight(ctx, tag)
	if err != nil {
		return err
	}

	out := filepath.Join(r.Root, filepath.FromSlash(releaseDir), tag)

	err = os.RemoveAll(out)
	if err == nil {
		err = os.MkdirAll(out, 0o755)
	}

	if err != nil {
		return err
	}

	logPath := filepath.Join(out, "build.log")

	logFile, err := os.Create(logPath)
	if err != nil {
		return err
	}

	defer logFile.Close()

	src := filepath.Join(r.Work, tag)
	defer removeTree(src)

	started := r.Now()

	what := "checking out " + commit[:7] + " (GitHub's main)"
	if len(r.Submodules) > 0 {
		what += ", with " + strings.Join(r.Submodules, " and ") + " at their pins"
	}

	steps := []struct {
		name string
		run  func() error
	}{
		{what, func() error { return r.checkout(ctx, src, commit, logFile) }},
		{"building the tower: UI, vet, test, three binaries (" + towerDir + "/" + towerScript() + ")", func() error {
			return r.BuildTower(ctx, src, tag, logFile)
		}},
		{"building the extension (" + extensionDir + ")", func() error { return r.BuildExtension(ctx, src, logFile) }},
	}

	for _, s := range steps {
		r.say("→ %s", s.name)

		t := r.Now()

		err := s.run()
		if err != nil {
			fmt.Fprintf(logFile, "\n%v\n", err)
			_ = logFile.Sync()

			r.say("✗ %v; the last lines of %s:", err, rel(r.Root, logPath))
			printTail(r.Out, logPath, 30)

			return fmt.Errorf("the build of %s failed; nothing was tagged or published", tag)
		}

		r.say("  done in %s", r.Now().Sub(t).Round(time.Second))
	}

	r.say("→ packaging")

	files, err := r.pack(ctx, src, out, tag, commit)
	if err != nil {
		return fmt.Errorf("packaging: %w", err)
	}

	r.say("→ checking the files")

	problems := checkRelease(ctx, out, tag, commit, r.readBlob(ctx, commit))
	for _, line := range problems.passed {
		r.say("  ✓ %s", line)
	}

	if len(problems.failed) > 0 {
		for _, p := range problems.failed {
			r.say("  ✗ %s", p)
		}

		return fmt.Errorf("%d check(s) failed; nothing was tagged or published (the files stay in %s)",
			len(problems.failed), rel(r.Root, out))
	}

	rec := releaseRecord{Tag: tag, Commit: commit, Built: r.Now().Format(time.RFC3339), Files: files}

	data, err := json.MarshalIndent(rec, "", "  ")
	if err == nil {
		err = os.WriteFile(filepath.Join(out, "release.json"), append(data, '\n'), 0o644)
	}

	if err == nil {
		err = os.WriteFile(filepath.Join(out, "notes.md"), []byte(releaseNotes(tag)), 0o644)
	}

	if err != nil {
		return err
	}

	_, err = r.git(ctx, r.Root, "tag", "-a", tag, "-m", "San Tower "+tag, commit)
	if err != nil {
		return err
	}

	r.say("")

	for _, f := range files {
		r.say("  %-40s %9s", f.Name, size(f.Size))
	}

	r.say("✓ %s built from %s in %s, in %s", tag, commit[:7], r.Now().Sub(started).Round(time.Second), rel(r.Root, out))
	r.say("  tag %s made here at %s; nothing is on GitHub yet", tag, commit[:7])
	r.say("  the release notes are %s: add a \"What's new\" there before publishing", rel(r.Root, filepath.Join(out, "notes.md")))
	r.say("  next: san release %s --publish", tag)

	return nil
}

// preflight refuses a build that must not start, and returns the commit to
// build: GitHub's main.
func (r *releaser) preflight(ctx context.Context, tag string) (string, error) {
	_, err := r.gh(ctx, "auth", "status")
	if err != nil {
		return "", refuse("gh is not logged in to GitHub (gh auth login): publishing needs it")
	}

	commit, err := r.fetchMain(ctx)
	if err != nil {
		return "", err
	}

	if _, err := r.git(ctx, r.Root, "rev-parse", "-q", "--verify", "refs/tags/"+tag); err == nil {
		return "", refuse("tag %s exists here already; to build it again, delete it first: git tag -d %s", tag, tag)
	}

	remote, err := r.remoteTags(ctx)
	if err != nil {
		return "", err
	}

	if _, ok := remote[tag]; ok {
		return "", refuse("tag %s is on GitHub already", tag)
	}

	local, err := r.git(ctx, r.Root, "tag", "-l", "v*")
	if err != nil {
		return "", err
	}

	want, _ := parseTag(tag)
	newest, newestTag := version{}, ""

	for _, t := range append(strings.Fields(local), mapKeys(remote)...) {
		if v, ok := parseTag(t); ok && newest.less(v) {
			newest, newestTag = v, t
		}
	}

	if newestTag != "" && !newest.less(want) {
		return "", refuse("%s is not newer than %s, the newest tag: towers only update to a newer version", tag, newestTag)
	}

	if url, err := r.gh(ctx, "release", "view", tag, "-R", releaseRepo, "--json", "url", "--jq", ".url"); err == nil {
		return "", refuse("GitHub has a release %s already (%s)", tag, url)
	}

	if wf, err := r.git(ctx, r.Root, "show", commit+":.github/workflows/release.yml"); err == nil && startsOnTagPush(wf) {
		r.say("⚠ release.yml at %s still starts when a tag is pushed: publishing will start it too "+
			"(it fails within seconds while the account's jobs do not start)", commit[:7])
	}

	return commit, nil
}

// startsOnTagPush says whether a workflow file runs when a tag is pushed.
func startsOnTagPush(wf string) bool {
	return regexp.MustCompile(`(?m)^\s+push:\s*\n(\s+.*\n)*?\s+tags:`).MatchString(strings.ReplaceAll(wf, "\r\n", "\n"))
}

func mapKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	return keys
}

// checkout makes a clean checkout of commit at src, sharing this checkout's
// objects, with the submodules at their pinned commits.
func (r *releaser) checkout(ctx context.Context, src, commit string, log io.Writer) error {
	removeTree(src)

	err := os.MkdirAll(filepath.Dir(src), 0o755)
	if err != nil {
		return err
	}

	run := func(dir string, args ...string) error {
		text, err := r.git(ctx, dir, args...)
		fmt.Fprintf(log, "$ git %s\n%s\n", strings.Join(args, " "), text)

		return err
	}

	err = run(r.Root, "clone", "--quiet", "--shared", "--no-checkout", r.Root, src)
	if err == nil {
		err = run(src, "checkout", "--quiet", "--detach", commit)
	}

	if err == nil && len(r.Submodules) > 0 {
		err = run(src, append([]string{"submodule", "update", "--init", "--quiet", "--"}, r.Submodules...)...)
	}

	return err
}

// readBlob reads a file as committed (LF line endings, as release.yml's
// Linux job packages it).
func (r *releaser) readBlob(ctx context.Context, commit string) func(string) ([]byte, error) {
	return func(p string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "git", "cat-file", "blob", commit+":"+p)
		cmd.Dir = r.Root

		return cmd.Output()
	}
}

// bundleEntry is a file in a release archive.
type bundleEntry struct {
	Name string // slash path inside the archive
	Data []byte
	Mode fs.FileMode
}

// pack writes the four files into out and returns their sizes and
// checksums. The layout is release.yml's: a san_tower/ folder with the
// binary, README.txt, the extension and (Windows) start.bat; the extension
// alone with its files at the top.
func (r *releaser) pack(ctx context.Context, src, out, tag, commit string) ([]releaseFile, error) {
	blob := r.readBlob(ctx, commit)

	readme, err := blob(bundleFiles + "/README.txt")
	if err != nil {
		return nil, fmt.Errorf("%s/README.txt at %s: %w", bundleFiles, commit[:7], err)
	}

	startBat, err := blob(bundleFiles + "/start.bat")
	if err != nil {
		return nil, fmt.Errorf("%s/start.bat at %s: %w", bundleFiles, commit[:7], err)
	}

	ext, err := readTree(filepath.Join(src, filepath.FromSlash(extensionDir), "dist"))
	if err != nil {
		return nil, fmt.Errorf("the extension's dist: %w", err)
	}

	ext, err = stampManifest(ext, tag)
	if err != nil {
		return nil, err
	}

	bin := filepath.Join(src, filepath.FromSlash(towerDir), "bin")

	readBin := func(name string) ([]byte, error) {
		return os.ReadFile(filepath.Join(bin, name))
	}

	stage := func(binName string, binData []byte, extra ...bundleEntry) []bundleEntry {
		entries := []bundleEntry{{Name: "san_tower/README.txt", Data: readme, Mode: 0o644}}
		for _, e := range ext {
			entries = append(entries, bundleEntry{Name: "san_tower/san_remote_extension/" + e.Name, Data: e.Data, Mode: 0o644})
		}

		entries = append(entries, bundleEntry{Name: "san_tower/" + binName, Data: binData, Mode: 0o755})

		return append(entries, extra...)
	}

	names := assetNames(tag)
	var files []releaseFile

	write := func(name string, w func(io.Writer) error) error {
		f, err := os.Create(filepath.Join(out, name))
		if err != nil {
			return err
		}

		h := sha256.New()
		n := &countWriter{}

		err = w(io.MultiWriter(f, h, n))
		if cerr := f.Close(); err == nil {
			err = cerr
		}

		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}

		files = append(files, releaseFile{Name: name, Size: n.n, SHA256: hex.EncodeToString(h.Sum(nil))})

		return nil
	}

	now := r.Now()

	winBin, err := readBin("san_tower.exe")
	if err != nil {
		return nil, err
	}

	err = write(names[0], func(w io.Writer) error {
		return writeZip(w, stage("san_tower.exe", winBin, bundleEntry{Name: "san_tower/start.bat", Data: crlf(startBat), Mode: 0o644}), now)
	})
	if err != nil {
		return nil, err
	}

	for i, binName := range []string{"san_tower", "san_tower-linux-arm64"} {
		data, err := readBin(binName)
		if err != nil {
			return nil, err
		}

		err = write(names[1+i], func(w io.Writer) error { return writeBundleTar(w, stage("san_tower", data), now) })
		if err != nil {
			return nil, err
		}
	}

	err = write(names[3], func(w io.Writer) error { return writeZip(w, ext, now) })
	if err != nil {
		return nil, err
	}

	return files, nil
}

type countWriter struct{ n int64 }

func (c *countWriter) Write(p []byte) (int, error) {
	c.n += int64(len(p))

	return len(p), nil
}

// crlf gives every line a CRLF ending, as release.yml's sed does to
// start.bat.
func crlf(b []byte) []byte {
	s := strings.ReplaceAll(string(b), "\r\n", "\n")
	s = strings.ReplaceAll(s, "\n", "\r\n")

	return []byte(s)
}

// readTree reads every file under dir, as slash paths in a fixed order.
func readTree(dir string) ([]bundleEntry, error) {
	var entries []bundleEntry

	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}

		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}

		name, _ := filepath.Rel(dir, p)
		entries = append(entries, bundleEntry{Name: filepath.ToSlash(name), Data: data, Mode: 0o644})

		return nil
	})
	if err == nil && len(entries) == 0 {
		err = errors.New(dir + " is empty")
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })

	return entries, err
}

// stampManifest gives the extension's manifest.json the tag's version, as
// release.yml's jq does: Chrome takes up to four numbers, so v1.2.3 is
// "1.2.3", and version_name is the whole tag. Keys keep their order.
func stampManifest(ext []bundleEntry, tag string) ([]bundleEntry, error) {
	for i, e := range ext {
		if e.Name != "manifest.json" {
			continue
		}

		data, err := setJSONFields(e.Data, [][2]string{{"version", strings.TrimPrefix(tag, "v")}, {"version_name", tag}})
		if err != nil {
			return nil, fmt.Errorf("the extension's manifest.json: %w", err)
		}

		ext[i].Data = data

		return ext, nil
	}

	return nil, errors.New("the extension's dist has no manifest.json")
}

// setJSONFields sets string fields of a JSON object, keeping the other keys
// and their order; a new key goes last (as jq puts it).
func setJSONFields(data []byte, fields [][2]string) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(data))

	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}

	type pair struct {
		key string
		val json.RawMessage
	}

	var pairs []pair

	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}

		key, _ := tok.(string)

		var val json.RawMessage

		err = dec.Decode(&val)
		if err != nil {
			return nil, err
		}

		pairs = append(pairs, pair{key, val})
	}

	for _, f := range fields {
		val, _ := json.Marshal(f[1])

		found := false

		for i := range pairs {
			if pairs[i].key == f[0] {
				pairs[i].val, found = val, true
			}
		}

		if !found {
			pairs = append(pairs, pair{f[0], val})
		}
	}

	var b bytes.Buffer

	b.WriteByte('{')

	for i, p := range pairs {
		if i > 0 {
			b.WriteByte(',')
		}

		key, _ := json.Marshal(p.key)
		b.Write(key)
		b.WriteByte(':')

		err := json.Compact(&b, p.val)
		if err != nil {
			return nil, err
		}
	}

	b.WriteByte('}')

	var pretty bytes.Buffer

	err = json.Indent(&pretty, b.Bytes(), "", "  ")
	if err != nil {
		return nil, err
	}

	pretty.WriteByte('\n')

	return pretty.Bytes(), nil
}

// dirsOf are the folders above the entries' files, each once, parents first.
func dirsOf(entries []bundleEntry) []string {
	seen := map[string]bool{}

	var dirs []string

	for _, e := range entries {
		var chain []string
		for d := path.Dir(e.Name); d != "." && !seen[d]; d = path.Dir(d) {
			seen[d] = true
			chain = append(chain, d)
		}

		for i := len(chain) - 1; i >= 0; i-- {
			dirs = append(dirs, chain[i])
		}
	}

	return dirs
}

// writeZip writes the entries as a zip, with their folders (as `zip -r`
// does) when they have any.
func writeZip(w io.Writer, entries []bundleEntry, mod time.Time) error {
	zw := zip.NewWriter(w)

	for _, d := range dirsOf(entries) {
		h := &zip.FileHeader{Name: d + "/", Modified: mod}
		h.SetMode(fs.ModeDir | 0o755)

		_, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
	}

	for _, e := range entries {
		h := &zip.FileHeader{Name: e.Name, Method: zip.Deflate, Modified: mod}
		h.SetMode(e.Mode)

		f, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}

		_, err = f.Write(e.Data)
		if err != nil {
			return err
		}
	}

	return zw.Close()
}

// writeBundleTar writes the entries as a gzipped tar with their folders, as
// `tar -czf` of the staged folder does, keeping the binary's executable bit.
func writeBundleTar(w io.Writer, entries []bundleEntry, mod time.Time) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)

	for _, d := range dirsOf(entries) {
		err := tw.WriteHeader(&tar.Header{Name: d + "/", Typeflag: tar.TypeDir, Mode: 0o755, ModTime: mod})
		if err != nil {
			return err
		}
	}

	for _, e := range entries {
		err := tw.WriteHeader(&tar.Header{
			Name: e.Name, Typeflag: tar.TypeReg, Mode: int64(e.Mode.Perm()), Size: int64(len(e.Data)), ModTime: mod,
		})
		if err != nil {
			return err
		}

		_, err = tw.Write(e.Data)
		if err != nil {
			return err
		}
	}

	err := tw.Close()
	if err != nil {
		return err
	}

	return gz.Close()
}

// checks are what checkRelease found.
type checks struct {
	passed, failed []string
}

func (c *checks) ok(cond bool, pass, fail string) {
	if cond {
		c.passed = append(c.passed, pass)
	} else {
		c.failed = append(c.failed, fail)
	}
}

// checkRelease opens the four files in out and checks what `san_tower
// update` and a person setting it up rely on: every entry under san_tower/,
// the binary at its top for the right OS and CPU, stamped with tag and built
// from commit with no local changes, the Linux binaries executable, start.bat
// with CRLF, README.txt as committed, the extension's manifest at the tag's
// version, and the binary for this machine printing the tag for --version.
func checkRelease(ctx context.Context, out, tag, commit string, blob func(string) ([]byte, error)) checks {
	var c checks

	names := assetNames(tag)
	readme, _ := blob(bundleFiles + "/README.txt")
	num := strings.TrimPrefix(tag, "v")

	type bundle struct {
		file, goos, goarch, binName string
	}

	bundles := []bundle{
		{names[0], "windows", "amd64", "san_tower.exe"},
		{names[1], "linux", "amd64", "san_tower"},
		{names[2], "linux", "arm64", "san_tower"},
	}

	tmp, err := os.MkdirTemp("", "san-release-check-")
	if err != nil {
		c.failed = append(c.failed, err.Error())

		return c
	}

	defer os.RemoveAll(tmp)

	var ran bool

	for _, b := range bundles {
		entries, err := readArchive(filepath.Join(out, b.file))
		if err != nil {
			c.failed = append(c.failed, fmt.Sprintf("%s: %v", b.file, err))

			continue
		}

		byName := map[string]archived{}
		outside := 0

		for _, e := range entries {
			byName[e.Name] = e
			if !strings.HasPrefix(e.Name, "san_tower/") {
				outside++
			}
		}

		c.ok(outside == 0, b.file+": everything under san_tower/", fmt.Sprintf("%s: %d entries outside san_tower/", b.file, outside))

		binEntry, ok := byName["san_tower/"+b.binName]
		if !ok {
			c.failed = append(c.failed, fmt.Sprintf("%s: no san_tower/%s", b.file, b.binName))

			continue
		}

		if b.goos != "windows" {
			c.ok(binEntry.Mode&0o111 == 0o111, b.file+": san_tower is executable ("+binEntry.Mode.Perm().String()+")",
				fmt.Sprintf("%s: san_tower is not executable (%s)", b.file, binEntry.Mode.Perm()))
		}

		binPath := filepath.Join(tmp, b.goos+"-"+b.goarch+"-"+b.binName)

		err = os.WriteFile(binPath, binEntry.Data, 0o755)
		if err != nil {
			c.failed = append(c.failed, err.Error())

			continue
		}

		info, err := buildInfo(ctx, binPath)
		if err != nil {
			c.failed = append(c.failed, fmt.Sprintf("%s: %v", b.file, err))
		} else {
			c.ok(info["GOOS"] == b.goos && info["GOARCH"] == b.goarch,
				fmt.Sprintf("%s: a %s/%s binary", b.file, b.goos, b.goarch),
				fmt.Sprintf("%s: the binary is %s/%s, want %s/%s", b.file, info["GOOS"], info["GOARCH"], b.goos, b.goarch))
			c.ok(strings.Contains(info["-ldflags"], "main.version="+tag),
				fmt.Sprintf("%s: stamped %s", b.file, tag),
				fmt.Sprintf("%s: not stamped %s (-ldflags %q)", b.file, tag, info["-ldflags"]))
			c.ok(info["vcs.revision"] == commit && info["vcs.modified"] == "false",
				fmt.Sprintf("%s: built from %s, no local changes", b.file, commit[:7]),
				fmt.Sprintf("%s: built from %q (modified %q), want %s unmodified", b.file, info["vcs.revision"], info["vcs.modified"], commit[:7]))
		}

		if b.goos == runtime.GOOS && b.goarch == runtime.GOARCH && !ran {
			ran = true
			text, err := runVersion(ctx, binPath)
			c.ok(err == nil && strings.Contains(text, tag),
				fmt.Sprintf("%s: --version says %q", b.file, text),
				fmt.Sprintf("%s: --version says %q (%v), want %s", b.file, text, err, tag))
		}

		r, ok := byName["san_tower/README.txt"]
		c.ok(ok && bytes.Equal(r.Data, readme), b.file+": README.txt as committed", b.file+": README.txt missing or not as committed")

		checkManifest(&c, b.file, byName["san_tower/san_remote_extension/manifest.json"].Data, num, tag)

		if b.goos == "windows" {
			s, ok := byName["san_tower/start.bat"]
			c.ok(ok && len(s.Data) > 0 && !bytes.Contains(bytes.ReplaceAll(s.Data, []byte("\r\n"), nil), []byte("\n")),
				b.file+": start.bat with CRLF line endings", b.file+": start.bat missing or not CRLF")
		}
	}

	ext, err := readArchive(filepath.Join(out, names[3]))
	if err != nil {
		c.failed = append(c.failed, fmt.Sprintf("%s: %v", names[3], err))

		return c
	}

	var manifest []byte

	for _, e := range ext {
		if e.Name == "manifest.json" {
			manifest = e.Data
		}
	}

	checkManifest(&c, names[3], manifest, num, tag)

	if !ran {
		c.passed = append(c.passed, "no bundle for "+runtime.GOOS+"/"+runtime.GOARCH+" to run --version with here")
	}

	return c
}

func checkManifest(c *checks, file string, data []byte, num, tag string) {
	var m struct {
		Version     string `json:"version"`
		VersionName string `json:"version_name"`
	}

	err := json.Unmarshal(data, &m)
	c.ok(err == nil && m.Version == num && m.VersionName == tag,
		fmt.Sprintf("%s: the extension's manifest is version %s (%s)", file, num, tag),
		fmt.Sprintf("%s: the extension's manifest is version %q (%q), want %s (%s)", file, m.Version, m.VersionName, num, tag))
}

// archived is a file read back from a release archive.
type archived struct {
	Name string
	Data []byte
	Mode fs.FileMode
}

// readArchive reads a .zip or .tar.gz's files (not its folders).
func readArchive(file string) ([]archived, error) {
	var files []archived

	if strings.HasSuffix(file, ".zip") {
		z, err := zip.OpenReader(file)
		if err != nil {
			return nil, err
		}

		defer z.Close()

		for _, f := range z.File {
			if f.FileInfo().IsDir() {
				continue
			}

			rc, err := f.Open()
			if err != nil {
				return nil, err
			}

			data, err := io.ReadAll(rc)
			rc.Close()

			if err != nil {
				return nil, err
			}

			files = append(files, archived{f.Name, data, f.Mode()})
		}

		return files, nil
	}

	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}

	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}

	tr := tar.NewReader(gz)

	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}

		if err != nil {
			return nil, err
		}

		if h.Typeflag != tar.TypeReg {
			continue
		}

		data, err := io.ReadAll(tr)
		if err != nil {
			return nil, err
		}

		files = append(files, archived{h.Name, data, fs.FileMode(h.Mode).Perm()})
	}
}

// buildInfo is `go version -m`'s build lines for a Go binary of any OS:
// GOOS, GOARCH, -ldflags, vcs.revision, vcs.modified.
func buildInfo(ctx context.Context, file string) (map[string]string, error) {
	out, err := exec.CommandContext(ctx, "go", "version", "-m", file).Output()
	if err != nil {
		return nil, fmt.Errorf("go version -m: %w", err)
	}

	info := map[string]string{}

	for _, line := range strings.Split(string(out), "\n") {
		f := strings.SplitN(strings.TrimSpace(line), "\t", 2)
		if len(f) == 2 && f[0] == "build" {
			k, v, _ := strings.Cut(f[1], "=")
			info[k] = strings.Trim(v, `"`)
		}
	}

	return info, nil
}

// runVersion runs a binary with --version, as `san_tower update` does
// before it installs one.
func runVersion(ctx context.Context, file string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, file, "--version").CombinedOutput()

	return strings.TrimSpace(string(out)), err
}

// publish is `san release <tag> --publish`.
func (r *releaser) publish(ctx context.Context, tag string) error {
	if _, ok := parseTag(tag); !ok {
		return refuse("%q is not a release tag: want v<major>.<minor>.<patch>, such as v1.10.0", tag)
	}

	out := filepath.Join(r.Root, filepath.FromSlash(releaseDir), tag)

	data, err := os.ReadFile(filepath.Join(out, "release.json"))
	if err != nil {
		return refuse("no build of %s here (%s): run san release %s first", tag, rel(r.Root, out), tag)
	}

	var rec releaseRecord

	err = json.Unmarshal(data, &rec)
	if err != nil || rec.Tag != tag || len(rec.Commit) != 40 {
		return refuse("%s/release.json is not a build of %s: build again", rel(r.Root, out), tag)
	}

	var paths []string

	for _, f := range rec.Files {
		p := filepath.Join(out, f.Name)

		sum, n, err := fileSum(p)
		if err != nil || sum != f.SHA256 || n != f.Size {
			return refuse("%s changed or went missing since the build: build again (git tag -d %s first)", f.Name, tag)
		}

		paths = append(paths, p)
	}

	if len(paths) != 4 {
		return refuse("%s/release.json lists %d files, want 4: build again", rel(r.Root, out), len(paths))
	}

	notes := filepath.Join(out, "notes.md")
	if _, err := os.Stat(notes); err != nil {
		return refuse("%s is missing: build again", rel(r.Root, notes))
	}

	_, err = r.gh(ctx, "auth", "status")
	if err != nil {
		return refuse("gh is not logged in to GitHub (gh auth login)")
	}

	tagged, err := r.git(ctx, r.Root, "rev-parse", "-q", "--verify", "refs/tags/"+tag+"^{commit}")
	if err != nil || tagged != rec.Commit {
		return refuse("tag %s here does not point at the build's commit %s: build again (git tag -d %s first)", tag, rec.Commit[:7], tag)
	}

	main, err := r.fetchOrigin(ctx)
	if err != nil {
		return err
	}

	if main != rec.Commit {
		return refuse("GitHub's main moved since the build (%s, now %s): build again (git tag -d %s first)",
			rec.Commit[:7], main[:7], tag)
	}

	remote, err := r.remoteTags(ctx)
	if err != nil {
		return err
	}

	if at, ok := remote[tag]; ok && at != rec.Commit {
		return refuse("tag %s is on GitHub already, at another commit (%s)", tag, at[:7])
	}

	if url, err := r.gh(ctx, "release", "view", tag, "-R", releaseRepo, "--json", "url", "--jq", ".url"); err == nil {
		return refuse("GitHub has a release %s already (%s)", tag, url)
	}

	if _, ok := remote[tag]; ok {
		r.say("→ tag %s is on GitHub already (an earlier --publish pushed it)", tag)
	} else {
		r.say("→ pushing tag %s (%s)", tag, rec.Commit[:7])

		_, err = r.git(ctx, r.Root, "push", "--quiet", "origin", "refs/tags/"+tag)
		if err != nil {
			return fmt.Errorf("pushing the tag: %w", err)
		}
	}

	var total int64
	for _, f := range rec.Files {
		total += f.Size
	}

	r.say("→ creating the release and uploading its 4 files (%s; this can take minutes)", size(total))

	args := append([]string{"release", "create", tag}, paths...)
	args = append(args, "-R", releaseRepo, "--title", "San Tower "+tag, "--notes-file", notes, "--verify-tag", "--latest")

	_, err = r.gh(ctx, args...)
	if err != nil {
		return fmt.Errorf("creating the release (the tag is pushed; run --publish again to retry, "+
			"after deleting a half-made release with gh release delete %s -R %s): %w", tag, releaseRepo, err)
	}

	text, err := r.gh(ctx, "api", "repos/"+releaseRepo+"/releases/latest")
	if err != nil {
		return fmt.Errorf("reading the release back: %w", err)
	}

	var latest struct {
		Tag    string `json:"tag_name"`
		URL    string `json:"html_url"`
		Assets []struct {
			Name string `json:"name"`
			Size int64  `json:"size"`
		} `json:"assets"`
	}

	err = json.Unmarshal([]byte(text), &latest)
	if err != nil {
		return fmt.Errorf("reading the release back: %w", err)
	}

	if latest.Tag != tag {
		return fmt.Errorf("GitHub's latest release is %s, not %s: towers would not update to it", latest.Tag, tag)
	}

	got := map[string]int64{}
	for _, a := range latest.Assets {
		got[a.Name] = a.Size
	}

	for _, f := range rec.Files {
		if got[f.Name] != f.Size {
			return fmt.Errorf("the release's %s is %d bytes on GitHub, want %d", f.Name, got[f.Name], f.Size)
		}
	}

	r.say("✓ %s published: %s", tag, latest.URL)
	r.say("  it is GitHub's latest release, with its 4 files; san_tower update installs it")

	return nil
}

func fileSum(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}

	defer f.Close()

	h := sha256.New()

	n, err := io.Copy(h, f)

	return hex.EncodeToString(h.Sum(nil)), n, err
}

// rel is p from root, with slashes, for messages.
func rel(root, p string) string {
	r, err := filepath.Rel(root, p)
	if err != nil {
		return p
	}

	return filepath.ToSlash(r)
}

// removeTree removes dir, including the read-only files git and npm leave
// (os.RemoveAll stops at those on Windows).
func removeTree(dir string) {
	if os.RemoveAll(dir) == nil {
		return
	}

	_ = filepath.WalkDir(dir, func(p string, _ fs.DirEntry, _ error) error {
		_ = os.Chmod(p, 0o700)

		return nil
	})

	_ = os.RemoveAll(dir)
}
