package san_migration

import (
	"bufio"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestMain runs the crash helper when a test starts this binary as one.
func TestMain(m *testing.M) {
	if base := os.Getenv("SAN_MIGRATION_HELPER_CRASH"); base != "" {
		crashHelper(base)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// The op list of the kill tests: op j, applied to a model of item ids.
// Mostly pushes, some pops, every 11th a batch that pops below the top
// and pushes again (the redo path).
func crashModel(st []int64, j int) []int64 {
	st = append([]int64(nil), st...)
	switch j % 11 {
	case 5, 8:
		if len(st) > 0 {
			st = st[:len(st)-1]
		}
	case 10:
		st = st[:max(0, len(st)-2)]
		st = append(st, int64(j*10+1), int64(j*10+2), int64(j*10+3))
	default:
		st = append(st, int64(j*10))
	}
	return st
}

func crashVal(id int64) Rec {
	r := Rec{ID: id, Name: strings.Repeat("v", int(id*7%5000)), Inner: Inner{S: strconv.FormatInt(id, 10)}}
	if id%3 == 0 {
		r.Tags = []string{"a", strconv.FormatInt(id, 36)}
	}
	return r
}

func crashOp(s *Stack[Rec], j int) error {
	switch j % 11 {
	case 5, 8:
		_, _, err := s.Pop()
		return err
	case 10:
		return s.Batch(func(b *StackBatch[Rec]) error {
			b.Pop()
			b.Pop()
			for k := 1; k <= 3; k++ {
				if err := b.Push(crashVal(int64(j*10 + k))); err != nil {
					return err
				}
			}
			return nil
		})
	}
	return s.Push(crashVal(int64(j * 10)))
}

// crashHelper runs ops from SAN_MIGRATION_HELPER_FROM on, printing "ok j"
// after each one returns, until it is killed.
func crashHelper(base string) {
	cfg := StackConfig{}
	if os.Getenv("SAN_MIGRATION_HELPER_MODE") == "fast" {
		cfg.Sync = SyncFast
	}
	from, _ := strconv.Atoi(os.Getenv("SAN_MIGRATION_HELPER_FROM"))
	s, err := NewStack[Rec](base, cfg)
	if err != nil {
		fmt.Println("open:", err)
		return
	}
	for j := from; j < from+5000; j++ {
		if err := crashOp(s, j); err != nil {
			fmt.Println("op:", err)
			return
		}
		fmt.Printf("ok %d\n", j)
	}
}

func ids(t testing.TB, s *Stack[Rec]) []int64 {
	t.Helper()
	var out []int64
	for i, v := range s.All() {
		if want := crashVal(v.ID); !equal([]Rec{v}, []Rec{want}) {
			t.Fatalf("item %d (id %d) has wrong contents", i, v.ID)
		}
		out = append(out, v.ID)
	}
	return out
}

// killRounds starts the helper, kills it at a random moment, and checks
// the files: every op it confirmed is there, the one in flight is there
// whole or not at all. Then again from where the files are.
func killRounds(t *testing.T, mode string, rounds int) {
	base := tempBase(t)
	rng := rand.New(rand.NewPCG(uint64(time.Now().UnixNano()), 7))
	var model []int64
	next := 0
	landed, dropped, total := 0, 0, 0
	for r := range rounds {
		cmd := exec.Command(os.Args[0], "-test.run=^$")
		cmd.Env = append(os.Environ(), "SAN_MIGRATION_HELPER_CRASH="+base,
			"SAN_MIGRATION_HELPER_MODE="+mode, "SAN_MIGRATION_HELPER_FROM="+strconv.Itoa(next))
		out, err := cmd.StdoutPipe()
		must(t, err)
		must(t, cmd.Start())
		sc := bufio.NewScanner(out)
		killAt := 1 + rng.IntN(40)
		last, lines := -1, 0
		killed := false
		for sc.Scan() {
			line := sc.Text()
			if !strings.HasPrefix(line, "ok ") {
				t.Fatalf("round %d: helper: %s", r, line)
			}
			last, _ = strconv.Atoi(line[3:])
			if lines++; lines == killAt && !killed {
				time.Sleep(time.Duration(rng.IntN(1500)) * time.Microsecond)
				cmd.Process.Kill()
				killed = true
			}
		}
		cmd.Wait()
		if !killed {
			t.Fatalf("round %d: helper ended by itself", r)
		}
		// Ops next..last were confirmed; last+1 was maybe in flight.
		confirmed := model
		for j := next; j <= last; j++ {
			confirmed = crashModel(confirmed, j)
		}
		inFlight := crashModel(confirmed, last+1)
		s := mustOpen[Rec](t, base, StackConfig{})
		got := ids(t, s)
		must(t, s.Close())
		total += last + 1 - next
		switch {
		case equal(got, confirmed):
			model, next = confirmed, last+1
			dropped++
		case equal(got, inFlight):
			model, next = inFlight, last+2
			landed++
		default:
			t.Fatalf("round %d: %d items after op %d; want %d (confirmed) or %d (op %d too)",
				r, len(got), last, len(confirmed), len(inFlight), last+1)
		}
	}
	t.Logf("%s: %d kills, %d confirmed ops checked, %d items at the end; the op in flight was dropped %d times, landed whole %d times",
		mode, rounds, total, len(model), dropped, landed)
}

// TestStack_CrashKill_STACK10 kills a SyncDurable writer process at many
// points (mid push, mid pop, mid batch).
func TestStack_CrashKill_STACK10(t *testing.T) {
	killRounds(t, "durable", 40)
}

// TestStack_FastCrash_STACK12: SyncFast after a process kill loses
// nothing (the OS has the writes), and items written since the last sync
// that a power loss left torn are dropped when the stack opens: from the
// first bad one up. Damage below the synced count is ErrCorrupt.
func TestStack_FastCrash_STACK12(t *testing.T) {
	killRounds(t, "fast", 30)

	base := tempBase(t)
	s := mustOpen[Rec](t, base, StackConfig{Sync: SyncFast})
	for i := range 20 {
		must(t, s.Push(rec(i)))
	}
	must(t, s.Sync())
	for i := 20; i < 30; i++ {
		must(t, s.Push(rec(i)))
	}
	abandon(s) // the header (count 30, durable 20) is in the file
	// A power loss lost item 25's page: it and the ones above go.
	off, _ := slotOf(t, base, 25)
	flipByte(t, base+".stack_data", int64(off)+3)
	s = mustOpen[Rec](t, base, StackConfig{Sync: SyncFast})
	if s.Len() != 25 || s.c.dropped != 5 {
		t.Fatalf("len %d dropped %d; want 25 and 5", s.Len(), s.c.dropped)
	}
	want := make([]Rec, 25)
	for i := range want {
		want[i] = rec(i)
	}
	if got := contents(t, s); !equal(got, want) {
		t.Fatal("items below the torn one changed")
	}
	must(t, s.Push(rec(99)))
	must(t, s.Close())
	s = mustOpen[Rec](t, base, StackConfig{})
	if s.Len() != 26 || s.c.hdr.durable != 26 {
		t.Fatalf("after the drop and a push: len %d durable %d", s.Len(), s.c.hdr.durable)
	}
	must(t, s.Close())
	// Damage below the synced count is not dropped: ErrCorrupt with the index.
	off, _ = slotOf(t, base, 24)
	flipByte(t, base+".stack_data", int64(off)+1)
	if _, err := NewStack[Rec](base, StackConfig{Sync: SyncFast}); corruptIndex(err) != 24 {
		t.Fatalf("damage at 24 (synced, top 8): %v", err)
	}
}

// crashCase is one operation of the step crash test.
type crashCase struct {
	name string
	mode SyncMode
	op   func(s *Stack[Rec]) error
}

func crashCases() []crashCase {
	pushN := func(n, from int) func(s *Stack[Rec]) error {
		return func(s *Stack[Rec]) error {
			return s.Batch(func(b *StackBatch[Rec]) error {
				for i := range n {
					b.Push(rec(from + i))
				}
				return nil
			})
		}
	}
	popPush := func(pops, pushes int) func(s *Stack[Rec]) error {
		return func(s *Stack[Rec]) error {
			return s.Batch(func(b *StackBatch[Rec]) error {
				for range pops {
					b.Pop()
				}
				for i := range pushes {
					b.Push(rec(700 + i))
				}
				return nil
			})
		}
	}
	big := rec(5)
	big.Raw = make([]byte, 70<<10)
	for i := range big.Raw {
		big.Raw[i] = byte(i * 7)
	}
	return []crashCase{
		{"push", SyncDurable, func(s *Stack[Rec]) error { return s.Push(rec(100)) }},
		{"push with data file growth", SyncDurable, func(s *Stack[Rec]) error { return s.Push(big) }},
		{"pop", SyncDurable, func(s *Stack[Rec]) error { _, _, err := s.Pop(); return err }},
		{"batch push 300 with growth", SyncDurable, pushN(300, 200)},
		{"batch pop 10 push 4 (redo)", SyncDurable, popPush(10, 4)},
		{"batch pop 3 push 8 (redo + new slots)", SyncDurable, popPush(3, 8)},
		{"batch pop 6", SyncDurable, popPush(6, 0)},
		{"compact", SyncDurable, func(s *Stack[Rec]) error { return s.Compact() }},
		{"fast: batch pop 3 push 8 (redo)", SyncFast, popPush(3, 8)},
		{"fast: push then sync", SyncFast, func(s *Stack[Rec]) error {
			if err := s.Push(rec(300)); err != nil {
				return err
			}
			return s.Sync()
		}},
	}
}

// TestStack_CrashSteps_STACK11 fails each file step (write, sync,
// resize) of an operation in turn, also as a torn write. The files are
// then opened as a process crash leaves them (every write the OS got),
// and as a power loss could (each write since its file's last sync kept,
// lost or torn, at random): the stack must be exactly the state before
// the operation or after it, and take writes again.
func TestStack_CrashSteps_STACK11(t *testing.T) {
	root := t.TempDir()
	rng := rand.New(rand.NewPCG(11, uint64(time.Now().UnixNano())))
	run := 0
	powerTrials := 0
	for _, cc := range crashCases() {
		t.Run(cc.name, func(t *testing.T) {
			opts := testOpts{noSync: true, start: 4096}
			baseDir := filepath.Join(root, fmt.Sprintf("base%d", run))
			run++
			s := mustOpen[Rec](t, filepath.Join(baseDir, "st"), StackConfig{Sync: cc.mode}, opts)
			for i := range 40 {
				must(t, s.Push(rec(i)))
			}
			for range 5 {
				s.Pop()
			}
			before := contents(t, s)
			must(t, s.Close())

			dir := filepath.Join(root, fmt.Sprintf("r%d", run))
			run++
			copyDir(t, baseDir, dir)
			counter := &stepFault{}
			o := opts
			o.fault, o.record = counter.hook, true
			s = mustOpen[Rec](t, filepath.Join(dir, "st"), StackConfig{Sync: cc.mode}, o)
			counter.steps, counter.count = nil, 0
			must(t, cc.op(s))
			after := contents(t, s)
			if cc.mode == SyncDurable && (len(s.c.sf.unsynced) > 0 || len(s.c.df.unsynced) > 0) {
				t.Fatal("a durable operation returned with writes not synced")
			}
			must(t, s.Close())
			steps := counter.count
			t.Logf("%d steps: %s", steps, strings.Join(counter.steps, ", "))
			if strings.Contains(cc.name, "growth") && !strings.Contains(strings.Join(counter.steps, ","), "resize") {
				t.Fatal("no growth happened")
			}
			for n := 1; n <= steps; n++ {
				for _, torn := range []bool{false, true} {
					if torn && !strings.HasPrefix(counter.steps[n-1], "write") {
						continue
					}
					dir := filepath.Join(root, fmt.Sprintf("r%d", run))
					run++
					copyDir(t, baseDir, dir)
					f := &stepFault{n: n, torn: torn}
					o := opts
					o.fault, o.record = f.hook, true
					s := mustOpen[Rec](t, filepath.Join(dir, "st"), StackConfig{Sync: cc.mode}, o)
					f.count, f.steps = 0, nil
					err := cc.op(s)
					if !errors.Is(err, errInjected) {
						t.Fatalf("step %d: got %v, want the injected fault", n, err)
					}
					unsynced := map[string][]writeRec{"st.stack": s.c.sf.unsynced, "st.stack_data": s.c.df.unsynced}
					abandon(s)
					check := func(dir, how string) {
						b := filepath.Join(dir, "st")
						s := mustOpen[Rec](t, b, StackConfig{Sync: cc.mode}, testOpts{noSync: true})
						got := contents(t, s)
						if !equal(got, before) && !equal(got, after) {
							t.Fatalf("step %d (%s, torn %v, %s): %d items, neither before (%d) nor after (%d)",
								n, f.steps[n-1], torn, how, len(got), len(before), len(after))
						}
						must(t, s.Push(rec(999)))
						must(t, s.Close())
						s = mustOpen[Rec](t, b, StackConfig{})
						if v, ok, err := s.Peek(); !ok || err != nil || v.ID != 999 || s.Len() != len(got)+1 {
							t.Fatalf("step %d (%s): probe push lost: %v", n, how, err)
						}
						must(t, s.Close())
					}
					// Power loss first (on copies), then the process crash.
					if cc.mode == SyncDurable || strings.Contains(cc.name, "redo") {
						for trial := range 3 {
							pdir := filepath.Join(root, fmt.Sprintf("r%d", run))
							run++
							copyDir(t, dir, pdir)
							for name, recs := range unsynced {
								fh, err := os.OpenFile(filepath.Join(pdir, name), os.O_RDWR, 0)
								must(t, err)
								for i := len(recs) - 1; i >= 0; i-- {
									r := recs[i]
									switch rng.IntN(3) {
									case 1: // lost
										fh.WriteAt(r.old, r.off)
									case 2: // torn: the first half lost
										fh.WriteAt(r.old[:len(r.old)/2], r.off)
									}
								}
								fh.Close()
							}
							check(pdir, fmt.Sprintf("power loss %d", trial))
							powerTrials++
						}
					}
					check(dir, "process crash")
				}
			}
		})
	}
	t.Logf("%d power-loss trials", powerTrials)
}
