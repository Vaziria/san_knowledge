package san_migration

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Value types used by the tests.

// Rec has strings, slices, a pointer and nested structs: the tagged layout.
type Rec struct {
	ID    int64
	Name  string
	Tags  []string
	Inner Inner
	Ptr   *Inner
	Raw   []byte
}

type Inner struct {
	A int32
	B [3]float64
	S string
}

// Point has no strings, pointers or slices: the raw layout (View points
// into the mapping).
type Point struct {
	X, Y int64
	Z    float64
}

func rec(i int) Rec {
	r := Rec{
		ID:    int64(i),
		Name:  fmt.Sprintf("rec-%d-%s", i, strings.Repeat("x", (i*37)%300)),
		Inner: Inner{A: int32(i), B: [3]float64{float64(i), 0.5, -1}, S: fmt.Sprint("in", i)},
	}
	if i%3 != 0 {
		r.Tags = []string{fmt.Sprint("t", i), "b"}
	}
	if i%2 == 0 {
		r.Ptr = &Inner{A: -int32(i), S: "p"}
	}
	if i%4 == 1 {
		r.Raw = []byte{byte(i), 1, 2}
	}
	return r
}

func tempBase(t testing.TB) string { return filepath.Join(t.TempDir(), "st") }

func mustOpen[V any](t testing.TB, base string, cfg StackConfig, opts ...testOpts) *Stack[V] {
	t.Helper()
	var o testOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	s, err := newStack[V](base, cfg, o)
	if err != nil {
		t.Fatalf("NewStack: %v", err)
	}
	return s
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// contents reads every item with At (not the iterators).
func contents[V any](t testing.TB, s *Stack[V]) []V {
	t.Helper()
	out := make([]V, s.Len())
	for i := range out {
		v, err := s.At(i)
		if err != nil {
			t.Fatalf("At(%d): %v", i, err)
		}
		out[i] = v
	}
	return out
}

func equal[V any](a, b []V) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !reflect.DeepEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

// abandon drops a stack like a crash: no sync, no header, just the files
// closed (the OS keeps what was written).
func abandon[V any](s *Stack[V]) {
	s.c.mu.Lock()
	s.c.closed = true
	s.c.mu.Unlock()
	s.c.release()
}

func copyDir(t testing.TB, from, to string) {
	t.Helper()
	must(t, os.MkdirAll(to, 0o755))
	ents, err := os.ReadDir(from)
	must(t, err)
	for _, e := range ents {
		src, err := os.Open(filepath.Join(from, e.Name()))
		must(t, err)
		dst, err := os.Create(filepath.Join(to, e.Name()))
		must(t, err)
		_, err = io.Copy(dst, src)
		src.Close()
		dst.Close()
		must(t, err)
	}
}

// flipByte xors one byte of a file.
func flipByte(t testing.TB, path string, off int64) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	must(t, err)
	defer f.Close()
	b := make([]byte, 1)
	_, err = f.ReadAt(b, off)
	must(t, err)
	b[0] ^= 0x5a
	_, err = f.WriteAt(b, off)
	must(t, err)
}

func fileSize(t testing.TB, path string) int64 {
	t.Helper()
	fi, err := os.Stat(path)
	must(t, err)
	return fi.Size()
}

// slotOf reads item i's slot (offset, length) from a closed stack's files.
func slotOf(t testing.TB, base string, i int) (off uint64, n uint32) {
	t.Helper()
	b, err := os.ReadFile(base + ".stack")
	must(t, err)
	p := slotPos(i)
	return le.Uint64(b[p:]), le.Uint32(b[p+8:])
}

// stepFault fails the n-th file step (1-based) and records every step.
type stepFault struct {
	n     int
	torn  bool
	count int
	steps []string
}

var errInjected = errors.New("injected fault")

func (f *stepFault) hook(op, path string) error {
	f.count++
	f.steps = append(f.steps, op+" "+filepath.Base(path))
	if f.n > 0 && f.count == f.n {
		if f.torn {
			return fmt.Errorf("%w: %w", errInjected, errTorn)
		}
		return errInjected
	}
	if f.n > 0 && f.count > f.n {
		return errInjected // the process is "dead": nothing after the crash step
	}
	return nil
}

func corruptIndex(err error) int {
	var ce *CorruptError
	if errors.As(err, &ce) {
		return ce.Index
	}
	return -1
}
