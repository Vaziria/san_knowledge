// Package san_migration moves DATA from an old system to a new system
// with a different schema (data migration between systems, not database
// schema migrations). Its first building block is Stack[V], a durable
// file-backed stack on mmap (like san_btree): push a record, push its
// missing dependencies on top, pop and seed from the top.
//
//	s, err := san_migration.NewStack[Task]("data/seed", san_migration.StackConfig{})
//	defer s.Close()
//	err = s.Push(Task{Kind: "order", OldID: 1042})
//	top, ok, err := s.Pop()
//	for i, v := range s.All() { ... } // bottom -> top
//
// Two files: fname.stack (two header copies, then one 16-byte slot per
// item: offset, length, crc32) and fname.stack_data (the encoded items).
// At(i) is O(1) through the slot table. V is encoded like san_btree's
// values. Every item carries a chained crc32C and the header has two
// copies, so a crash leaves the last commit and damage is ErrCorrupt
// (with the item index), never wrong data.
//
// The README next to this file has the whole design; docs/design.md has
// the byte layout.
package san_migration
