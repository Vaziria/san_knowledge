# san_migration: design notes (discussion with San, started 2026-12-31)

Package: `golang/packages/san_migration` (Go, next to san_btree). Status: the Stack is BUILT (2026-12-31, task SM1): see README.md, docs/design.md and docs/acceptances/. Migrations: not started.

PURPOSE (San, 2026-12-31): san_migration is a library for moving DATA from an OLD system to a NEW system (data migration between systems, NOT database schema migrations). The Stack is its first building block.
WHY (San): the data shapes being transferred are complex, and a plain SQL copy (INSERT ... SELECT / dump + load) cannot handle them. The old and new systems have COMPLETELY DIFFERENT schemas.
EXAMPLE (San): seeding an order -> ensure its user -> ensure its stock -> ensure its batch -> then the order can be seeded (dependency chain, handled with the stack: push order, push missing deps on top, pop + seed from the top).
COMPONENTS (San): SeedOperation, Stack, and a plain LOOP (San: "forget worker, we just have loop": no Worker type/abstraction).

## Stack (first component; migrations come later on top of it)
- `san_migration.NewStack[V](fname string, ...)`: a file-backed stack on mmap, like san_btree (San: "we plan to use mmap like san_btree").
- Decision 1 (a): generic typed values `Stack[V any]`, encoded like san_btree's values.
- Decision 2 (a): Pop only moves the top pointer (one header write); popped items stay until the next Push overwrites them; Compact() shrinks the file.
- Decision 3 (a): one process holds the file (file lock like san_btree; second opener gets an error); goroutine-safe inside (one writer, parallel readers).
- Decision 4 (a + config): durable by default (Push synced before it returns; Batch = one sync for many). San wants it configurable via a config struct: `NewStack(fname string, config StackConfig)` with a durable/fast setting (replaces functional options).
- Decision 5 (a): `type SyncMode int` with `SyncDurable` = 0 (default) and `SyncFast`; `StackConfig{Sync SyncMode}`; zero config = durable; more modes can be added later.
- Decision 6 (a): random access `At(i)` (0 = bottom) + `All()` bottom->top + `Reverse()` top->bottom; the file keeps an offset table so At is O(1).
- Decision 7 (a, renamed by San): two files from the base name: `<fname>.stack` (header + fixed-size offset slots) and `<fname>.stack_data` (encoded values), like san_btree's two-file layout.
- Decision 8 (a): CRC32C on every item and on the header; on open, check header + last items; a torn last Push is dropped automatically (never confirmed); damage elsewhere = `ErrCorrupt` with the item index, never wrong data.
- Decision 9 (a): like san_btree: At(i)/Peek() return a decoded copy (yours to keep); `View(i, func(v *V))` = zero-copy inside the callback only.
- Sketch: Push(v) / Pop() (V, bool, error) / Peek() / Len() / All() bottom->top / Close().
- SM1 Q1 (a): keep 2 flush rounds per durable Push (0.91 ms).
- SM1 Q2 (a): damage in the top 8 items = NewStack fails with the index; no repair API yet.
- SM1 Q3 (a): bit rot in the newest header copy silently rolls back one op; accepted and documented.
- SM1 Q4 (a): All()/Reverse() read one item per step (not a snapshot); writers never wait for a loop.
- SM1 Q5 (a): the stack diagrams are updated to match the code.
