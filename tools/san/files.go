package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// sentFile is one file of a suite's folder as it goes to the e2e PC.
type sentFile struct {
	// Path is repo-relative, with forward slashes.
	Path string
	Hash string
	Data []byte
	Mode int64
	Time time.Time
}

// collectFiles lists what the roots hold on disk: committed and new files
// alike (git ls-files --cached --others --exclude-standard, run in each root,
// so a submodule lists its own files), never what git ignores, node_modules,
// .env files or browser_profiles. A text file git keeps with LF but this
// Windows checkout has with CRLF goes as LF, as a Linux checkout has it.
func collectFiles(root string, roots []string) ([]sentFile, error) {
	var files []sentFile

	for _, r := range roots {
		dir := filepath.Join(root, filepath.FromSlash(r))

		listed, err := lsFiles(dir)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", r, err)
		}

		for _, l := range listed {
			if skipPath(l.path) {
				continue
			}

			full := filepath.Join(dir, filepath.FromSlash(l.path))

			fi, err := os.Lstat(full)
			if err != nil || !fi.Mode().IsRegular() {
				// Deleted but still in the index, a submodule's gitlink, a
				// symlink: nothing to send.
				continue
			}

			data, err := os.ReadFile(full)
			if err != nil {
				return nil, err
			}

			if l.toLF {
				data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
			}

			sum := sha256.Sum256(data)
			mode := int64(0o644)

			if strings.HasSuffix(l.path, ".sh") || l.exec {
				mode = 0o755
			}

			files = append(files, sentFile{
				Path: r + "/" + l.path,
				Hash: hex.EncodeToString(sum[:]),
				Data: data,
				Mode: mode,
				Time: fi.ModTime(),
			})
		}
	}

	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })

	for i := 1; i < len(files); i++ {
		if files[i].Path == files[i-1].Path {
			return nil, fmt.Errorf("%s is listed twice (a root inside another?)", files[i].Path)
		}
	}

	return files, nil
}

type listedFile struct {
	path string
	toLF bool
	exec bool
}

// lsFiles runs git ls-files in dir: the files with their line endings (git
// --eol: i/ is the index's, w/ the working tree's) and the index's mode.
func lsFiles(dir string) ([]listedFile, error) {
	eol, err := gitOut(dir, "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--eol")
	if err != nil {
		return nil, err
	}

	staged, err := gitOut(dir, "ls-files", "-z", "--cached", "--stage")
	if err != nil {
		return nil, err
	}

	execs := map[string]bool{}

	for _, rec := range strings.Split(staged, "\x00") {
		meta, p, ok := strings.Cut(rec, "\t")
		if ok && strings.HasPrefix(meta, "100755 ") {
			execs[p] = true
		}
	}

	var out []listedFile

	seen := map[string]bool{}

	for _, rec := range strings.Split(eol, "\x00") {
		meta, p, ok := strings.Cut(rec, "\t")
		if !ok || p == "" || seen[p] {
			continue
		}

		seen[p] = true

		if strings.ContainsAny(p, "\n\r") {
			return nil, fmt.Errorf("a file name with a line break: %q", p)
		}

		f := strings.Fields(meta)
		index, work := "", ""

		for _, x := range f {
			switch {
			case strings.HasPrefix(x, "i/"):
				index = strings.TrimPrefix(x, "i/")
			case strings.HasPrefix(x, "w/"):
				work = strings.TrimPrefix(x, "w/")
			}
		}

		// i/lf or i/none (an empty file) is what git keeps; "" is an untracked
		// file, whose CRLF lines a Linux checkout would not have either.
		toLF := work == "crlf" && (index == "lf" || index == "none" || index == "")

		out = append(out, listedFile{path: p, toLF: toLF, exec: execs[p]})
	}

	return out, nil
}

func gitOut(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-c", "core.quotepath=off"}, args...)...)
	cmd.Dir = dir

	var stderr bytes.Buffer

	cmd.Stderr = &stderr

	b, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}

	return string(b), nil
}

// skipPath is what never goes to the e2e PC, ignored by git or not.
func skipPath(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		switch {
		case seg == "node_modules", seg == "browser_profiles", seg == ".git":
			return true
		case seg == ".env", strings.HasPrefix(seg, ".env."):
			return true
		}
	}

	return false
}

// manifest is the e2e PC's list of the files san sent there: path -> sha256.
// It is kept in sha256sum's format, "<hash>  <path>", so the PC can check
// its copy with sha256sum -c.
type manifest map[string]string

func parseManifest(text string) manifest {
	m := manifest{}

	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)

	for sc.Scan() {
		line := sc.Text()
		if len(line) < 67 || line[64:66] != "  " {
			continue
		}

		m[line[66:]] = line[:64]
	}

	return m
}

// sumLines is files in sha256sum's format.
func sumLines(files []sentFile) []byte {
	var b bytes.Buffer
	for _, f := range files {
		fmt.Fprintf(&b, "%s  %s\n", f.Hash, f.Path)
	}

	return b.Bytes()
}

// plan is what one run sends: the files that are new or changed since the PC
// last got them, and the ones it has that are gone here, both only inside
// the run's roots.
type plan struct {
	Send    []sentFile
	Delete  []string
	Files   []sentFile
	Unsent  int
	SendLen int64
}

func planSend(files []sentFile, there manifest, roots []string) plan {
	p := plan{Files: files}
	here := map[string]bool{}

	for _, f := range files {
		here[f.Path] = true

		if there[f.Path] == f.Hash {
			p.Unsent++

			continue
		}

		p.Send = append(p.Send, f)
		p.SendLen += int64(len(f.Data))
	}

	for path := range there {
		if !here[path] && underRoots(path, roots) {
			p.Delete = append(p.Delete, path)
		}
	}

	sort.Strings(p.Delete)

	return p
}

func underRoots(p string, roots []string) bool {
	for _, r := range roots {
		if strings.HasPrefix(p, r+"/") {
			return true
		}
	}

	return false
}

// tarEntry is one file of a gzipped tar san builds.
type tarEntry struct {
	Name string
	Data []byte
	Mode int64
	Time time.Time
}

// writeTarGz writes the entries as a gzipped tar.
func writeTarGz(w io.Writer, entries []tarEntry) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)

	for _, e := range entries {
		if e.Time.IsZero() {
			e.Time = time.Now()
		}

		err := tw.WriteHeader(&tar.Header{
			Name:     e.Name,
			Mode:     e.Mode,
			Size:     int64(len(e.Data)),
			ModTime:  e.Time,
			Typeflag: tar.TypeReg,
			Format:   tar.FormatPAX,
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

// readTarGz unpacks a gzipped tar into dir. Only plain files and folders are
// taken, and a name that would land outside dir is refused.
func readTarGz(r io.Reader, dir string) ([]string, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, err
	}

	tr := tar.NewReader(gz)

	var names []string

	for {
		h, err := tr.Next()
		if err == io.EOF {
			return names, nil
		}

		if err != nil {
			return names, err
		}

		name := path.Clean(strings.TrimPrefix(h.Name, "./"))
		if name == "." || strings.HasPrefix(name, "../") || name == ".." || path.IsAbs(name) ||
			strings.Contains(name, ":") {
			return names, fmt.Errorf("the report holds a path outside its folder: %q", h.Name)
		}

		dst := filepath.Join(dir, filepath.FromSlash(name))

		switch h.Typeflag {
		case tar.TypeDir:
			err = os.MkdirAll(dst, 0o755)
		case tar.TypeReg:
			err = writeFileFrom(dst, tr)
			names = append(names, name)
		default:
			continue
		}

		if err != nil {
			return names, err
		}
	}
}

func writeFileFrom(dst string, r io.Reader) error {
	err := os.MkdirAll(filepath.Dir(dst), 0o755)
	if err != nil {
		return err
	}

	f, err := os.Create(dst)
	if err != nil {
		return err
	}

	_, err = io.Copy(f, r)
	if err != nil {
		_ = f.Close()

		return err
	}

	return f.Close()
}

// size is a byte count for people.
func size(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}

	return fmt.Sprintf("%d B", n)
}
