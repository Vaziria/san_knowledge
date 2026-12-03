// Package san_btree is "San Btree+ Mmap": a key-value index on disk. The
// keys live in a B+tree in fname.index and the values in append-only data
// files fname_0.data, fname_1.data, ..., both read through read-only mmap
// (github.com/edsrzf/mmap-go) and written with WriteAt and Sync.
//
//	idx, err := san_btree.NewIndex[string, Keyword]("data/kw")
//	defer idx.Close()
//	err = idx.Put("aplikasi kasir", Keyword{Name: "aplikasi kasir", Interest: 100})
//	v, ok, err := idx.Get("aplikasi kasir")
//	for k, v := range idx.Prefix("aplikasi") { ... }
//
// Keys are numbers or strings, stored as bytes that sort like Go sorts them.
// Values are numbers, bools, strings, fixed arrays, pointers, slices and
// structs of them (V may be a pointer itself): no maps, interfaces,
// channels or funcs, and no type that contains itself through pointers or
// slices (a linked list). Reading a pointer or slice makes new objects;
// nil and empty slices stay apart; aliasing is not kept. A value without
// strings, pointers or slices is stored as its memory bytes, so View hands
// out a pointer into the mapped file. Files made before pointers and
// slices were allowed open unchanged.
//
// The files stay tied to V: a changed struct opens with ErrTypeMismatch.
// Migrate copies an index into a new V once (ByName copies the fields by
// name), swapping the new files in crash-safely.
//
// Every write is copy-on-write and ends in a commit (records synced, new
// nodes synced, then one of two metas written and synced), so a crash leaves
// the last commit or the one before. Many goroutines may read while one
// writes; one process opens an index at a time.
//
// The README next to this file has the whole design.
package san_btree
