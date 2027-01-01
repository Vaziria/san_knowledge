package san_migration

import (
	"fmt"
	"iter"
)

// SyncMode says when a write reaches the disk.
type SyncMode int

const (
	// SyncDurable (the zero value, the default): Push, Pop and Batch are on
	// disk when they return (data and slots synced, then the header synced).
	SyncDurable SyncMode = iota
	// SyncFast: no sync per operation; the OS writes the pages later. A
	// process crash loses nothing, a power loss may lose what was written
	// since the last Sync (or Close). Call Sync at the points that matter.
	SyncFast
)

func (m SyncMode) String() string {
	switch m {
	case SyncDurable:
		return "SyncDurable"
	case SyncFast:
		return "SyncFast"
	}
	return fmt.Sprintf("SyncMode(%d)", int(m))
}

// StackConfig is the stack's settings; the zero value is the default.
type StackConfig struct {
	Sync SyncMode
}

// Stack is a file-backed stack of V: fname.stack holds a header and one
// fixed-size slot per item (offset, length, crc32), fname.stack_data the
// encoded items, both read through mmap. One process opens it at a time;
// inside it, one writer at a time and any number of readers.
type Stack[V any] struct {
	c     *stackCore
	codec *valueCodec[V]

	buf   []byte  // Push's encode buffer (wmu)
	spans [1]span // Push's one item (wmu)
}

// NewStack opens the stack named fname (the files fname.stack and
// fname.stack_data), creating it and its folder when missing. A second
// opener, in this process or another, gets ErrLocked. Opening files made
// with another V is ErrTypeMismatch.
func NewStack[V any](fname string, config StackConfig) (*Stack[V], error) {
	return newStack[V](fname, config, testOpts{})
}

func newStack[V any](fname string, config StackConfig, opts testOpts) (*Stack[V], error) {
	if config.Sync != SyncDurable && config.Sync != SyncFast {
		return nil, fmt.Errorf("%w: unknown sync mode %v", ErrBadConfig, config.Sync)
	}
	codec, err := newValueCodec[V]()
	if err != nil {
		return nil, err
	}
	if codec.size > maxItem {
		return nil, fmt.Errorf("%w: %d bytes (at most 1 GB)", ErrValueTooLarge, codec.size)
	}
	c, err := openCore(fname, config.Sync, opts, codec.layout, uint32(codec.size), codec.hash)
	if err != nil {
		return nil, err
	}
	return &Stack[V]{c: c, codec: codec}, nil
}

// encode appends v to buf, refusing values over the item limit.
func (s *Stack[V]) encode(v *V, buf []byte) ([]byte, error) {
	limit := maxItem
	if s.c.opts.limit > 0 {
		limit = s.c.opts.limit
	}
	if n := s.codec.encodedLen(v); n > limit {
		return buf, fmt.Errorf("%w: %d bytes", ErrValueTooLarge, n)
	}
	return s.codec.encode(v, buf), nil
}

// get decodes a copy of item i. The caller holds mu (shared) or wmu.
func (s *Stack[V]) get(i int) (V, error) {
	var v V
	b, err := s.c.item(i)
	if err != nil {
		return v, err
	}
	if err := s.codec.decode(b, &v, false); err != nil {
		return v, &CorruptError{Index: i, Path: s.c.df.path, Reason: err.Error()}
	}
	return v, nil
}

// Push puts v on top.
func (s *Stack[V]) Push(v V) error {
	c := s.c
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if err := c.writable(); err != nil {
		return err
	}
	buf, err := s.encode(&v, s.buf[:0])
	if err != nil {
		return err
	}
	s.spans[0] = span{0, len(buf)}
	err = c.apply(c.n, buf, s.spans[:])
	if cap(buf) > 1<<20 {
		buf = nil // do not keep a big value's buffer
	}
	s.buf = buf
	return err
}

// Pop takes the top item off and returns it (a copy). false means the
// stack was empty. Only the header changes: the item's bytes stay in the
// files until a Push writes over them or Compact cuts them off. A damaged
// top item is a *CorruptError and is not popped.
func (s *Stack[V]) Pop() (V, bool, error) {
	c := s.c
	c.wmu.Lock()
	defer c.wmu.Unlock()
	var zero V
	if err := c.writable(); err != nil {
		return zero, false, err
	}
	if c.n == 0 {
		return zero, false, nil
	}
	v, err := s.get(c.n - 1)
	if err != nil {
		return zero, false, err
	}
	if err := c.apply(c.n-1, nil, nil); err != nil {
		return zero, false, err
	}
	return v, true, nil
}

// Peek returns the top item (a copy) without taking it off; false means
// the stack is empty.
func (s *Stack[V]) Peek() (V, bool, error) {
	c := s.c
	c.mu.RLock()
	defer c.mu.RUnlock()
	var zero V
	if c.closed {
		return zero, false, ErrClosed
	}
	if c.n == 0 {
		return zero, false, nil
	}
	v, err := s.get(c.n - 1)
	if err != nil {
		return zero, false, err
	}
	return v, true, nil
}

// At returns item i (0 = bottom, Len()-1 = top), a copy: one slot read
// and one decode, O(1). An index outside [0, Len()) is ErrOutOfRange.
func (s *Stack[V]) At(i int) (V, error) {
	c := s.c
	c.mu.RLock()
	defer c.mu.RUnlock()
	var zero V
	if err := s.check(i); err != nil {
		return zero, err
	}
	return s.get(i)
}

func (s *Stack[V]) check(i int) error {
	if s.c.closed {
		return ErrClosed
	}
	if i < 0 || i >= s.c.n {
		return fmt.Errorf("%w: %d (len %d)", ErrOutOfRange, i, s.c.n)
	}
	return nil
}

// View calls fn with item i without copying it: for a V without strings,
// pointers or slices, v points straight into the mapped file; otherwise
// its strings do (pointers and slices are new memory). v is valid only
// inside fn and is read-only. fn runs under the read lock: it must not
// call the stack (a write would wait for fn forever, and so may a read
// while a writer waits).
func (s *Stack[V]) View(i int, fn func(v *V)) error {
	c := s.c
	c.mu.RLock()
	defer c.mu.RUnlock()
	if err := s.check(i); err != nil {
		return err
	}
	b, err := c.item(i)
	if err != nil {
		return err
	}
	if s.codec.layout == layoutRaw {
		p, err := s.codec.rawView(b)
		if err != nil {
			return &CorruptError{Index: i, Path: c.df.path, Reason: err.Error()}
		}
		fn(p)
		return nil
	}
	var v V
	if err := s.codec.decode(b, &v, true); err != nil {
		return &CorruptError{Index: i, Path: c.df.path, Reason: err.Error()}
	}
	fn(&v)
	return nil
}

// Len is the number of items (0 after Close).
func (s *Stack[V]) Len() int {
	c := s.c
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.closed {
		return 0
	}
	return c.n
}

// step reads item i for an iterator: ok is false when i is no longer on
// the stack. n is the length at that moment.
func (s *Stack[V]) step(i int) (v V, n int, ok bool) {
	c := s.c
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.closed {
		return v, 0, false
	}
	n = c.n
	if i < 0 || i >= n {
		return v, n, false
	}
	v, err := s.get(i)
	if err != nil {
		panic(err)
	}
	return v, n, true
}

// All yields the items bottom to top, copies, with their index. It covers
// the items there when the loop starts (indices 0..Len()-1 then); items
// pushed during the loop are not yielded. Each item is read under the read
// lock when its step comes (not held while the loop body runs, so the body
// may Push or Pop): if pops take the stack below the next index the loop
// ends there, and an index popped and pushed again before the loop gets
// there yields the new item. A damaged item panics with a *CorruptError
// (iterators have no error result).
func (s *Stack[V]) All() iter.Seq2[int, V] {
	return func(yield func(int, V) bool) {
		end := s.Len()
		for i := 0; i < end; i++ {
			v, _, ok := s.step(i)
			if !ok || !yield(i, v) {
				return
			}
		}
	}
}

// Reverse yields the items top to bottom, copies, with their index. It
// starts at the top when the loop starts; if pops take the stack below
// the next index, it goes on from the new top. Otherwise as All.
func (s *Stack[V]) Reverse() iter.Seq2[int, V] {
	return func(yield func(int, V) bool) {
		for i := s.Len() - 1; i >= 0; i-- {
			v, n, ok := s.step(i)
			if !ok {
				if i = n; i == 0 { // i-- makes it n-1, the new top
					return
				}
				continue
			}
			if !yield(i, v) {
				return
			}
		}
	}
}

// Batch runs fn, then commits every Push and Pop it made at once: all of
// them or (fn returns an error or panics, or the commit fails) none. One
// commit: SyncDurable syncs once for the whole batch. fn must not call the
// Stack's write methods (Push, Pop, Batch, Sync, Compact, Close): they
// wait for the batch. Reads of the Stack inside fn see the state before
// the batch; b's own methods see the batch.
func (s *Stack[V]) Batch(fn func(b *StackBatch[V]) error) error {
	c := s.c
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if err := c.writable(); err != nil {
		return err
	}
	b := &StackBatch[V]{s: s, low: c.n}
	err := fn(b)
	b.done = true
	if err != nil {
		return err
	}
	if b.low == c.n && len(b.spans) == 0 {
		return nil
	}
	return c.apply(b.low, b.buf, b.spans)
}

// StackBatch collects the Pushes and Pops of one Batch.
type StackBatch[V any] struct {
	s     *Stack[V]
	low   int    // committed items still on the stack (pops below the batch's own pushes)
	buf   []byte // the batch's pushes, encoded, each 8-byte aligned
	spans []span
	done  bool
}

var errBatchDone = fmt.Errorf("%w: the batch is over", ErrClosed)

// Len is the stack's length with the batch so far.
func (b *StackBatch[V]) Len() int { return b.low + len(b.spans) }

// Push puts v on top (in the batch).
func (b *StackBatch[V]) Push(v V) error {
	if b.done {
		return errBatchDone
	}
	start := int(align8(uint64(len(b.buf))))
	for len(b.buf) < start {
		b.buf = append(b.buf, 0)
	}
	buf, err := b.s.encode(&v, b.buf)
	if err != nil {
		b.buf = b.buf[:start]
		return err
	}
	b.buf = buf
	b.spans = append(b.spans, span{start, len(buf) - start})
	return nil
}

// Peek returns the top item with the batch so far (a copy).
func (b *StackBatch[V]) Peek() (V, bool, error) {
	var v V
	if b.done {
		return v, false, errBatchDone
	}
	if n := len(b.spans); n > 0 {
		sp := b.spans[n-1]
		if err := b.s.codec.decode(b.buf[sp.start:sp.start+sp.n], &v, false); err != nil {
			return v, false, err
		}
		return v, true, nil
	}
	if b.low == 0 {
		return v, false, nil
	}
	v, err := b.s.get(b.low - 1)
	if err != nil {
		return v, false, err
	}
	return v, true, nil
}

// Pop takes the top item off (in the batch) and returns it (a copy).
func (b *StackBatch[V]) Pop() (V, bool, error) {
	v, ok, err := b.Peek()
	if !ok || err != nil {
		return v, ok, err
	}
	if n := len(b.spans); n > 0 {
		b.buf = b.buf[:b.spans[n-1].start]
		b.spans = b.spans[:n-1]
	} else {
		b.low--
	}
	return v, true, nil
}

// Sync makes every write so far durable (SyncFast): both files synced,
// then a header saying so, synced. With SyncDurable there is nothing to do.
func (s *Stack[V]) Sync() error {
	c := s.c
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if err := c.writable(); err != nil {
		return err
	}
	return c.sync()
}

// Compact shrinks both files to what the items on the stack use (at least
// 64 KB each), cutting off what pops left behind. Items do not move.
func (s *Stack[V]) Compact() error {
	c := s.c
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if err := c.writable(); err != nil {
		return err
	}
	return c.compact()
}

// Close syncs (SyncFast), unmaps and closes the files and frees the lock.
// Closing twice is fine.
func (s *Stack[V]) Close() error {
	c := s.c
	c.wmu.Lock()
	defer c.wmu.Unlock()
	return c.close()
}
