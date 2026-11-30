package san_telemetry

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Defaults for the file threshold and how many files are kept.
const (
	DefaultMaxFileSize = 50 << 20 // 50 MiB
	DefaultMaxFiles    = 20
)

// RotatingWriter writes trace lines into files in one folder, named
// <prefix>-20261128-210000-123.json by the time each file was started.
//
// A write that would take the current file past the size threshold starts a
// new file first, so a single Write is never split across files: give it whole
// lines. A new file is also started by every new RotatingWriter (each program
// run), and only when the first line is written, so a run that records nothing
// leaves no empty file. When a file starts, the oldest files beyond maxFiles
// are deleted.
type RotatingWriter struct {
	dir      string
	prefix   string
	maxSize  int64
	maxFiles int
	pattern  *regexp.Regexp

	mu     sync.Mutex
	f      *os.File
	name   string
	size   int64
	last   time.Time
	closed bool
}

// NewRotatingWriter returns a writer into dir (default "traces"), whose files
// start with prefix (default "traces"). maxFileSize is the size threshold in
// bytes (0 = DefaultMaxFileSize, negative = no threshold) and maxFiles how many
// files to keep (0 = DefaultMaxFiles, negative = keep all). dir is created if
// it does not exist.
//
// Give each program its own dir or prefix: a writer deletes old files that
// match its prefix, whoever wrote them.
func NewRotatingWriter(dir, prefix string, maxFileSize int64, maxFiles int) (*RotatingWriter, error) {
	if dir == "" {
		dir = "traces"
	}
	if prefix == "" {
		prefix = "traces"
	}
	if strings.ContainsAny(prefix, `/\`) || prefix == "." || prefix == ".." {
		return nil, fmt.Errorf("san_telemetry: prefix %q must be a file name, not a path", prefix)
	}
	if maxFileSize == 0 {
		maxFileSize = DefaultMaxFileSize
	}
	if maxFiles == 0 {
		maxFiles = DefaultMaxFiles
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &RotatingWriter{
		dir:      dir,
		prefix:   prefix,
		maxSize:  maxFileSize,
		maxFiles: maxFiles,
		pattern:  regexp.MustCompile(`^` + regexp.QuoteMeta(prefix) + `-\d{8}-\d{6}-\d{3}\.json$`),
	}, nil
}

// Write writes p to the current file, starting a new one first if p would take
// it past the threshold. A p larger than the threshold gets a file of its own.
func (w *RotatingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, os.ErrClosed
	}
	if w.f != nil && w.maxSize > 0 && w.size > 0 && w.size+int64(len(p)) > w.maxSize {
		err := w.f.Close()
		w.f = nil
		if err != nil {
			return 0, err
		}
	}
	if w.f == nil {
		if err := w.open(); err != nil {
			return 0, err
		}
	}
	n, err := w.f.Write(p)
	w.size += int64(n)
	return n, err
}

// open starts a new file. Its time is always after the previous file's, so
// file names sort in the order the files were written.
func (w *RotatingWriter) open() error {
	t := time.Now().Truncate(time.Millisecond)
	if !t.After(w.last) {
		t = w.last.Add(time.Millisecond)
	}
	for {
		name := filepath.Join(w.dir, fmt.Sprintf("%s-%s-%03d.json",
			w.prefix, t.Format("20060102-150405"), t.Nanosecond()/int(time.Millisecond)))
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, fs.ErrExist) {
			t = t.Add(time.Millisecond) // another writer took this name
			continue
		}
		if err != nil {
			return err
		}
		w.f, w.name, w.size, w.last = f, name, 0, t
		w.prune()
		return nil
	}
}

// prune deletes the oldest files beyond maxFiles, never the current one.
// A file that cannot be deleted (on Windows, one still open elsewhere) is left.
func (w *RotatingWriter) prune() {
	if w.maxFiles < 0 {
		return
	}
	files, err := w.Files()
	if err != nil {
		return
	}
	for len(files) > w.maxFiles {
		if files[0] != w.name {
			_ = os.Remove(files[0])
		}
		files = files[1:]
	}
}

// Files lists the trace files in the writer's folder that match its prefix,
// oldest first. Other files in the folder are left out.
func (w *RotatingWriter) Files() ([]string, error) {
	entries, err := os.ReadDir(w.dir)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, e := range entries {
		if e.Type().IsRegular() && w.pattern.MatchString(e.Name()) {
			files = append(files, filepath.Join(w.dir, e.Name()))
		}
	}
	sort.Strings(files)
	return files, nil
}

// Close closes the current file. Writes after Close fail with os.ErrClosed.
func (w *RotatingWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	if w.f == nil {
		return nil
	}
	err := w.f.Close()
	w.f = nil
	return err
}
