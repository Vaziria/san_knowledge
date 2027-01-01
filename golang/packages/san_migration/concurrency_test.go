package san_migration

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// cval is a value that checks itself: it knows its index and its text is
// made from its index and generation.
type cval struct {
	I, Gen int64
	S      string
	L      []int32
}

func mkCval(i, gen int) cval {
	return cval{I: int64(i), Gen: int64(gen), S: fmt.Sprintf("%d/%d/%s", i, gen, strings.Repeat("c", (i+gen)%200)), L: []int32{int32(i), int32(gen)}}
}

func (v cval) check(i int) error {
	if want := mkCval(int(v.I), int(v.Gen)); v.I != int64(i) || v.S != want.S || len(v.L) != 2 || v.L[0] != int32(i) || v.L[1] != int32(v.Gen) {
		return fmt.Errorf("index %d holds %d/%d %q", i, v.I, v.Gen, v.S)
	}
	return nil
}

// TestStack_Concurrency_STACK16: one writer (pushes, pops, batches that
// pop below the top and push again, compactions, file growth) and readers
// (At, View, Peek, Len, All, Reverse) at the same time; run with -race.
// Every value a reader gets is whole and at its index.
func TestStack_Concurrency_STACK16(t *testing.T) {
	for _, mode := range []SyncMode{SyncFast, SyncDurable} {
		t.Run(mode.String(), func(t *testing.T) {
			s := mustOpen[cval](t, tempBase(t), StackConfig{Sync: mode}, testOpts{start: 4096})
			defer s.Close()
			ops := 3000
			if mode == SyncDurable {
				ops = 600
			}
			var stop atomic.Bool
			var reads atomic.Int64
			errc := make(chan error, 16)
			fail := func(err error) {
				select {
				case errc <- err:
				default:
				}
				stop.Store(true)
			}
			var wg sync.WaitGroup
			for r := range 6 {
				wg.Go(func() {
					rng := rand.New(rand.NewPCG(uint64(r), 1))
					for !stop.Load() {
						n := s.Len()
						switch r % 3 {
						case 0:
							if n == 0 {
								continue
							}
							i := rng.IntN(n)
							v, err := s.At(i)
							if errors.Is(err, ErrOutOfRange) {
								continue
							}
							if err != nil {
								fail(err)
								return
							}
							if err := v.check(i); err != nil {
								fail(err)
								return
							}
							err = s.View(i, func(v *cval) {
								if err := v.check(i); err != nil {
									fail(err)
								}
							})
							if err != nil && !errors.Is(err, ErrOutOfRange) {
								fail(err)
								return
							}
							if v, ok, err := s.Peek(); err != nil || (ok && v.I < 0) {
								fail(fmt.Errorf("peek: %v", err))
								return
							}
						case 1:
							last := -1
							for i, v := range s.All() {
								if i != last+1 {
									fail(fmt.Errorf("All skipped from %d to %d", last, i))
									return
								}
								if err := v.check(i); err != nil {
									fail(err)
									return
								}
								last = i
							}
						case 2:
							prev := -1
							for i, v := range s.Reverse() {
								if prev >= 0 && i >= prev {
									fail(fmt.Errorf("Reverse went from %d to %d", prev, i))
									return
								}
								if err := v.check(i); err != nil {
									fail(err)
									return
								}
								prev = i
							}
						}
						reads.Add(1)
					}
				})
			}
			rng := rand.New(rand.NewPCG(99, 2))
			model := 0
			for gen := 0; gen < ops && !stop.Load(); gen++ {
				switch k := rng.IntN(20); {
				case k < 10:
					must(t, s.Push(mkCval(model, gen)))
					model++
				case k < 14:
					if _, ok, err := s.Pop(); err != nil || ok != (model > 0) {
						t.Fatalf("pop: %v", err)
					}
					model = max(0, model-1)
				case k < 19:
					pops, pushes := rng.IntN(6), rng.IntN(30)
					must(t, s.Batch(func(b *StackBatch[cval]) error {
						for range pops {
							b.Pop()
						}
						for range pushes {
							b.Push(mkCval(b.Len(), gen))
						}
						return nil
					}))
					model = max(0, model-pops) + pushes
				default:
					must(t, s.Compact())
				}
				if s.Len() != model {
					t.Fatalf("len %d, model %d", s.Len(), model)
				}
			}
			stop.Store(true)
			wg.Wait()
			close(errc)
			for err := range errc {
				t.Fatal(err)
			}
			for i, v := range s.All() {
				if err := v.check(i); err != nil {
					t.Fatal(err)
				}
			}
			t.Logf("%s: %d writes, %d read rounds, %d items at the end", mode, ops, reads.Load(), s.Len())
		})
	}
}

// TestStack_Million_STACK18 pushes 1e6 small items in batches, reads them
// back at random and in order, reopens, pops and compacts. Memory stays
// low: the items live in the mapped files (about 24 MB).
func TestStack_Million_STACK18(t *testing.T) {
	const n = 1_000_000
	base := tempBase(t)
	s := mustOpen[int64](t, base, StackConfig{})
	for i := 0; i < n; i += 100_000 {
		must(t, s.Batch(func(b *StackBatch[int64]) error {
			for j := i; j < i+100_000; j++ {
				b.Push(int64(j) * 3)
			}
			return nil
		}))
	}
	if s.Len() != n {
		t.Fatalf("len %d", s.Len())
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for range 10_000 {
		i := rng.IntN(n)
		if v, err := s.At(i); err != nil || v != int64(i)*3 {
			t.Fatalf("At(%d) = %d, %v", i, v, err)
		}
	}
	must(t, s.Close())
	s = mustOpen[int64](t, base, StackConfig{})
	defer s.Close()
	count, sum := 0, int64(0)
	for i, v := range s.All() {
		if v != int64(i)*3 {
			t.Fatalf("All: %d at %d", v, i)
		}
		count++
		sum += v
	}
	if count != n || sum != 3*int64(n)*(n-1)/2 {
		t.Fatalf("All: %d items, sum %d", count, sum)
	}
	before := fileSize(t, base+".stack")
	must(t, s.Batch(func(b *StackBatch[int64]) error {
		for i := n - 1; i >= n/2; i-- {
			if v, ok, err := b.Pop(); !ok || err != nil || v != int64(i)*3 {
				return fmt.Errorf("pop %d: %d %v", i, v, err)
			}
		}
		return nil
	}))
	must(t, s.Compact())
	if after := fileSize(t, base+".stack"); after > before/2+4096 {
		t.Fatalf("stack file %d -> %d after popping half", before, after)
	}
	if v, ok, _ := s.Peek(); !ok || v != int64(n/2-1)*3 || s.Len() != n/2 {
		t.Fatalf("top %d len %d", v, s.Len())
	}
}
