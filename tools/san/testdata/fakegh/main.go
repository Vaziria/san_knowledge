// Command fakegh stands in for gh in tools/san's release tests. Its state is
// a folder ($FAKEGH_DIR): a file logged-out makes `auth status` fail,
// fail-create makes `release create` fail, and releases/<tag>/ holds a made
// release (its files, title, notes and order). `release create
// --verify-tag` checks the tag in the bare repo $FAKEGH_ORIGIN, as gh checks
// GitHub's.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

func main() {
	dir := os.Getenv("FAKEGH_DIR")
	args := os.Args[1:]

	_ = os.MkdirAll(dir, 0o755)

	f, err := os.OpenFile(filepath.Join(dir, "calls.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err == nil {
		fmt.Fprintln(f, strings.Join(args, " "))
		f.Close()
	}

	has := func(name string) bool {
		_, err := os.Stat(filepath.Join(dir, name))

		return err == nil
	}

	fail := func(format string, a ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", a...)
		os.Exit(1)
	}

	switch {
	case len(args) >= 2 && args[0] == "auth" && args[1] == "status":
		if has("logged-out") {
			fail("You are not logged into any GitHub hosts.")
		}

	case len(args) >= 2 && args[0] == "auth" && args[1] == "git-credential":
		_, _ = io.Copy(io.Discard, os.Stdin)

	case len(args) >= 3 && args[0] == "release" && args[1] == "view":
		if !has(filepath.Join("releases", args[2])) {
			fail("release not found")
		}

		fmt.Println("https://github.example/releases/tag/" + args[2])

	case len(args) >= 3 && args[0] == "release" && args[1] == "create":
		create(dir, args[2], args[3:], has("fail-create"), fail)

	case len(args) == 2 && args[0] == "api" && strings.HasSuffix(args[1], "/releases/latest"):
		latest(dir, fail)

	default:
		fail("fakegh: unknown call %q", args)
	}
}

func create(dir, tag string, rest []string, failNow bool, fail func(string, ...any)) {
	var files []string

	flags := map[string]string{}

	for i := 0; i < len(rest); i++ {
		a := rest[i]
		switch a {
		case "--verify-tag", "--latest":
			flags[a] = "yes"
		case "-R", "--title", "--notes-file":
			if i+1 < len(rest) {
				flags[a] = rest[i+1]
				i++
			}
		default:
			files = append(files, a)
		}
	}

	if failNow {
		fail("HTTP 502: upload failed")
	}

	if flags["--verify-tag"] == "yes" {
		err := exec.Command("git", "--git-dir", os.Getenv("FAKEGH_ORIGIN"), "rev-parse", "-q", "--verify", "refs/tags/"+tag).Run()
		if err != nil {
			fail("tag %s doesn't exist in the repo, aborting due to --verify-tag flag", tag)
		}
	}

	rel := filepath.Join(dir, "releases", tag)
	_ = os.MkdirAll(filepath.Join(rel, "assets"), 0o755)

	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			fail("%v", err)
		}

		_ = os.WriteFile(filepath.Join(rel, "assets", filepath.Base(f)), data, 0o644)
	}

	notes, _ := os.ReadFile(flags["--notes-file"])
	_ = os.WriteFile(filepath.Join(rel, "notes.md"), notes, 0o644)

	meta, _ := json.Marshal(flags)
	_ = os.WriteFile(filepath.Join(rel, "flags.json"), meta, 0o644)

	entries, _ := os.ReadDir(filepath.Join(dir, "releases"))
	_ = os.WriteFile(filepath.Join(rel, "seq"), []byte(strconv.Itoa(len(entries))), 0o644)
}

func latest(dir string, fail func(string, ...any)) {
	entries, _ := os.ReadDir(filepath.Join(dir, "releases"))

	best, bestSeq := "", -1

	for _, e := range entries {
		b, _ := os.ReadFile(filepath.Join(dir, "releases", e.Name(), "seq"))

		n, _ := strconv.Atoi(string(b))
		if n > bestSeq {
			best, bestSeq = e.Name(), n
		}
	}

	if best == "" {
		fail("HTTP 404: Not Found")
	}

	type asset struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	}

	var assets []asset

	files, _ := os.ReadDir(filepath.Join(dir, "releases", best, "assets"))
	for _, f := range files {
		info, _ := f.Info()
		assets = append(assets, asset{f.Name(), info.Size()})
	}

	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
		"tag_name": best,
		"html_url": "https://github.example/releases/tag/" + best,
		"assets":   assets,
	})
}
