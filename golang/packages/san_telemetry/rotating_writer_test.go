package san_telemetry

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func line(c byte, n int) []byte {
	return []byte(strings.Repeat(string(c), n-1) + "\n")
}

func readFiles(t *testing.T, files []string) []string {
	t.Helper()
	var out []string
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(b))
	}
	return out
}

func TestRotatingWriterSplitsAtThreshold(t *testing.T) {
	w, err := NewRotatingWriter(t.TempDir(), "t", 100, -1)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []byte("abcde") {
		if _, err := w.Write(line(c, 40)); err != nil {
			t.Fatal(err)
		}
	}
	w.Close()

	files, _ := w.Files()
	got := readFiles(t, files)
	want := []string{
		string(line('a', 40)) + string(line('b', 40)),
		string(line('c', 40)) + string(line('d', 40)),
		string(line('e', 40)),
	}
	if len(got) != len(want) {
		t.Fatalf("got %d files, want %d: %q", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("file %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestRotatingWriterLineOverThreshold(t *testing.T) {
	w, _ := NewRotatingWriter(t.TempDir(), "t", 10, -1)
	w.Write(line('a', 5))
	w.Write(line('b', 30)) // bigger than the threshold: a file of its own, not split
	w.Write(line('c', 5))
	w.Close()

	files, _ := w.Files()
	got := readFiles(t, files)
	want := []string{string(line('a', 5)), string(line('b', 30)), string(line('c', 5))}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("files = %q, want %q", got, want)
	}
}

func TestRotatingWriterKeepsMaxFiles(t *testing.T) {
	w, _ := NewRotatingWriter(t.TempDir(), "t", 10, 2)
	for _, c := range []byte("abcde") {
		w.Write(line(c, 20)) // one file each
	}
	w.Close()

	files, _ := w.Files()
	got := readFiles(t, files)
	want := []string{string(line('d', 20)), string(line('e', 20))}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("kept %q, want the newest two %q", got, want)
	}
}

func TestRotatingWriterNewFilePerRun(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []byte("ab") {
		w, _ := NewRotatingWriter(dir, "t", 0, 0)
		w.Write(line(c, 10))
		w.Close()
	}
	w, _ := NewRotatingWriter(dir, "t", 0, 0)
	w.Close() // writes nothing: no empty file

	files, _ := w.Files()
	got := readFiles(t, files)
	want := []string{string(line('a', 10)), string(line('b', 10))}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("files = %q, want one per run, in run order %q", got, want)
	}
}

func TestRotatingWriterLeavesOtherFiles(t *testing.T) {
	dir := t.TempDir()
	others := []string{"notes.json", "t-old.json", "other-20260101-000000-000.json"}
	for _, name := range others {
		os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644)
	}
	w, _ := NewRotatingWriter(dir, "t", 10, 1)
	for _, c := range []byte("abc") {
		w.Write(line(c, 20))
	}
	w.Close()

	files, _ := w.Files()
	if len(files) != 1 {
		t.Fatalf("files = %q, want only the newest", files)
	}
	for _, name := range others {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s was touched: %v", name, err)
		}
	}
}

func TestRotatingWriterClosed(t *testing.T) {
	w, _ := NewRotatingWriter(t.TempDir(), "t", 0, 0)
	w.Close()
	if _, err := w.Write(line('a', 5)); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("write after Close: %v, want os.ErrClosed", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestRotatingWriterBadPrefix(t *testing.T) {
	if _, err := NewRotatingWriter(t.TempDir(), "a/b", 0, 0); err == nil {
		t.Fatal("prefix with a path separator was accepted")
	}
}
