package san_migration

import (
	"errors"
	"os"
	"testing"
)

func pushed(t *testing.T, base string, n int) {
	t.Helper()
	s := mustOpen[Rec](t, base, StackConfig{})
	for i := range n {
		must(t, s.Push(rec(i)))
	}
	must(t, s.Close())
}

// TestStack_CorruptItem_STACK13: a damaged item is a *CorruptError with
// its index on every read path, never wrong data; the others still read.
func TestStack_CorruptItem_STACK13(t *testing.T) {
	base := tempBase(t)
	pushed(t, base, 20)

	// One data byte of item 7.
	off, n := slotOf(t, base, 7)
	flipByte(t, base+".stack_data", int64(off+uint64(n)/2))
	// Item 3's offset in its slot.
	flipByte(t, base+".stack", int64(slotPos(3)))
	s := mustOpen[Rec](t, base, StackConfig{}) // the top 8 are fine: it opens
	for _, i := range []int{3, 7} {
		_, err := s.At(i)
		if !errors.Is(err, ErrCorrupt) || corruptIndex(err) != i {
			t.Fatalf("At(%d): %v, want a CorruptError for %d", i, err, i)
		}
		if err := s.View(i, func(*Rec) { t.Fatal("View called fn on a damaged item") }); corruptIndex(err) != i {
			t.Fatalf("View(%d): %v", i, err)
		}
	}
	for _, i := range []int{0, 2, 4, 6, 8, 19} {
		v, err := s.At(i)
		if err != nil || !equal([]Rec{v}, []Rec{rec(i)}) {
			t.Fatalf("At(%d) next to damage: %v", i, err)
		}
	}
	// Iterators panic with the CorruptError.
	func() {
		defer func() {
			err, _ := recover().(error)
			if corruptIndex(err) != 3 {
				t.Fatalf("All: recovered %v, want CorruptError 3", err)
			}
		}()
		for range s.All() {
		}
	}()
	// Popping down to the damaged item: it is not popped.
	for s.Len() > 8 {
		_, _, err := s.Pop()
		must(t, err)
	}
	if _, ok, err := s.Pop(); ok || corruptIndex(err) != 7 || s.Len() != 8 {
		t.Fatalf("Pop of item 7: ok %v err %v len %d", ok, err, s.Len())
	}
	if _, ok, err := s.Peek(); ok || corruptIndex(err) != 7 {
		t.Fatalf("Peek of item 7: %v", err)
	}
	must(t, s.Close())

	// A damaged crc in slot 5: item 5 fails, and item 6 too (its crc
	// chains on slot 5's).
	base = tempBase(t) + "b"
	pushed(t, base, 20)
	flipByte(t, base+".stack", int64(slotPos(5)+13))
	s = mustOpen[Rec](t, base, StackConfig{})
	for _, i := range []int{5, 6} {
		if _, err := s.At(i); corruptIndex(err) != i {
			t.Fatalf("crc damage: At(%d): %v", i, err)
		}
	}
	if _, err := s.At(7); err != nil {
		t.Fatalf("At(7): %v", err)
	}
	must(t, s.Close())

	// Damage in the top 8 items: NewStack refuses with the index.
	for _, i := range []int{19, 14, 12} {
		base := tempBase(t)
		pushed(t, base, 20)
		off, _ := slotOf(t, base, i)
		flipByte(t, base+".stack_data", int64(off+1))
		_, err := NewStack[Rec](base, StackConfig{})
		if !errors.Is(err, ErrCorrupt) || corruptIndex(err) != i {
			t.Fatalf("damaged item %d: NewStack: %v", i, err)
		}
	}
	// A data file from another stack: refused, not read.
	a, b := tempBase(t), tempBase(t)+"other"
	pushed(t, a, 3)
	pushed(t, b, 3)
	must(t, os.Rename(b+".stack_data", a+".stack_data"))
	if _, err := NewStack[Rec](a, StackConfig{}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("swapped data file: %v", err)
	}
}

// TestStack_CorruptHeader_STACK14: the header has two copies; one damaged
// copy is survived (the older damaged: nothing lost; the newer, as a torn
// header write leaves it: the commit before). Both damaged, a bad data
// header, a missing or cut data file: ErrCorrupt.
func TestStack_CorruptHeader_STACK14(t *testing.T) {
	base := tempBase(t)
	pushed(t, base, 10) // seq 1 (create) + 10 pushes = 11: the newest copy is B
	s := mustOpen[Rec](t, base, StackConfig{})
	seq := s.c.hdr.seq
	must(t, s.Close())
	newer, older := headerOff(seq), headerOff(seq-1)
	stack := base + ".stack"
	raw, err := os.ReadFile(stack)
	must(t, err)
	if string(raw[newer:newer+4]) != "SMSK" || le.Uint16(raw[newer+4:]) != formatVer {
		t.Fatal("no magic and format version in the header")
	}

	flipByte(t, stack, older+40)
	s = mustOpen[Rec](t, base, StackConfig{})
	if s.Len() != 10 {
		t.Fatalf("older copy damaged: len %d, want 10", s.Len())
	}
	must(t, s.Close())
	flipByte(t, stack, older+40) // repaired

	// The newer copy torn (half of it zero, as a torn write leaves it).
	f, err := os.OpenFile(stack, os.O_RDWR, 0)
	must(t, err)
	f.WriteAt(make([]byte, 64), newer+64)
	f.Close()
	s = mustOpen[Rec](t, base, StackConfig{})
	if s.Len() != 9 {
		t.Fatalf("newer copy torn: len %d, want 9 (the commit before)", s.Len())
	}
	must(t, s.Push(rec(9))) // writes the damaged copy again
	must(t, s.Close())
	s = mustOpen[Rec](t, base, StackConfig{})
	if s.Len() != 10 {
		t.Fatal("not repaired by the next commit")
	}
	must(t, s.Close())

	// Both copies damaged.
	flipByte(t, stack, 10)
	flipByte(t, stack, headerSize+10)
	if _, err := NewStack[Rec](base, StackConfig{}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("both copies damaged: %v", err)
	}
	// Data header damaged; data file missing; data file cut short.
	for name, damage := range map[string]func(b string){
		"data header":     func(b string) { flipByte(t, b+".stack_data", 2) },
		"missing data":    func(b string) { must(t, os.Remove(b+".stack_data")) },
		"cut data":        func(b string) { must(t, os.Truncate(b+".stack_data", dataStart+8)) },
		"cut stack":       func(b string) { must(t, os.Truncate(b+".stack", slotsStart+16)) },
		"lost stack file": func(b string) { must(t, os.Remove(b+".stack")) },
	} {
		b := tempBase(t)
		pushed(t, b, 10)
		damage(b)
		if _, err := NewStack[Rec](b, StackConfig{}); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// A crash while the files were created (the stack file still all zero,
	// the data file only its header): the next open creates the stack.
	b2 := tempBase(t)
	pushed(t, b2, 0)
	must(t, os.WriteFile(b2+".stack", make([]byte, initialSize), 0o644))
	s = mustOpen[Rec](t, b2, StackConfig{})
	must(t, s.Push(rec(1)))
	if s.Len() != 1 {
		t.Fatal("not created again")
	}
	must(t, s.Close())
}
