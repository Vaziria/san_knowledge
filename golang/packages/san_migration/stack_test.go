package san_migration

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"unsafe"
)

func TestStack_PushPopPeekLen_STACK1(t *testing.T) {
	s := mustOpen[Rec](t, tempBase(t), StackConfig{})
	defer s.Close()
	for i := range 50 {
		must(t, s.Push(rec(i)))
		if s.Len() != i+1 {
			t.Fatalf("Len %d after %d pushes", s.Len(), i+1)
		}
		v, ok, err := s.Peek()
		if err != nil || !ok || v.ID != int64(i) {
			t.Fatalf("Peek after push %d: %v %v %v", i, v.ID, ok, err)
		}
	}
	for i := 49; i >= 20; i-- {
		v, ok, err := s.Pop()
		must(t, err)
		if !ok || !equal([]Rec{v}, []Rec{rec(i)}) {
			t.Fatalf("Pop: got %+v, want rec(%d)", v, i)
		}
		if s.Len() != i {
			t.Fatalf("Len %d after pop, want %d", s.Len(), i)
		}
	}
	// Push over popped slots: the new items, not the old ones.
	for i := 100; i < 110; i++ {
		must(t, s.Push(rec(i)))
	}
	want := []Rec{}
	for i := range 20 {
		want = append(want, rec(i))
	}
	for i := 100; i < 110; i++ {
		want = append(want, rec(i))
	}
	if got := contents(t, s); !equal(got, want) {
		t.Fatal("contents after pop and push again differ")
	}
	// Peek does not take the item off.
	v1, _, _ := s.Peek()
	v2, _, _ := s.Peek()
	if v1.ID != 109 || v2.ID != 109 || s.Len() != 30 {
		t.Fatal("Peek changed the stack")
	}
}

func TestStack_Empty_STACK2(t *testing.T) {
	base := tempBase(t)
	s := mustOpen[Rec](t, base, StackConfig{})
	check := func(when string) {
		if s.Len() != 0 {
			t.Fatalf("%s: Len %d", when, s.Len())
		}
		if v, ok, err := s.Pop(); ok || err != nil || v.ID != 0 || v.Name != "" {
			t.Fatalf("%s: Pop on empty: %v %v %v", when, v, ok, err)
		}
		if _, ok, err := s.Peek(); ok || err != nil {
			t.Fatalf("%s: Peek on empty: %v %v", when, ok, err)
		}
		if _, err := s.At(0); !errors.Is(err, ErrOutOfRange) {
			t.Fatalf("%s: At(0) on empty: %v", when, err)
		}
		if err := s.View(0, func(*Rec) { t.Fatal("View called fn") }); !errors.Is(err, ErrOutOfRange) {
			t.Fatalf("%s: View(0) on empty: %v", when, err)
		}
		for range s.All() {
			t.Fatalf("%s: All yielded", when)
		}
		for range s.Reverse() {
			t.Fatalf("%s: Reverse yielded", when)
		}
	}
	check("new")
	must(t, s.Push(rec(1)))
	must(t, s.Push(rec(2)))
	s.Pop()
	s.Pop()
	check("pushed and popped")
	must(t, s.Compact())
	check("compacted")
	must(t, s.Close())
	s = mustOpen[Rec](t, base, StackConfig{})
	defer s.Close()
	check("reopened")
	if fileSize(t, base+".stack") != initialSize || fileSize(t, base+".stack_data") != initialSize {
		t.Fatal("files are not at their 64 KB start size")
	}
}

func TestStack_At_STACK3(t *testing.T) {
	s := mustOpen[Rec](t, tempBase(t), StackConfig{Sync: SyncFast})
	defer s.Close()
	for i := range 200 {
		must(t, s.Push(rec(i)))
	}
	for _, i := range []int{0, 1, 99, 150, 199} {
		v, err := s.At(i)
		must(t, err)
		if !equal([]Rec{v}, []Rec{rec(i)}) {
			t.Fatalf("At(%d) = %+v", i, v)
		}
	}
	// A copy: changing it changes nothing stored.
	v, _ := s.At(5)
	v.Tags[0] = "changed"
	v.Ptr = nil
	if w, _ := s.At(5); w.Tags[0] != "t5" {
		t.Fatal("At returned shared memory")
	}
	for _, i := range []int{-1, 200, 1 << 40} {
		_, err := s.At(i)
		if !errors.Is(err, ErrOutOfRange) {
			t.Fatalf("At(%d): %v, want ErrOutOfRange", i, err)
		}
	}
	s.Pop()
	if _, err := s.At(199); !errors.Is(err, ErrOutOfRange) {
		t.Fatalf("At(top) after Pop: %v", err)
	}
}

func TestStack_View_STACK4(t *testing.T) {
	base := tempBase(t)
	ps := mustOpen[Point](t, base+"p", StackConfig{})
	defer ps.Close()
	for i := range 10 {
		must(t, ps.Push(Point{X: int64(i), Y: int64(i * i), Z: 0.5}))
	}
	m := ps.c.df.m
	lo, hi := uintptr(unsafe.Pointer(&m[0])), uintptr(unsafe.Pointer(&m[len(m)-1]))
	must(t, ps.View(7, func(p *Point) {
		if p.X != 7 || p.Y != 49 {
			t.Fatalf("View(7) = %+v", *p)
		}
		if a := uintptr(unsafe.Pointer(p)); a < lo || a > hi {
			t.Fatal("raw View is not a pointer into the mapping")
		}
	}))
	rs := mustOpen[Rec](t, base+"r", StackConfig{})
	defer rs.Close()
	for i := range 10 {
		must(t, rs.Push(rec(i)))
	}
	m = rs.c.df.m
	lo, hi = uintptr(unsafe.Pointer(&m[0])), uintptr(unsafe.Pointer(&m[len(m)-1]))
	must(t, rs.View(4, func(r *Rec) {
		if !equal([]Rec{*r}, []Rec{rec(4)}) {
			t.Fatalf("View(4) = %+v", *r)
		}
		if a := uintptr(unsafe.Pointer(unsafe.StringData(r.Name))); a < lo || a > hi {
			t.Fatal("tagged View: the string is not in the mapping")
		}
	}))
	if err := rs.View(10, func(*Rec) {}); !errors.Is(err, ErrOutOfRange) {
		t.Fatalf("View(10): %v", err)
	}
}

func TestStack_AllReverse_STACK5(t *testing.T) {
	s := mustOpen[Rec](t, tempBase(t), StackConfig{Sync: SyncFast})
	defer s.Close()
	for i := range 30 {
		must(t, s.Push(rec(i)))
	}
	var idx []int
	for i, v := range s.All() {
		if v.ID != int64(i) {
			t.Fatalf("All: index %d has rec %d", i, v.ID)
		}
		idx = append(idx, i)
	}
	if len(idx) != 30 || !slices.IsSorted(idx) {
		t.Fatalf("All yielded %v", idx)
	}
	idx = idx[:0]
	for i, v := range s.Reverse() {
		if v.ID != int64(i) {
			t.Fatalf("Reverse: index %d has rec %d", i, v.ID)
		}
		idx = append(idx, i)
	}
	if len(idx) != 30 || idx[0] != 29 || idx[29] != 0 {
		t.Fatalf("Reverse yielded %v", idx)
	}
	// break stops.
	n := 0
	for range s.All() {
		if n++; n == 3 {
			break
		}
	}
	// Writes inside the loop: All covers the items there at the start,
	// stops at the new top after pops; a push is not yielded.
	n = 0
	for i := range s.All() {
		if i == 10 {
			for range 15 {
				s.Pop()
			}
			must(t, s.Push(rec(1000)))
		}
		n++
	}
	if s.Len() != 16 || n != 16 {
		t.Fatalf("All with pops inside: %d steps, len %d; want 16 and 16", n, s.Len())
	}
	// Reverse with pops inside goes on from the new top.
	var got []int
	for i := range s.Reverse() {
		got = append(got, i)
		if i == 15 {
			s.Pop()
			s.Pop()
			s.Pop() // len 13: next is 12
		}
	}
	if len(got) != 14 || got[0] != 15 || got[1] != 12 || got[13] != 0 {
		t.Fatalf("Reverse with pops inside: %v", got)
	}
}

func TestStack_Batch_STACK6(t *testing.T) {
	base := tempBase(t)
	s := mustOpen[Rec](t, base, StackConfig{})
	for i := range 10 {
		must(t, s.Push(rec(i)))
	}
	before := contents(t, s)
	// An error: nothing applied.
	boom := errors.New("boom")
	err := s.Batch(func(b *StackBatch[Rec]) error {
		b.Pop()
		b.Pop()
		for i := range 5 {
			b.Push(rec(500 + i))
		}
		return boom
	})
	if !errors.Is(err, boom) || !equal(contents(t, s), before) {
		t.Fatalf("batch with error changed the stack: %v", err)
	}
	// A panic: nothing applied, the stack still works.
	func() {
		defer func() { recover() }()
		s.Batch(func(b *StackBatch[Rec]) error {
			b.Push(rec(77))
			panic("in batch")
		})
	}()
	if !equal(contents(t, s), before) {
		t.Fatal("batch that panicked changed the stack")
	}
	// Pops below the committed top, then pushes (the redo path), with
	// Peek/Len/Pop seeing the batch.
	err = s.Batch(func(b *StackBatch[Rec]) error {
		for i := 9; i >= 6; i-- {
			v, ok, err := b.Pop()
			if err != nil || !ok || v.ID != int64(i) {
				return fmt.Errorf("batch pop: %v %v %v", v.ID, ok, err)
			}
		}
		for i := range 3 {
			must(t, b.Push(rec(200+i)))
		}
		if v, ok, _ := b.Pop(); !ok || v.ID != 202 {
			return fmt.Errorf("batch pop of its own push: %d", v.ID)
		}
		if v, ok, _ := b.Peek(); !ok || v.ID != 201 || b.Len() != 8 {
			return fmt.Errorf("batch peek %d len %d", v.ID, b.Len())
		}
		if s.Len() != 10 {
			return fmt.Errorf("the stack saw the batch before it committed")
		}
		return nil
	})
	must(t, err)
	want := append(append([]Rec{}, before[:6]...), rec(200), rec(201))
	if got := contents(t, s); !equal(got, want) {
		t.Fatalf("after batch: %d items", len(got))
	}
	if s.c.hdr.redoCount != 0 {
		t.Fatal("redo left in the header")
	}
	// Push only, pop only, and a batch that changes nothing.
	must(t, s.Batch(func(b *StackBatch[Rec]) error {
		for i := range 100 {
			b.Push(rec(300 + i))
		}
		return nil
	}))
	must(t, s.Batch(func(b *StackBatch[Rec]) error {
		for range 50 {
			b.Pop()
		}
		return nil
	}))
	must(t, s.Batch(func(b *StackBatch[Rec]) error { return nil }))
	for i := range 50 {
		want = append(want, rec(300+i))
	}
	if got := contents(t, s); !equal(got, want) {
		t.Fatal("after push and pop batches")
	}
	// Popping everything and more.
	var kept *StackBatch[Rec]
	must(t, s.Batch(func(b *StackBatch[Rec]) error {
		kept = b
		for b.Len() > 0 {
			b.Pop()
		}
		if _, ok, err := b.Pop(); ok || err != nil {
			return errors.New("pop on an empty batch")
		}
		b.Push(rec(1))
		return nil
	}))
	if err := kept.Push(rec(2)); !errors.Is(err, ErrClosed) {
		t.Fatalf("Push on a finished batch: %v", err)
	}
	must(t, s.Close())
	s = mustOpen[Rec](t, base, StackConfig{})
	defer s.Close()
	if got := contents(t, s); !equal(got, []Rec{rec(1)}) {
		t.Fatalf("reopened after batches: %d items", len(got))
	}
}

func TestStack_Reopen_STACK7(t *testing.T) {
	base := tempBase(t)
	s := mustOpen[Rec](t, base, StackConfig{}) // zero config = SyncDurable
	if s.c.mode != SyncDurable {
		t.Fatal("zero config is not SyncDurable")
	}
	var want []Rec
	for i := range 300 {
		must(t, s.Push(rec(i)))
		want = append(want, rec(i))
	}
	for range 40 {
		s.Pop()
	}
	want = want[:260]
	// Durable: abandoned without Close, every returned write is there.
	abandon(s)
	s = mustOpen[Rec](t, base, StackConfig{})
	if got := contents(t, s); !equal(got, want) {
		t.Fatalf("reopen: %d items, want %d", len(got), len(want))
	}
	must(t, s.Push(rec(999)))
	want = append(want, rec(999))
	must(t, s.Close())
	s = mustOpen[Rec](t, base, StackConfig{Sync: SyncFast}) // the mode is not in the files
	defer s.Close()
	if got := contents(t, s); !equal(got, want) {
		t.Fatal("reopen after Close")
	}
}

func TestStack_SyncFast_STACK8(t *testing.T) {
	base := tempBase(t)
	f := &stepFault{}
	s := mustOpen[Point](t, base, StackConfig{Sync: SyncFast}, testOpts{fault: f.hook})
	f.steps, f.count = nil, 0
	for i := range 100 {
		must(t, s.Push(Point{X: int64(i)}))
	}
	s.Pop()
	for _, st := range f.steps {
		if strings.HasPrefix(st, "sync") {
			t.Fatalf("SyncFast synced on a push: %v", f.steps)
		}
	}
	if s.c.hdr.durable != 0 || !s.c.dirty {
		t.Fatalf("durable %d dirty %v before Sync", s.c.hdr.durable, s.c.dirty)
	}
	f.steps = nil
	must(t, s.Sync())
	if got := strings.Join(f.steps, ","); got != "sync st.stack_data,sync st.stack,write st.stack,sync st.stack" {
		t.Fatalf("Sync steps: %s", got)
	}
	if s.c.hdr.durable != 99 || s.c.dirty {
		t.Fatal("Sync did not mark the items durable")
	}
	f.steps = nil
	must(t, s.Sync()) // nothing new: no steps
	if len(f.steps) != 0 {
		t.Fatalf("second Sync wrote: %v", f.steps)
	}
	// A crash right after Sync keeps everything; Close syncs too.
	abandon(s)
	s = mustOpen[Point](t, base, StackConfig{Sync: SyncFast})
	if s.Len() != 99 {
		t.Fatalf("after Sync and crash: len %d", s.Len())
	}
	must(t, s.Push(Point{X: 1000}))
	must(t, s.Close())
	s = mustOpen[Point](t, base, StackConfig{Sync: SyncFast})
	defer s.Close()
	if v, _, _ := s.Peek(); s.Len() != 100 || v.X != 1000 || s.c.hdr.durable != 100 {
		t.Fatalf("after Close: len %d top %d durable %d", s.Len(), v.X, s.c.hdr.durable)
	}
	// SyncDurable: a push is two flush rounds, a pop one.
	d := &stepFault{}
	ds := mustOpen[Point](t, base+"d", StackConfig{}, testOpts{fault: d.hook})
	defer ds.Close()
	d.steps = nil
	must(t, ds.Push(Point{X: 1}))
	if got := strings.Join(d.steps, ","); got != "write std.stack_data,write std.stack,sync std.stack_data,sync std.stack,write std.stack,sync std.stack" {
		t.Fatalf("durable push steps: %s", got)
	}
	d.steps = nil
	must(t, ds.Batch(func(b *StackBatch[Point]) error {
		for i := range 1000 {
			b.Push(Point{X: int64(i)})
		}
		return nil
	}))
	if got := strings.Join(d.steps, ","); got != "write std.stack_data,write std.stack,sync std.stack_data,sync std.stack,write std.stack,sync std.stack" {
		t.Fatalf("durable batch of 1000: %s", got)
	}
	if err := func() error { _, err := newStack[Point](base+"x", StackConfig{Sync: 7}, testOpts{}); return err }(); !errors.Is(err, ErrBadConfig) {
		t.Fatalf("Sync: 7: %v", err)
	}
}

// TestStack_Lock_STACK9 opens the stack in a child process (and a second
// time in this one) while this one holds it.
func TestStack_Lock_STACK9(t *testing.T) {
	if p := os.Getenv("SAN_MIGRATION_HELPER_OPEN"); p != "" {
		_, err := NewStack[Rec](p, StackConfig{})
		fmt.Printf("helper: %v\n", err)
		os.Exit(0)
	}
	base := tempBase(t)
	s := mustOpen[Rec](t, base, StackConfig{})
	must(t, s.Push(rec(1)))
	cmd := exec.Command(os.Args[0], "-test.run=^TestStack_Lock_STACK9$")
	cmd.Env = append(os.Environ(), "SAN_MIGRATION_HELPER_OPEN="+base)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if !strings.Contains(string(out), "helper: "+ErrLocked.Error()) {
		t.Fatalf("other process got: %s", out)
	}
	if _, err := NewStack[Rec](base, StackConfig{}); !errors.Is(err, ErrLocked) {
		t.Fatalf("second open in this process: %v", err)
	}
	must(t, s.Close())
	// Free again: the child opens it now.
	cmd = exec.Command(os.Args[0], "-test.run=^TestStack_Lock_STACK9$")
	cmd.Env = append(os.Environ(), "SAN_MIGRATION_HELPER_OPEN="+base)
	out, err = cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "helper: <nil>") {
		t.Fatalf("after Close the other process got: %v %s", err, out)
	}
}

func TestStack_Compact_STACK15(t *testing.T) {
	base := tempBase(t)
	s := mustOpen[Rec](t, base, StackConfig{Sync: SyncFast})
	big := strings.Repeat("b", 4000)
	for i := range 3000 {
		r := rec(i)
		r.Name = big
		must(t, s.Push(r))
	}
	ds, ss := fileSize(t, base+".stack_data"), fileSize(t, base+".stack")
	if ds < 3000*4000 {
		t.Fatalf("data file %d bytes for 12 MB of items", ds)
	}
	for range 2900 {
		s.Pop()
	}
	// Pop only moved the top: the files are as big as before.
	if fileSize(t, base+".stack_data") != ds || fileSize(t, base+".stack") != ss {
		t.Fatal("Pop changed the file sizes")
	}
	want := contents(t, s)
	must(t, s.Compact())
	ds2, ss2 := fileSize(t, base+".stack_data"), fileSize(t, base+".stack")
	if ds2 >= ds/10 || ss2 > ss || ds2 < 100*4000 {
		t.Fatalf("Compact: data %d -> %d, stack %d -> %d", ds, ds2, ss, ss2)
	}
	if got := contents(t, s); !equal(got, want) {
		t.Fatal("Compact changed the items")
	}
	// Grows again after compaction, and everything reopens.
	for i := range 500 {
		must(t, s.Push(rec(5000+i)))
	}
	want = contents(t, s)
	must(t, s.Close())
	s = mustOpen[Rec](t, base, StackConfig{})
	defer s.Close()
	if got := contents(t, s); !equal(got, want) {
		t.Fatal("reopen after Compact")
	}
	for range s.Len() {
		s.Pop()
	}
	must(t, s.Compact())
	if fileSize(t, base+".stack_data") != initialSize || fileSize(t, base+".stack") != initialSize {
		t.Fatal("empty stack did not compact to 64 KB")
	}
}

func TestStack_BigValues_STACK17(t *testing.T) {
	base := tempBase(t)
	s := mustOpen[Rec](t, base, StackConfig{}, testOpts{limit: 20 << 20})
	mk := func(i, mb int) Rec {
		r := rec(i)
		r.Raw = make([]byte, mb<<20)
		for j := range r.Raw {
			r.Raw[j] = byte(i + j)
		}
		r.Name = strings.Repeat(string(rune('a'+i)), 1<<20)
		return r
	}
	var want []Rec
	for i, mb := range []int{8, 0, 16, 1, 3} {
		r := mk(i, mb)
		must(t, s.Push(r))
		want = append(want, r)
	}
	if got := contents(t, s); !equal(got, want) {
		t.Fatal("big values differ")
	}
	if err := s.Push(mk(9, 20)); !errors.Is(err, ErrValueTooLarge) {
		t.Fatalf("a value over the limit: %v", err)
	}
	if s.Len() != 5 {
		t.Fatal("the refused value changed the stack")
	}
	s.Pop()
	s.Pop()
	want = want[:3]
	r := mk(7, 12)
	must(t, s.Push(r))
	want = append(want, r)
	must(t, s.Close())
	s = mustOpen[Rec](t, base, StackConfig{})
	defer s.Close()
	if got := contents(t, s); !equal(got, want) {
		t.Fatal("big values after reopen")
	}
}

type withMap struct {
	A int
	M map[string]int
}

type withIface struct{ X any }

type node struct {
	V    int
	Next *node
}

func TestStack_ValueTypes_STACK19(t *testing.T) {
	base := tempBase(t)
	// Strings, slices (nil vs empty), pointers, nested structs and arrays.
	type Deep struct {
		Rows  [][]string
		Items []Inner
		Opt   *Rec
		Fixed [2]Inner
		Empty []int
		Nil   []int
		U8    uint8
		B     bool
	}
	s := mustOpen[Deep](t, base, StackConfig{})
	d := Deep{
		Rows:  [][]string{{"a", "b"}, nil, {}},
		Items: []Inner{{A: 1, S: "one"}, {A: 2, B: [3]float64{1, 2, 3}}},
		Opt:   &Rec{ID: 9, Name: "nested", Tags: []string{}},
		Fixed: [2]Inner{{S: "f0"}, {S: "f1"}},
		Empty: []int{},
		U8:    200,
		B:     true,
	}
	must(t, s.Push(d))
	must(t, s.Push(Deep{}))
	must(t, s.Close())
	s = mustOpen[Deep](t, base, StackConfig{})
	got := contents(t, s)
	if !equal(got, []Deep{d, {}}) {
		t.Fatalf("Deep round trip: %+v", got)
	}
	if got[0].Empty == nil || got[0].Nil != nil || got[0].Rows[1] != nil || got[0].Rows[2] == nil {
		t.Fatal("nil and empty slices not kept apart")
	}
	must(t, s.Close())
	// Pointer V, and plain numbers and strings.
	ps := mustOpen[*Inner](t, base+"ptr", StackConfig{})
	must(t, ps.Push(&Inner{A: 5, S: "x"}))
	must(t, ps.Push(nil))
	if v, _ := ps.At(0); v == nil || v.S != "x" {
		t.Fatal("pointer V")
	}
	if v, _ := ps.At(1); v != nil {
		t.Fatal("nil pointer V")
	}
	ps.Close()
	ss := mustOpen[string](t, base+"str", StackConfig{})
	must(t, ss.Push("halo"))
	must(t, ss.Push(""))
	if got := contents(t, ss); !equal(got, []string{"halo", ""}) {
		t.Fatal("string V")
	}
	ss.Close()
	// Types that cannot be stored.
	for name, open := range map[string]func() error{
		"map":       func() error { _, err := NewStack[withMap](base+"m", StackConfig{}); return err },
		"interface": func() error { _, err := NewStack[withIface](base+"i", StackConfig{}); return err },
		"chan":      func() error { _, err := NewStack[chan int](base+"c", StackConfig{}); return err },
		"self":      func() error { _, err := NewStack[node](base+"n", StackConfig{}); return err },
	} {
		if err := open(); !errors.Is(err, ErrBadValueType) {
			t.Fatalf("%s: %v, want ErrBadValueType", name, err)
		}
	}
	// Other V than the files were made with.
	if _, err := NewStack[Rec](base, StackConfig{}); !errors.Is(err, ErrTypeMismatch) {
		t.Fatalf("other V: %v", err)
	}
	if _, err := NewStack[Point](base+"str", StackConfig{}); !errors.Is(err, ErrTypeMismatch) {
		t.Fatalf("other V (raw): %v", err)
	}
}

func TestStack_PopHeaderOnly_STACK20(t *testing.T) {
	base := tempBase(t)
	f := &stepFault{}
	s := mustOpen[Rec](t, base, StackConfig{}, testOpts{fault: f.hook})
	for i := range 5 {
		must(t, s.Push(rec(i)))
	}
	o3, n3 := s.c.slot(3), s.c.slot(4)
	old3 := append([]byte(nil), o3...)
	old4 := append([]byte(nil), n3...)
	f.steps = nil
	s.Pop()
	s.Pop()
	// Each Pop: one header write, synced. Nothing else.
	if got := strings.Join(f.steps, ","); got != "write st.stack,sync st.stack,write st.stack,sync st.stack" {
		t.Fatalf("pop steps: %s", got)
	}
	if string(s.c.slot(3)) != string(old3) || string(s.c.slot(4)) != string(old4) {
		t.Fatal("Pop touched the slots")
	}
	// The popped item stays in the files until a push writes over it.
	off, n := le.Uint64(old4), le.Uint32(old4[8:])
	bytes4 := append([]byte(nil), s.c.df.m[off:off+uint64(n)]...)
	must(t, s.Push(rec(50)))
	if string(s.c.slot(3)) == string(old3) {
		t.Fatal("Push did not write over the popped slot")
	}
	if string(s.c.slot(4)) != string(old4) || string(s.c.df.m[off:off+uint64(n)]) != string(bytes4) {
		t.Fatal("item 4 changed though only index 3 was pushed")
	}
	must(t, s.Close())
	s = mustOpen[Rec](t, base, StackConfig{})
	defer s.Close()
	if got := contents(t, s); !equal(got, []Rec{rec(0), rec(1), rec(2), rec(50)}) {
		t.Fatal("after reopen")
	}
}

func TestStack_Closed_STACK21(t *testing.T) {
	s := mustOpen[Rec](t, tempBase(t), StackConfig{})
	must(t, s.Push(rec(1)))
	must(t, s.Close())
	must(t, s.Close()) // twice is fine
	if err := s.Push(rec(2)); !errors.Is(err, ErrClosed) {
		t.Fatalf("Push after Close: %v", err)
	}
	if _, _, err := s.Pop(); !errors.Is(err, ErrClosed) {
		t.Fatalf("Pop after Close: %v", err)
	}
	if _, _, err := s.Peek(); !errors.Is(err, ErrClosed) {
		t.Fatalf("Peek after Close: %v", err)
	}
	if _, err := s.At(0); !errors.Is(err, ErrClosed) {
		t.Fatalf("At after Close: %v", err)
	}
	if err := s.View(0, func(*Rec) {}); !errors.Is(err, ErrClosed) {
		t.Fatalf("View after Close: %v", err)
	}
	if err := s.Batch(func(*StackBatch[Rec]) error { return nil }); !errors.Is(err, ErrClosed) {
		t.Fatalf("Batch after Close: %v", err)
	}
	if err := s.Sync(); !errors.Is(err, ErrClosed) {
		t.Fatalf("Sync after Close: %v", err)
	}
	if err := s.Compact(); !errors.Is(err, ErrClosed) {
		t.Fatalf("Compact after Close: %v", err)
	}
	if s.Len() != 0 {
		t.Fatal("Len after Close")
	}
	for range s.All() {
		t.Fatal("All after Close")
	}
}
