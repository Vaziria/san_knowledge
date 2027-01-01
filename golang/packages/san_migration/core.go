package san_migration

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"sync"
)

// Errors. Test them with errors.Is; a damaged item is a *CorruptError
// (errors.As) that also matches ErrCorrupt.
var (
	ErrCorrupt       = errors.New("san_migration: stack files are corrupt")
	ErrLocked        = errors.New("san_migration: stack file in use by another process")
	ErrOutOfRange    = errors.New("san_migration: index out of range")
	ErrClosed        = errors.New("san_migration: stack is closed")
	ErrBroken        = errors.New("san_migration: a commit failed half way; close and open the stack again")
	ErrBadValueType  = errors.New("san_migration: value type not allowed")
	ErrTypeMismatch  = errors.New("san_migration: the files were made with another value type")
	ErrValueTooLarge = errors.New("san_migration: value too large (an item is at most 1 GB encoded)")
	ErrBadConfig     = errors.New("san_migration: bad config")
)

// CorruptError is a damaged item: its crc32 does not match, its slot
// points outside the data file, or its bytes do not decode. Index is the
// item's index (0 = bottom). It matches ErrCorrupt with errors.Is.
type CorruptError struct {
	Index  int
	Path   string
	Reason string
}

func (e *CorruptError) Error() string {
	return fmt.Sprintf("san_migration: %s: item %d is corrupt: %s", e.Path, e.Index, e.Reason)
}

func (e *CorruptError) Unwrap() error { return ErrCorrupt }

// span is one encoded item in a write buffer.
type span struct{ start, n int }

// stackCore is the non-generic part of a Stack: the two files, the
// header, the locks and the commit.
//
// Locks: wmu is held by the one writer (Push, Pop, Batch, Sync, Compact,
// Close) for the whole operation; mu is taken shared by every read, and
// exclusively by the writer only to remap a file, publish a new count, or
// copy a batch's redo slots into place. A Push writes its item past the
// published top, where no reader looks, so reads go on during its writes
// and syncs.
type stackCore struct {
	opts testOpts
	mode SyncMode

	wmu sync.Mutex
	mu  sync.RWMutex

	sf, df *mfile
	n      int // published item count (mu)
	closed bool

	hdr    header // the last commit (wmu)
	seed   uint32 // chainSeed(fileID)
	broken error  // a commit failed after its header write began (wmu)
	dirty  bool   // SyncFast: written since the last Sync (wmu)

	hbuf, sbuf []byte // header and slot scratch (wmu)

	dropped int // items dropped as torn when the stack opened (tests)
}

func (c *stackCore) start() int64 {
	if c.opts.start > 0 {
		return c.opts.start
	}
	return initialSize
}

// slot returns item i's 16-byte slot in the mapping.
func (c *stackCore) slot(i int) []byte {
	p := slotPos(i)
	return c.sf.m[p : p+slotSize]
}

// item returns item i's encoded bytes in the mapping, checked: the slot
// in range and the chained crc32 good. The caller holds mu (shared) or wmu.
func (c *stackCore) item(i int) ([]byte, error) {
	if slotPos(i+1) > len(c.sf.m) {
		return nil, &CorruptError{Index: i, Path: c.sf.path, Reason: "slot past the end of the file"}
	}
	sl := c.slot(i)
	off, n := le.Uint64(sl), uint64(le.Uint32(sl[8:]))
	dm := uint64(len(c.df.m))
	if off < dataStart || off%8 != 0 || off > dm || n > dm-off {
		return nil, &CorruptError{Index: i, Path: c.sf.path, Reason: "slot points outside the data file"}
	}
	prev := c.seed
	if i > 0 {
		prev = le.Uint32(c.slot(i - 1)[12:])
	}
	b := c.df.m[off : off+n]
	if itemCRC(prev, sl[:12], b) != le.Uint32(sl[12:]) {
		return nil, &CorruptError{Index: i, Path: c.df.path, Reason: "crc32 does not match"}
	}
	return b, nil
}

// end is where the data of item i goes: after item i-1, 8-byte aligned.
func (c *stackCore) end(i int) (uint64, error) {
	if i == 0 {
		return dataStart, nil
	}
	sl := c.slot(i - 1)
	off, n := le.Uint64(sl), uint64(le.Uint32(sl[8:]))
	if off < dataStart || off > uint64(len(c.df.m)) || n > uint64(len(c.df.m))-off {
		return 0, &CorruptError{Index: i - 1, Path: c.sf.path, Reason: "slot points outside the data file"}
	}
	return align8(off + n), nil
}

func (c *stackCore) writable() error {
	if c.closed {
		return ErrClosed
	}
	if c.broken != nil {
		return fmt.Errorf("%w (%v)", ErrBroken, c.broken)
	}
	return nil
}

// ensure grows f (doubling, then by limit) so it holds need bytes.
func (c *stackCore) ensure(f *mfile, need int64, limit int64) error {
	if need <= int64(len(f.m)) {
		return nil
	}
	size := grownSize(int64(len(f.m)), need, limit)
	c.mu.Lock()
	err := c.resize(f, size)
	c.mu.Unlock()
	return err
}

func (c *stackCore) writeHeader(h *header) error {
	c.hbuf = encodeHeaderTo(c.hbuf, h)
	return c.writeAt(c.sf, c.hbuf, headerOff(h.seq))
}

func encodeHeaderTo(b []byte, h *header) []byte {
	if cap(b) < headerSize {
		b = make([]byte, headerSize)
	}
	return putHeader(b[:headerSize], h)
}

// apply commits one change: the stack goes down from c.n items to low
// (pops), then the items in spans of buf are pushed on top. Push, Pop and
// Batch all end here.
//
// Order (SyncDurable): the items' data and slots are written past the
// committed top, both files are synced (one round, in parallel), then the
// header copy the last commit did not use is written and synced. A crash
// before that header write leaves the last commit; a torn header write
// fails its crc32 and the other copy (the last commit) wins.
//
// When the batch popped below the committed top and pushed again (low <
// c.n), the slots it rewrites are still used by the last commit: they go
// to a redo area first (see header), and are copied into place, under the
// exclusive lock, only after the header that commits them is synced.
func (c *stackCore) apply(low int, buf []byte, spans []span) error {
	base := c.n
	cur := low + len(spans)
	durable := c.mode == SyncDurable
	h := c.hdr
	h.seq++
	h.count = uint64(cur)
	h.redoFrom, h.redoAt, h.redoCount, h.redoCRC = 0, 0, 0, 0
	k := 0 // slots that rewrite the last commit's slots (redo)
	if len(spans) > 0 {
		from := low
		if low < base {
			from = base // no committed data is overwritten
		}
		off, err := c.end(from)
		if err != nil {
			return err
		}
		last := spans[len(spans)-1]
		dlen := last.start + last.n
		k = max(0, min(cur, base)-low)
		if k > 0 {
			// Rewriting committed slots: synced in order in SyncFast too, so
			// a power loss cannot leave half of them in place.
			durable = true
		}
		slotEnd := cur
		if k > 0 {
			slotEnd = max(base, cur) + k
		}
		if err := c.ensure(c.df, int64(off)+int64(dlen), dataGrowCap); err != nil {
			return err
		}
		if err := c.ensure(c.sf, int64(slotPos(slotEnd)), stackGrowCap); err != nil {
			return err
		}
		need := slotSize * len(spans)
		if cap(c.sbuf) < need {
			c.sbuf = make([]byte, need)
		}
		slots := c.sbuf[:need]
		prev := c.seed
		if low > 0 {
			prev = le.Uint32(c.slot(low - 1)[12:])
		}
		for j, sp := range spans {
			prev = putSlot(slots[j*slotSize:], prev, off+uint64(sp.start), buf[sp.start:sp.start+sp.n])
		}
		if err := c.writeAt(c.df, buf[:dlen], int64(off)); err != nil {
			return err
		}
		if k > 0 {
			redo := slots[:slotSize*k]
			at := max(base, cur)
			if err := c.writeAt(c.sf, redo, int64(slotPos(at))); err != nil {
				return err
			}
			if len(spans) > k {
				if err := c.writeAt(c.sf, slots[slotSize*k:], int64(slotPos(base))); err != nil {
					return err
				}
			}
			h.redoFrom, h.redoAt, h.redoCount = uint64(low), uint64(at), uint32(k)
			h.redoCRC = crc32.Checksum(redo, castagnoli)
		} else if err := c.writeAt(c.sf, slots, int64(slotPos(low))); err != nil {
			return err
		}
		if durable {
			if err := c.syncFiles(c.df, c.sf); err != nil {
				return err
			}
		}
	}
	if durable {
		h.durable = h.count
	} else {
		h.durable = min(h.durable, uint64(low))
	}
	if err := c.writeHeader(&h); err != nil {
		c.broken = err
		return err
	}
	if durable {
		if err := c.syncFiles(c.sf); err != nil {
			c.broken = err
			return err
		}
	}
	c.hdr = h
	if c.mode == SyncFast && k == 0 {
		c.dirty = true
	}
	if k == 0 {
		c.mu.Lock()
		c.n = cur
		c.mu.Unlock()
		return nil
	}
	// The batch is committed: copy its redo slots into place. Readers wait
	// (they would read half-written slots).
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.finishRedo(&h); err != nil {
		c.broken = err
		return err
	}
	c.n = cur
	return nil
}

// finishRedo copies the committed redo slots of h into place and writes a
// header without the redo.
func (c *stackCore) finishRedo(h *header) error {
	k := int(h.redoCount)
	at, from := int(h.redoAt), int(h.redoFrom)
	redo := append([]byte(nil), c.sf.m[slotPos(at):slotPos(at+k)]...)
	if err := c.writeAt(c.sf, redo, int64(slotPos(from))); err != nil {
		return err
	}
	// Always synced, in both modes: the slots in place before the header
	// that drops the redo.
	if err := c.syncFiles(c.sf); err != nil {
		return err
	}
	h2 := *h
	h2.seq++
	h2.redoFrom, h2.redoAt, h2.redoCount, h2.redoCRC = 0, 0, 0, 0
	if err := c.writeHeader(&h2); err != nil {
		return err
	}
	if err := c.syncFiles(c.sf); err != nil {
		return err
	}
	c.hdr = h2
	return nil
}

// sync makes everything written durable (SyncFast): both files, then a
// header that says so, then that header.
func (c *stackCore) sync() error {
	if !c.dirty {
		return nil
	}
	if err := c.syncFiles(c.df, c.sf); err != nil {
		return err
	}
	h := c.hdr
	h.seq++
	h.durable = h.count
	if err := c.writeHeader(&h); err != nil {
		c.broken = err
		return err
	}
	if err := c.syncFiles(c.sf); err != nil {
		c.broken = err
		return err
	}
	c.hdr = h
	c.dirty = false
	return nil
}

func roundUp(n, to int64) int64 { return (n + to - 1) / to * to }

// compact cuts both files after the top item (keeping at least the start
// size). Items do not move; only the popped tail goes.
func (c *stackCore) compact() error {
	if err := c.sync(); err != nil {
		return err
	}
	e, err := c.end(c.n)
	if err != nil {
		return err
	}
	dsz := max(c.start(), roundUp(int64(e), 4096))
	ssz := max(c.start(), roundUp(int64(slotPos(c.n)), 4096))
	var files []*mfile
	c.mu.Lock()
	for _, x := range []struct {
		f    *mfile
		size int64
	}{{c.df, dsz}, {c.sf, ssz}} {
		if x.size < int64(len(x.f.m)) {
			if err := c.resize(x.f, x.size); err != nil {
				c.mu.Unlock()
				return err
			}
			files = append(files, x.f)
		}
	}
	c.mu.Unlock()
	if len(files) == 0 {
		return nil
	}
	return c.syncFiles(files...)
}

func (c *stackCore) close() error {
	if c.closed {
		return nil
	}
	var err error
	if c.broken == nil {
		err = c.sync()
	}
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	return errors.Join(err, c.release())
}

// release closes the files without writing anything (also a crash in tests).
func (c *stackCore) release() error {
	var errs []error
	if c.df != nil {
		errs = append(errs, c.df.close())
	}
	if c.sf != nil {
		if c.sf.f != nil {
			unlockFile(c.sf.f)
		}
		errs = append(errs, c.sf.close())
	}
	return errors.Join(errs...)
}

// openCore opens (or creates) fname.stack and fname.stack_data for a value
// type with this layout, size and hash.
func openCore(fname string, mode SyncMode, opts testOpts, layout byte, vsize uint32, vhash uint64) (*stackCore, error) {
	if dir := filepath.Dir(fname); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	sp, dp := fname+".stack", fname+".stack_data"
	c := &stackCore{opts: opts, mode: mode}
	f, err := os.OpenFile(sp, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		if errors.Is(err, ErrLocked) {
			return nil, fmt.Errorf("%w: %s", ErrLocked, sp)
		}
		return nil, err
	}
	c.sf = &mfile{f: f, path: sp}
	fail := func(err error) (*stackCore, error) {
		c.release()
		return nil, err
	}
	fresh, err := isFresh(f, max(c.start(), initialSize))
	if err != nil {
		return fail(err)
	}
	if fresh {
		// A new stack file next to a data file that holds items is not a
		// crash during creation (that leaves at most a data header): the
		// slot table was lost, and wiping the items would hide it.
		used, err := holdsItems(dp, max(c.start(), initialSize))
		if err != nil {
			return fail(err)
		}
		if used {
			return fail(fmt.Errorf("%w: %s is empty but %s holds items", ErrCorrupt, sp, dp))
		}
		if err := c.create(dp, layout, vsize, vhash); err != nil {
			return fail(err)
		}
	} else {
		df, err := os.OpenFile(dp, os.O_RDWR, 0)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return fail(fmt.Errorf("%w: %s is missing", ErrCorrupt, dp))
			}
			return fail(err)
		}
		c.df = &mfile{f: df, path: dp}
	}
	if err := c.sf.mapAll(); err != nil {
		return fail(err)
	}
	if err := c.df.mapAll(); err != nil {
		return fail(err)
	}
	if err := c.load(layout, vsize, vhash); err != nil {
		return fail(err)
	}
	return c, nil
}

// isFresh reports whether fname.stack is new: empty, or only zero bytes
// in a file of at most the start size (a crash while it was created; no
// item was ever pushed, since a pushed item's slot is never all zero).
func isFresh(f *os.File, start int64) (bool, error) {
	fi, err := f.Stat()
	if err != nil {
		return false, err
	}
	if fi.Size() == 0 {
		return true, nil
	}
	if fi.Size() > start {
		return false, nil
	}
	b := make([]byte, fi.Size())
	if _, err := f.ReadAt(b, 0); err != nil {
		return false, err
	}
	return allZero(b), nil
}

// holdsItems reports whether a data file has bytes past its header: it is
// bigger than the start size or has a non-zero byte after the header.
func holdsItems(dp string, start int64) (bool, error) {
	f, err := os.Open(dp)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return false, err
	}
	if fi.Size() > start {
		return true, nil
	}
	b := make([]byte, fi.Size())
	if _, err := f.ReadAt(b, 0); err != nil {
		return false, err
	}
	return !allZero(b[min(len(b), dataStart):]), nil
}

func allZero(b []byte) bool {
	for _, x := range b {
		if x != 0 {
			return false
		}
	}
	return true
}

// create makes both files: the data file (header, synced), then the stack
// file's first header (synced). A crash before that header leaves a stack
// file of zero bytes, which the next open creates again.
func (c *stackCore) create(dp string, layout byte, vsize uint32, vhash uint64) error {
	var idb [8]byte
	if _, err := rand.Read(idb[:]); err != nil {
		return err
	}
	id := binary.LittleEndian.Uint64(idb[:])
	f, err := os.OpenFile(dp, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	c.df = &mfile{f: f, path: dp, isNew: true}
	c.sf.isNew = true
	if err := f.Truncate(c.start()); err != nil {
		return err
	}
	if err := c.writeAt(c.df, encodeDataHeader(id), 0); err != nil {
		return err
	}
	if err := c.syncFiles(c.df); err != nil {
		return err
	}
	if err := c.sf.f.Truncate(c.start()); err != nil {
		return err
	}
	h := header{layout: layout, valueSize: vsize, valueHash: vhash, fileID: id, seq: 1}
	if err := c.writeHeader(&h); err != nil {
		return err
	}
	if err := c.syncFiles(c.sf); err != nil {
		return err
	}
	return syncDir(filepath.Dir(dp))
}

// load reads the header (the valid copy with the higher seq), checks the
// value type and the data file, finishes a committed redo, drops items a
// SyncFast crash left torn on top, and checks the top items.
func (c *stackCore) load(layout byte, vsize uint32, vhash uint64) error {
	a, okA := decodeHeader(c.sf.m[0:headerSize])
	b, okB := decodeHeader(c.sf.m[headerSize : 2*headerSize])
	var h header
	switch {
	case okA && okB:
		h = a
		if b.seq > a.seq {
			h = b
		}
	case okA:
		h = a
	case okB:
		h = b
	default:
		return fmt.Errorf("%w: %s: both header copies are damaged", ErrCorrupt, c.sf.path)
	}
	if h.layout != layout || h.valueSize != vsize || h.valueHash != vhash {
		return fmt.Errorf("%w: %s", ErrTypeMismatch, c.sf.path)
	}
	if err := checkDataHeader(c.df.m, h.fileID, c.df.path); err != nil {
		return err
	}
	maxSlots := uint64(len(c.sf.m)-slotsStart) / slotSize
	if h.count > maxSlots {
		return fmt.Errorf("%w: %s: header counts %d items, the file has room for %d", ErrCorrupt, c.sf.path, h.count, maxSlots)
	}
	h.durable = min(h.durable, h.count)
	c.hdr = h
	c.seed = chainSeed(h.fileID)
	c.n = int(h.count)
	if h.redoCount > 0 {
		k := uint64(h.redoCount)
		if h.redoFrom+k > h.count || h.redoAt+k > maxSlots {
			return fmt.Errorf("%w: %s: redo out of range", ErrCorrupt, c.sf.path)
		}
		redo := c.sf.m[slotPos(int(h.redoAt)):slotPos(int(h.redoAt+k))]
		if crc32.Checksum(redo, castagnoli) != h.redoCRC {
			return fmt.Errorf("%w: %s: the committed redo slots are damaged", ErrCorrupt, c.sf.path)
		}
		if err := c.finishRedo(&h); err != nil {
			return err
		}
	}
	// Items above `durable` were written without a sync since (SyncFast):
	// after a power loss the first one that does not check out and every
	// one above it are dropped. Below `durable` damage is an error.
	cnt := c.n
	for i := int(c.hdr.durable); i < c.n; i++ {
		if _, err := c.item(i); err != nil {
			cnt = i
			break
		}
	}
	if cnt != c.n {
		c.dropped = c.n - cnt
		if err := c.syncFiles(c.df, c.sf); err != nil {
			return err
		}
		h := c.hdr
		h.seq++
		h.count, h.durable = uint64(cnt), uint64(cnt)
		if err := c.writeHeader(&h); err != nil {
			return err
		}
		if err := c.syncFiles(c.sf); err != nil {
			return err
		}
		c.hdr = h
		c.n = cnt
	}
	for i := c.n - 1; i >= max(0, c.n-checkTop); i-- {
		if _, err := c.item(i); err != nil {
			return err
		}
	}
	return nil
}
