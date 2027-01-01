# san_migration: Stack[V], a file-backed mmap stack

`san_migration` is a library for moving DATA from an old system to a new
system whose schema is completely different (data migration between
systems, not database schema migrations): shapes a plain SQL copy cannot
handle, seeded through dependency chains (an order needs its user, its
stock, its batch first). The Stack is its first building block, a general
durable stack of typed values on disk, read through mmap like san_btree:
push the order, push its missing dependencies on top, pop and seed from the
top. The seed operations and workers come later on top of it.

Diagrams (mermaid): [docs/stack-diagrams.md](docs/stack-diagrams.md); a
one-page overview: [stack_design_1.png](stack_design_1.png)
([html](stack_design_1.html)).

Status: built 2026-12-31 to San's design (decisions below, all his picks).
Tests, acceptance table and benchmarks below.

Module: `github.com/wargasipil/san_migration` (Go 1.26). Dependencies:
`github.com/edsrzf/mmap-go` (the mapping, as in san_btree) and
`golang.org/x/sys` (file lock, data-only sync). `go.etcd.io/bbolt` only in
the benchmarks. san_btree is not imported (its helpers are unexported):
`value.go`, `lock_*.go` and `sync_*.go` are copies, each says so at the top.

## Use

```go
import "github.com/wargasipil/san_migration"

type Task struct {
	Kind  string   // "order", "user", "stock", "batch"
	OldID int64    // the record's id in the old system
	Needs []string // dependencies still to check
}

s, err := san_migration.NewStack[Task]("data/seed", san_migration.StackConfig{})
if err != nil {
	return err
}
defer s.Close()

err = s.Push(Task{Kind: "order", OldID: 1042})
top, ok, err := s.Peek()         // ok false: empty
// the order's user is missing in the new system: push it on top, all at once
err = s.Batch(func(b *san_migration.StackBatch[Task]) error {
	b.Push(Task{Kind: "user", OldID: 77})
	return nil                   // an error (or a panic) applies nothing
})
v, err := s.At(0)                // the bottom item (the order), a copy
for i, v := range s.Reverse() {  // top -> bottom
	fmt.Println(i, v.Kind, v.OldID)
}
top, ok, err = s.Pop()           // seed the user, then the order
```

## API

```go
type SyncMode int
const (
	SyncDurable SyncMode = iota // zero value = default: Push/Pop on disk when they return
	SyncFast                    // OS writes later; call Sync()
)
type StackConfig struct{ Sync SyncMode }

func NewStack[V any](fname string, config StackConfig) (*Stack[V], error)
func (s *Stack[V]) Push(v V) error
func (s *Stack[V]) Pop() (V, bool, error)            // false = empty
func (s *Stack[V]) Peek() (V, bool, error)
func (s *Stack[V]) At(i int) (V, error)              // 0 = bottom, decoded copy
func (s *Stack[V]) View(i int, fn func(v *V)) error  // zero-copy, valid only inside fn
func (s *Stack[V]) Len() int
func (s *Stack[V]) All() iter.Seq2[int, V]           // bottom -> top
func (s *Stack[V]) Reverse() iter.Seq2[int, V]       // top -> bottom
func (s *Stack[V]) Batch(fn func(b *StackBatch[V]) error) error
func (s *Stack[V]) Sync() error
func (s *Stack[V]) Compact() error                   // shrink both files after pops
func (s *Stack[V]) Close() error

// Inside Batch (the stack as the batch has it so far):
func (b *StackBatch[V]) Push(v V) error
func (b *StackBatch[V]) Pop() (V, bool, error)
func (b *StackBatch[V]) Peek() (V, bool, error)
func (b *StackBatch[V]) Len() int

var ErrCorrupt, ErrLocked, ErrOutOfRange error
type CorruptError struct{ Index int; Path, Reason string } // errors.Is(err, ErrCorrupt)
// Also: ErrClosed, ErrBroken, ErrBadValueType, ErrTypeMismatch,
// ErrValueTooLarge, ErrBadConfig.
```

- `NewStack` creates `fname.stack`, `fname.stack_data` and the folder
  when missing, else opens them. The sync mode is not stored in the
  files: open with either.
- A damaged item is a `*CorruptError` with its `Index` (`errors.As`),
  which also matches `ErrCorrupt` (`errors.Is`). Damaged headers and data
  files are `ErrCorrupt` wrapped with the path.
- `ErrLocked`: another process (or another `NewStack` in this one) holds
  the files. `ErrTypeMismatch`: the files were made with another `V`.
  `ErrBroken`: a commit failed after its header write began (disk full,
  I/O error); the stack refuses writes, reads go on, and reopening
  recovers. `ErrClosed` after `Close` (and on a `StackBatch` used after its
  `Batch` returned).
- Iterators have no error result: a damaged item panics with its
  `*CorruptError` (like san_btree).
- `View`'s `fn` and `Batch`'s `fn` run under the stack's locks: `View`'s
  must not call the stack at all, `Batch`'s must not call its write
  methods (use `b`), or they wait forever.

## Decisions (San, 2026-12-31)

1. **Generic typed `V`, encoded like san_btree's values** (same code,
   same rules and limits, see Limits). A `V` without strings, pointers or
   slices is stored as its memory bytes ("raw", `View` points straight into
   the mapping); otherwise every field is `[type byte][value]` ("tagged").
   The header keeps V's layout, size and a hash of its shape (field names,
   kinds, sizes, offsets): opening with a changed `V` is `ErrTypeMismatch`,
   not garbage.
2. **Pop only moves the top pointer**: one header write (and sync). The
   popped item's slot and bytes stay until the next Push at that index
   writes over them. `Compact()` cuts both files after the top item.
3. **One process holds the files** (exclusive OS lock: `LockFileEx` on a
   byte far past the end on Windows, `flock` elsewhere); a second opener
   gets `ErrLocked`. Inside, one writer at a time and parallel readers. A
   Push writes past the published top, where no reader looks, so reads go
   on during its writes and syncs; readers wait only while a file is
   remapped (growth, Compact), a new count is published, or a batch's redo
   slots are copied into place.
   Iterators are not a frozen snapshot: `All` covers indices
   `0..Len()-1` as they were when the loop started; each item is read
   (under the read lock, not held while your loop body runs, so the body
   may Push/Pop) when its step comes. If pops take the stack below the next
   index the loop ends there; an index popped and pushed again before the
   loop reaches it yields the new item; pushes past the start length are
   not yielded. `Reverse` starts at the top of the moment and, after pops,
   goes on from the new top. Every item yielded is whole and at its index
   (STACK-16 checks this under `-race`).
4. / 5. **Durability**: `SyncDurable` (zero value) syncs before
   Push/Pop/Batch return: data then header, ordered so a power loss leaves
   the last commit (see Durability). `SyncFast` does no sync per op;
   `Sync()` makes everything durable; `Close()` syncs. `Batch` is one
   commit (one flush round for all its data, one for its header) whatever
   its size.
6. **At(i) is O(1)**: slot `i` sits at `256 + 16*i` in `fname.stack`.
7. **Two files**: `fname.stack` (header + fixed-size slots: offset,
   length, crc) and `fname.stack_data` (encoded values, written at the end
   of the item below, so a Push after pops writes over popped bytes).
8. **CRC32C (Castagnoli)** on every item (chained, see File format) and on
   each of the two header copies; magic and format version in both files'
   headers. On open: the header (the valid copy with the higher seq), the
   value type, the data file's header and file id, then the top items: a
   torn last push (never confirmed) is dropped, damage elsewhere is
   `ErrCorrupt` with the index, never wrong data (see Crash safety).
9. **Copies from At/Peek/Pop/iterators** (strings, slices, pointed-to
   objects all new memory); zero copy only in `View`.

San's answers after the build (SM1, 2027-01-01, all option a):

- Q1: a durable Push stays at two flush rounds (0.91 ms, see Durability).
- Q2: damage in the top 8 items makes `NewStack` fail with the index; no
  repair API yet.
- Q3: bit rot in the newest header copy rolls back one operation (it looks
  the same as a torn header write); accepted (see Crash safety).
- Q4: `All`/`Reverse` read one item per step, not a frozen snapshot
  (decision 3 above); writers never wait for a loop.
- Q5: [docs/stack-diagrams.md](docs/stack-diagrams.md) and
  `stack_design_1.html/.png` match the code.

Growth: both files start at 64 KB. `fname.stack` doubles until 64 MB, then
grows 64 MB at a time; `fname.stack_data` doubles until 1 GB, then 1 GB at
a time. Growing unmaps, truncates and maps again under the exclusive lock
(Windows cannot resize a mapped file), so no reader is inside the old
mapping (as san_btree does).

## File format

Little-endian. Byte layout of every field: [docs/design.md](docs/design.md).

```
fname.stack
  0      header copy A (128 B)   commits with an even seq
  128    header copy B (128 B)   commits with an odd seq
  256    slot 0  (16 B)          offset u64 | length u32 | crc32c u32
  272    slot 1 ...

fname.stack_data
  0      header (64 B)           "SMSD", version, file id, crc32c
  64     item 0 bytes, then item 1 at the next 8-byte boundary, ...
```

A header copy holds: magic `SMSK`, format version 1, V's layout, size and
shape hash, a random file id (also in the data file's header, so the two
files are a pair), `seq` (commit counter), `count`, `durable` (items
synced and unchanged since), the redo fields (below) and its crc32c.

An item's crc32c is **chained**: it covers the previous item's crc, the
item's offset and length, and its bytes (`item 0` chains on a seed from the
file id). So a slot left from an earlier, popped push does not check out
on top of items pushed since, and an item copied in from another stack
does not either. Items start on 8-byte boundaries so a raw `*V` into the
mapping is aligned.

## Durability

Writes go through `WriteAt` and the file's sync (never through the
mapping, which is read-only), so the order of syncs is the order on disk.

**Push (SyncDurable)**: write the item's bytes into `fname.stack_data` and
its slot into `fname.stack`, both past the committed top → sync both files
(at the same time, one goroutine each: one flush round) → write the header
copy the last commit did not use (`count + 1`) → sync `fname.stack`. Two
flush rounds per push, like san_btree and bbolt. **Pop**: header write +
sync (one round). **Batch**: the same as Push for all its items at once.

**A batch that pops below the committed top and pushes again** rewrites
slots the last commit still uses. Those slots first go to a redo area past
every live slot; the header that commits the batch points at it (`redoFrom,
redoAt, redoCount, redoCRC`); after that header is synced the slots are
copied into place (readers wait) and synced, and the next header (also
synced) drops the redo. An open that finds a redo copies it again
(idempotent). This path syncs in SyncFast too. 4 flush rounds, only for
such batches.

A sync is a data-only flush, as in san_btree: `fdatasync` on Linux,
`NtFlushBuffersFileEx(FLUSH_FLAGS_FILE_DATA_SYNC_ONLY)` on Windows 10+ NTFS
(falls back to `FlushFileBuffers` where unsupported), `fsync` elsewhere; a
file created or resized since its last sync gets a full flush once.

**SyncFast**: the same writes, no syncs, and the header's `durable` stays
at the last synced count (lowered by pops). A process crash loses nothing
(the OS has every write). A power loss may lose what was written since
the last `Sync`/`Close`: on open, items from `durable` up are checked and
the first one that does not check out is dropped with everything above it
(a state the stack really had, thanks to the chained crc); if the power
loss lost writes that changed items below `durable` (pops then pushes over
synced items without a Sync between), open says `ErrCorrupt`, never
wrong data. Call `Sync()` at the points that matter.

## Crash safety

- Nothing on disk points at a new item before it is synced: its slot and
  bytes are past the committed top until the header that counts it is
  written, and that header is written only after they are synced. A crash
  anywhere before leaves the last commit (the torn last push is never
  seen); a torn header write fails its crc32c and the other copy (the last
  commit) wins.
- A damaged copy of the header: the older one costs nothing; the newer one
  falls back to the commit before (this is what a torn header write looks
  like; real bit rot in the newest copy therefore rolls back one
  operation). The next commit rewrites the damaged copy. Both damaged:
  `ErrCorrupt`.
- Every read checks the item's chained crc32c and that its slot points
  inside the data file; a mismatch is a `*CorruptError` with the index on
  every read path (At, View, Peek, Pop, Batch's Pop/Peek, iterators). A
  damaged top item is not popped. Open checks the top 8 items and refuses
  with the index if one is damaged; deeper damage shows when it is read.
- A missing (or empty) `fname.stack` next to a `fname.stack_data` that
  holds items is `ErrCorrupt`, not a new stack: the items are not wiped.
  An all-zero `fname.stack` with an empty data file (a crash while the
  files were created) opens as a new stack.
- Tested three ways (all in the acceptance table): a helper process killed
  at random moments while it pushes, pops and runs redo batches (STACK-10
  SyncDurable, STACK-12 SyncFast); every write/sync/resize step of each
  operation failed in turn, also as a torn write, then the files opened as
  a process crash leaves them and as a power loss could (each write since
  its file's last sync kept, lost or torn at random): exactly the state
  before or after, and writable again (STACK-11, 261 power-loss trials
  per run); and bytes flipped in items, slots, headers (STACK-13/14).

## Acceptance

`docs/acceptances/stack.md` (rows STACK-1 to STACK-21, one per behaviour
above) and `docs/acceptances/index.md` (totals). Statuses are written only
by the runner:

```
go run ./cmd/acceptance              # go test -json -race -count=1 ./..., rewrites both files
go run ./cmd/acceptance -race=false
```

Last run (Windows 11, go1.26.0, `-race`): **21 rows, 21 verified**.

## Benchmarks

`go test -run '^$' -bench . -benchmem -benchtime 2s` on San's PC (AMD Ryzen
7 5700U, NVMe SSD, Windows 11, go1.26.0), V = `struct{A, B int64; C
float64}` (raw layout), 100,000 items for the reads, real syncs on both
sides. The reference is a simple bbolt stack (one bucket, key = big-endian
index; Pop = cursor Last + Delete).

| Operation | san_migration | allocs | bbolt | allocs |
|---|---|---|---|---|
| Push, durable (one commit each) | 913 µs | 10 | 1,164 µs | 67 |
| Push, SyncFast / bbolt NoSync | 10.9 µs | 0 | 54.0 µs | 93 |
| Batch of 1000 pushes (one commit) | 1,332 µs (1.3 µs/item) | 40 | 2,492 µs | 6,227 |
| Pop, durable | 404 µs | 2 | 1,198 µs | 127 |
| Pop, SyncFast | 3.3 µs | 0 | n/a | |
| At, random (copy) | 99 ns | 0 | 1,576 ns (Get in a View tx) | 20 |
| View, random (zero copy) | 104 ns | 0 | n/a | |
| All, per item | 38 ns | 0 | 21 ns (cursor) | 0 |

- Durable ops are bound by the flushes: a Push is two flush rounds, a Pop
  one (bbolt: two per commit either way).
- A SyncFast Push is three `WriteAt` calls (data, slot, header; about
  3.5 µs each on Windows); a Pop one.
- At/All take the read lock and check the item's crc32c on every read;
  bbolt's cursor walk does neither, hence faster per item.

## Limits

- `V`: numbers, bools, strings, fixed arrays, pointers, slices and structs
  of them, nested as deep as needed; `V` may itself be a pointer or a
  string. No maps, interfaces, channels, funcs, `uintptr`,
  `unsafe.Pointer` (`ErrBadValueType`, naming the place), and no type that
  contains itself through pointers or slices (a linked list). Unexported
  fields are stored too. Aliasing is not kept (two pointers to one object
  come back as two copies); slices come back with cap = len; nil and empty
  slices stay apart.
- A string or slice is at most 4 GB (uint32 length); one encoded item is
  at most 1 GB (`ErrValueTooLarge`). Items are indexed by `int`; slots use
  64-bit offsets.
- The files are tied to `V`'s shape (field names, kinds, sizes, offsets;
  not type names): changing `V` means converting the files (no tool for
  that yet).
- One process at a time; on a network drive the OS lock and the data-only
  flush may not work (the flush falls back to `FlushFileBuffers`).
- `Compact` only cuts the tail after the top item: items never move, so a
  hole left by a redo batch (the old bytes of the items it replaced) stays
  until pops go below it.
- Iterators are per-step reads, not a snapshot (decision 3 above).
- Tested on Windows 11 only. Linux-specific code (`lock_unix.go`: flock,
  `sync_linux.go`: fdatasync, `syncDir` after creating the files) builds
  and vets (`GOOS=linux go vet ./...`, `go test -c`) but has not run yet;
  CI on Linux should run `go run ./cmd/acceptance`.
