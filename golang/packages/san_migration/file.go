package san_migration

import (
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/edsrzf/mmap-go"
)

// mfile is a file and its read-only mapping. Reads go through m; writes go
// through WriteAt and Sync on f (never through the mapping), so the order of
// syncs is the order on disk. (The approach of golang/packages/san_btree's
// file.go.)
type mfile struct {
	f    *os.File
	m    mmap.MMap
	path string

	isNew    bool // created or resized since its last sync: the next sync is a full one
	fullSync bool // the data-only flush is not supported here

	unsynced []writeRec // test hook (testOpts.record): writes not synced yet
}

// writeRec is one write since the file's last sync, with the bytes it
// replaced, so a test can play a power loss (any subset of them lost).
type writeRec struct {
	off      int64
	old, new []byte
}

// testOpts are hooks for the tests; NewStack uses none of them.
type testOpts struct {
	// fault is called before every write, sync and resize (op "write",
	// "sync", "resize") with the file's path. An error fails that step;
	// errTorn on a write writes half the bytes first.
	fault  func(op, path string) error
	noSync bool  // count the syncs but skip the flush (fast tests)
	record bool  // keep the unsynced writes (mfile.unsynced)
	start  int64 // initial file size instead of 64 KB (growth tests)
	limit  int   // item size limit instead of 1 GB (ErrValueTooLarge tests)
}

var errTorn = errors.New("san_migration: torn write (test)")

func (s *stackCore) fault(op string, f *mfile) error {
	if s.opts.fault == nil {
		return nil
	}
	return s.opts.fault(op, f.path)
}

func (s *stackCore) writeAt(f *mfile, p []byte, off int64) error {
	if err := s.fault("write", f); err != nil {
		if errors.Is(err, errTorn) {
			s.record(f, p[:len(p)/2], off)
			f.f.WriteAt(p[:len(p)/2], off)
		}
		return err
	}
	s.record(f, p, off)
	_, err := f.f.WriteAt(p, off)
	return err
}

func (s *stackCore) record(f *mfile, p []byte, off int64) {
	if !s.opts.record {
		return
	}
	old := make([]byte, len(p))
	n, _ := f.f.ReadAt(old, off)
	f.unsynced = append(f.unsynced, writeRec{off: off, old: old[:n], new: append([]byte(nil), p...)})
}

// syncFiles makes the written bytes of every file durable, the files at
// the same time (one goroutine each): one flush round, not one per file.
// The fault hook sees the files in order first.
func (s *stackCore) syncFiles(fs ...*mfile) error {
	for _, f := range fs {
		if err := s.fault("sync", f); err != nil {
			return err
		}
	}
	if s.opts.noSync {
		for _, f := range fs {
			f.unsynced = nil
		}
		return nil
	}
	if len(fs) == 1 {
		return fs[0].sync()
	}
	errs := make([]error, len(fs))
	var wg sync.WaitGroup
	for i, f := range fs[1:] {
		wg.Go(func() { errs[i+1] = f.sync() })
	}
	errs[0] = fs[0].sync()
	wg.Wait()
	return errors.Join(errs...)
}

// sync flushes the file: data and the metadata to read it (fdatasync, or
// its Windows match), the full flush when the file is new or resized since
// its last sync or the data-only one is not supported there.
func (f *mfile) sync() error {
	fallback, err := dataSync(f.f, f.fullSync || f.isNew)
	if fallback {
		f.fullSync = true
	}
	if err == nil {
		f.isNew = false
		f.unsynced = nil
	}
	return err
}

// mapAll maps the whole file read-only.
func (f *mfile) mapAll() error {
	fi, err := f.f.Stat()
	if err != nil {
		return err
	}
	if fi.Size() == 0 {
		return fmt.Errorf("%w: %s is empty", ErrCorrupt, f.path)
	}
	m, err := mmap.MapRegion(f.f, int(fi.Size()), mmap.RDONLY, 0, 0)
	if err != nil {
		return fmt.Errorf("san_migration: map %s: %w", f.path, err)
	}
	f.m = m
	return nil
}

func (f *mfile) unmap() error {
	if f.m == nil {
		return nil
	}
	err := f.m.Unmap()
	f.m = nil
	return err
}

func (f *mfile) close() error {
	err := f.unmap()
	if f.f != nil {
		if e := f.f.Close(); err == nil {
			err = e
		}
		f.f = nil
	}
	return err
}

// resize grows (or cuts) the file and maps it again. On Windows a mapped
// file cannot change size, so the mapping goes first: the caller holds the
// stack's exclusive lock, so no reader is in the old mapping.
func (s *stackCore) resize(f *mfile, size int64) error {
	if err := f.unmap(); err != nil {
		return err
	}
	ferr := s.fault("resize", f)
	if ferr == nil {
		ferr = f.f.Truncate(size)
	}
	f.isNew = true // a full sync for the new size
	if err := f.mapAll(); err != nil {
		return errors.Join(ferr, err)
	}
	return ferr
}

// grownSize is the size a file of size cur grows to so it holds need
// bytes: doubling up to limit, then limit at a time.
func grownSize(cur, need, limit int64) int64 {
	n := max(cur, 1)
	for n < need {
		if n < limit {
			n *= 2
		} else {
			n += limit
		}
	}
	return n
}
