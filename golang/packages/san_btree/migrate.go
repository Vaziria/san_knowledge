package san_btree

import (
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unsafe"
)

// Changing the value type of an index: the files stay tied to the type they
// were made with (ErrTypeMismatch otherwise), and Migrate copies them into
// the new type once (the user, 2026-12-03: "a is enough", a copy step
// rather than schema evolution in the files).

// ErrSkip, returned by a Migrate fn, leaves that entry out of the new index.
var ErrSkip = errors.New("san_btree: skip entry")

// migrateBatch is the number of entries per commit while Migrate copies (a
// variable so tests can make it small).
var migrateBatch = 4096

const (
	migrateSuffix = "~new"     // the new index is built as fname~new.index, fname~new_<n>.data
	markerSuffix  = ".migrate" // fname.migrate: the new files are complete, swap them in
	markerMagic   = "san_btree migrate 1"
)

// Migrate copies every entry of the index at fname, read as Old, into a new
// index of New, then swaps the new files in. fn converts one entry;
// returning ErrSkip leaves it out, any other error stops Migrate with
// nothing changed. ByName is a ready-made fn for added, removed and
// reordered fields.
//
// The index must not be open (ErrInUse otherwise). A wrong Old fails with
// ErrTypeMismatch and changes nothing. The new index keeps the old chunk
// size and data file size unless opts say otherwise.
//
// The new files are built beside the old ones (fname~new.index,
// fname~new_<n>.data), so the disk needs room for both for a while. When
// they are complete, the file fname.migrate is written and the new files
// take the old names; a crash from then on is finished by the next
// NewIndex (or Migrate), a crash before it leaves the old index as it was.
// The old files are deleted once the new index holds as many keys as were
// copied.
func Migrate[K Key, Old, New any](fname string, fn func(k K, old Old) (New, error), opts ...Option) error {
	if err := migrate(fname, fn, opts); err != nil {
		return fmt.Errorf("san_btree: migrate %s: %w", fname, err)
	}
	return nil
}

func migrate[K Key, Old, New any](fname string, fn func(K, Old) (New, error), opts []Option) error {
	if fn == nil {
		return fmt.Errorf("%w: fn is nil", ErrBadOption)
	}
	base := filepath.Clean(fname)
	var o options
	for _, f := range opts {
		f(&o)
	}
	// The test hooks go to every open; ChunkSize and DataFileSize only to
	// the new index.
	hooks := Option(func(x *options) { x.growCap, x.noSync, x.fault = o.growCap, o.noSync, o.fault })
	if ok, err := indexExists(base); err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("no index %s.index: %w", base, fs.ErrNotExist)
	}

	old, err := NewIndex[K, Old](base, hooks) // also finishes an earlier swap
	if err != nil {
		return err
	}
	oldOpen := true
	defer func() {
		if oldOpen {
			old.Close()
		}
	}()

	// Files left by a Migrate that stopped before its marker; the old
	// index's lock is held, so no other Migrate is writing them.
	newBase := base + migrateSuffix
	removeIndexFiles(newBase, &o)
	removeFile(base+markerSuffix+".tmp", &o)

	nopts := append([]Option{ChunkSize(old.c.cfg.chunkSize), DataFileSize(old.c.cfg.dataLimit), hooks}, opts...)
	nix, err := NewIndex[K, New](newBase, nopts...)
	if err != nil {
		removeIndexFiles(newBase, &o)
		return err
	}
	newOpen := true
	defer func() {
		if newOpen {
			nix.Close()
		}
	}()
	kept, err := migrateCopy(old, nix, fn)
	if err == nil {
		newOpen = false
		err = nix.Close()
	}
	var seqs []uint32
	if err == nil {
		seqs, err = listDataFiles(newBase)
	}
	if err == nil && len(seqs) == 0 {
		err = corruptf("the new index has no data file")
	}
	if err != nil {
		if newOpen {
			newOpen = false
			nix.Close()
		}
		removeIndexFiles(newBase, &o)
		return err
	}

	live, err := writeMarker(base, seqs, &o)
	if err != nil {
		if !live {
			removeIndexFiles(newBase, &o)
		}
		return err
	}
	// From here the marker stands: an error leaves it, and the next open
	// finishes the swap.
	oldOpen = false
	if err := old.Close(); err != nil {
		return fmt.Errorf("closing the old index (the next NewIndex finishes the swap): %w", err)
	}
	if err := finishMigration(base, &o); err != nil {
		return fmt.Errorf("swapping the new files in (the next NewIndex finishes it): %w", err)
	}
	chk, err := NewIndex[K, New](base, hooks)
	if err != nil {
		return err
	}
	n := chk.Len()
	if err := chk.Close(); err != nil {
		return err
	}
	if n != kept {
		return corruptf("the new index holds %d keys after the swap, %d were copied", n, kept)
	}
	return nil
}

// migrateCopy copies old into nix through fn, migrateBatch entries per
// commit, and returns the number of entries kept.
func migrateCopy[K Key, Old, New any](old *Index[K, Old], nix *Index[K, New], fn func(K, Old) (New, error)) (int, error) {
	type entry struct {
		k K
		v New
	}
	buf := make([]entry, 0, migrateBatch)
	flush := func() error {
		if len(buf) == 0 {
			return nil
		}
		err := nix.Batch(func(b *Batch[K, New]) error {
			for i := range buf {
				if err := b.Put(buf[i].k, buf[i].v); err != nil {
					return err
				}
			}
			return nil
		})
		clear(buf)
		buf = buf[:0]
		return err
	}
	cur := old.Cursor()
	defer cur.Close()
	seen, kept := 0, 0
	for ok := cur.First(); ok; ok = cur.Next() {
		k := cur.Key()
		ov, err := cur.Value()
		if err != nil {
			return 0, err
		}
		seen++
		nv, err := fn(k, ov)
		if errors.Is(err, ErrSkip) {
			continue
		}
		if err != nil {
			return 0, fmt.Errorf("key %v: %w", k, err)
		}
		buf = append(buf, entry{k, nv})
		kept++
		if len(buf) >= migrateBatch {
			if err := flush(); err != nil {
				return 0, err
			}
		}
	}
	if err := cur.Err(); err != nil {
		return 0, err
	}
	if err := flush(); err != nil {
		return 0, err
	}
	if n := old.Len(); seen != n {
		return 0, corruptf("read %d keys, the old index says %d", seen, n)
	}
	if n := nix.Len(); n != kept {
		return 0, corruptf("the new index holds %d keys, %d were copied", n, kept)
	}
	return kept, nil
}

// ---- the swap ----

func (o *options) hook(op, path string) error {
	if o.fault == nil {
		return nil
	}
	return o.fault(op, path)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// indexExists reports whether there is an index at base: its index file,
// data files (a lost index, rebuilt on open), or a swap to finish.
func indexExists(base string) (bool, error) {
	if exists(base+".index") || exists(base+markerSuffix) {
		return true, nil
	}
	seqs, err := listDataFiles(base)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return len(seqs) > 0, err
}

// removeIndexFiles deletes the files of the index at base, ignoring
// errors (cleanup).
func removeIndexFiles(base string, o *options) {
	removeFile(base+".index", o)
	removeFile(base+".index.tmp", o)
	seqs, _ := listDataFiles(base)
	for _, s := range seqs {
		removeFile(dataPath(base, s), o)
	}
}

// removeFile deletes path when it is there, ignoring errors (cleanup). The
// fault hook sees it, so a test's crash can leave it.
func removeFile(path string, o *options) {
	if exists(path) && o.hook("remove", path) == nil {
		os.Remove(path)
	}
}

// writeMarker writes fname.migrate, naming the new data files, through a
// synced temporary file and a rename. live reports whether the marker is in
// place (then the new files must stay, even on an error).
func writeMarker(base string, seqs []uint32, o *options) (live bool, err error) {
	var b strings.Builder
	b.WriteString(markerMagic + "\ndata")
	for _, s := range seqs {
		b.WriteString(" " + strconv.FormatUint(uint64(s), 10))
	}
	b.WriteString("\n")
	body := b.String()
	content := body + fmt.Sprintf("crc %08x\n", crc32.Checksum([]byte(body), castagnoli))

	path := base + markerSuffix
	tmp := path + ".tmp"
	if err := o.hook("write", tmp); err != nil {
		return false, err
	}
	f, err := os.OpenFile(tmp, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return false, err
	}
	_, err = f.WriteString(content)
	if err == nil {
		if err = o.hook("sync", tmp); err == nil && !o.noSync {
			err = f.Sync()
		}
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = o.hook("rename", path)
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		removeFile(tmp, o)
		return false, err
	}
	return true, syncDir(filepath.Dir(path))
}

// readMarker parses fname.migrate: the sequence numbers of the new data
// files.
func readMarker(f *os.File, path string) ([]uint32, error) {
	b, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	bad := corruptf("%s is damaged, so the swap of a migration cannot go on; nothing was changed", path)
	lines := strings.Split(string(b), "\n")
	if len(lines) != 4 || lines[0] != markerMagic || !strings.HasPrefix(lines[1], "data") || lines[3] != "" {
		return nil, bad
	}
	body := lines[0] + "\n" + lines[1] + "\n"
	if lines[2] != fmt.Sprintf("crc %08x", crc32.Checksum([]byte(body), castagnoli)) {
		return nil, bad
	}
	var seqs []uint32
	for _, w := range strings.Fields(strings.TrimPrefix(lines[1], "data")) {
		n, err := strconv.ParseUint(w, 10, 32)
		if err != nil {
			return nil, bad
		}
		seqs = append(seqs, uint32(n))
	}
	if len(seqs) == 0 {
		return nil, bad
	}
	return seqs, nil
}

// finishMigration swaps the files of a finished Migrate in when
// fname.migrate is there (NewIndex runs it before opening), then removes the
// marker. Every step can run again after a crash: a file already moved is
// skipped.
func finishMigration(base string, o *options) error {
	path := base + markerSuffix
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	err = lockFile(f)
	if errors.Is(err, ErrInUse) {
		err = fmt.Errorf("%w: a migration is swapping its files in", ErrInUse)
	} else if err == nil {
		err = swapIn(f, base, path, o)
		unlockFile(f)
	}
	f.Close()
	if err != nil {
		return err
	}
	if err := o.hook("remove", path); err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return syncDir(filepath.Dir(path))
}

// swapIn moves fname~new_<n>.data and fname~new.index to the old names
// (replacing those), then deletes the old data files the new index does
// not have.
func swapIn(f *os.File, base, path string, o *options) error {
	seqs, err := readMarker(f, path)
	if err != nil {
		return err
	}
	newBase := base + migrateSuffix
	// Every file must be somewhere: not moved yet, or moved.
	for _, s := range seqs {
		if !exists(dataPath(newBase, s)) && !exists(dataPath(base, s)) {
			return corruptf("%s names data file %d, but neither %s nor %s is there; nothing was changed",
				path, s, dataPath(newBase, s), dataPath(base, s))
		}
	}
	if !exists(newBase+".index") && !exists(base+".index") {
		return corruptf("%s is there, but neither %s.index nor %s.index; nothing was changed", path, newBase, base)
	}
	for _, s := range seqs {
		src, dst := dataPath(newBase, s), dataPath(base, s)
		if !exists(src) {
			continue // moved before a crash
		}
		if err := o.hook("rename", dst); err != nil {
			return err
		}
		if err := os.Rename(src, dst); err != nil {
			return err
		}
	}
	if exists(newBase + ".index") {
		if err := o.hook("rename", base+".index"); err != nil {
			return err
		}
		if err := os.Rename(newBase+".index", base+".index"); err != nil {
			return err
		}
	}
	all, err := listDataFiles(base)
	if err != nil {
		return err
	}
	for _, s := range all {
		if slices.Contains(seqs, s) {
			continue
		}
		p := dataPath(base, s)
		if err := o.hook("remove", p); err != nil {
			return err
		}
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return syncDir(filepath.Dir(base))
}

// ---- ByName ----

// ByName is a ready-made fn for Migrate: it copies the fields with the same
// name, going into nested structs, pointers, slices and arrays (unexported
// fields too, like the stored ones). A field only in New is left zero, a
// field only in Old is dropped, and the order of fields does not matter.
// Numbers, bools and strings copy between types of the same kind (a named
// `type Status int32` and int32). A field whose kind changes (int32 and
// int64, string and *string), or an array whose length changes, is an
// error naming it: give Migrate your own fn for that.
//
//	err := san_btree.Migrate(dir, san_btree.ByName[string, *ResourceV1, *Resource])
//
// Old values come from the index as fresh copies, so New may share memory
// with them (a field of the same type is assigned, not copied deeply).
func ByName[K Key, Old, New any](_ K, old Old) (New, error) {
	var n New
	conv, err := byNameConv(reflect.TypeFor[Old](), reflect.TypeFor[New]())
	if err != nil {
		return n, err
	}
	conv(reflect.ValueOf(&n).Elem(), reflect.ValueOf(&old).Elem())
	return n, nil
}

// convFunc copies src into dst; both are addressable.
type convFunc func(dst, src reflect.Value)

type convKey struct{ from, to reflect.Type }

type convEntry struct {
	fn  convFunc
	err error
}

var convCache sync.Map // convKey -> convEntry

func byNameConv(from, to reflect.Type) (convFunc, error) {
	k := convKey{from, to}
	if e, ok := convCache.Load(k); ok {
		e := e.(convEntry)
		return e.fn, e.err
	}
	fn, err := buildConv(from, to, to.String(), nil)
	convCache.Store(k, convEntry{fn, err})
	return fn, err
}

// usable returns v usable with Set (as the target or the value), also when v
// was reached through an unexported field. v is addressable.
func usable(v reflect.Value) reflect.Value {
	if v.CanSet() {
		return v
	}
	return reflect.NewAt(v.Type(), unsafe.Pointer(v.UnsafeAddr())).Elem()
}

func basicKind(k reflect.Kind) bool {
	switch k {
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128, reflect.String:
		return true
	}
	return false
}

// buildConv builds the copy of from into to. path names the place for
// errors; seen lists the pairs being built, so a type that contains itself
// is an error rather than endless.
func buildConv(from, to reflect.Type, path string, seen []convKey) (convFunc, error) {
	if from == to {
		return func(d, s reflect.Value) { usable(d).Set(usable(s)) }, nil
	}
	k := convKey{from, to}
	if slices.Contains(seen, k) {
		return nil, fmt.Errorf("san_btree: ByName: %s leads back to itself", path)
	}
	seen = append(seen, k)
	mismatch := func(why string) error {
		return fmt.Errorf("san_btree: ByName: %s is %s in Old and %s in New%s: give Migrate your own fn for it",
			path, from, to, why)
	}
	if from.Kind() != to.Kind() {
		return nil, mismatch("")
	}
	switch to.Kind() {
	case reflect.Struct:
		type pair struct {
			to, from int
			fn       convFunc
		}
		var ps []pair
		for i := range to.NumField() {
			tf := to.Field(i)
			for j := range from.NumField() {
				ff := from.Field(j)
				if ff.Name != tf.Name {
					continue
				}
				fn, err := buildConv(ff.Type, tf.Type, path+"."+tf.Name, seen)
				if err != nil {
					return nil, err
				}
				ps = append(ps, pair{i, j, fn})
				break
			}
		}
		return func(d, s reflect.Value) {
			for _, p := range ps {
				p.fn(d.Field(p.to), s.Field(p.from))
			}
		}, nil
	case reflect.Pointer:
		fn, err := buildConv(from.Elem(), to.Elem(), path, seen)
		if err != nil {
			return nil, err
		}
		return func(d, s reflect.Value) {
			if s.IsNil() {
				return
			}
			p := reflect.New(to.Elem())
			fn(p.Elem(), s.Elem())
			usable(d).Set(p)
		}, nil
	case reflect.Slice:
		fn, err := buildConv(from.Elem(), to.Elem(), path+"[]", seen)
		if err != nil {
			return nil, err
		}
		return func(d, s reflect.Value) {
			if s.IsNil() {
				return
			}
			m := reflect.MakeSlice(to, s.Len(), s.Len())
			for i := range s.Len() {
				fn(m.Index(i), s.Index(i))
			}
			usable(d).Set(m)
		}, nil
	case reflect.Array:
		if from.Len() != to.Len() {
			return nil, mismatch(" (another length)")
		}
		fn, err := buildConv(from.Elem(), to.Elem(), path+"[]", seen)
		if err != nil {
			return nil, err
		}
		return func(d, s reflect.Value) {
			for i := range s.Len() {
				fn(d.Index(i), s.Index(i))
			}
		}, nil
	}
	if basicKind(to.Kind()) {
		return func(d, s reflect.Value) { usable(d).Set(usable(s).Convert(to)) }, nil
	}
	return nil, mismatch("")
}
