# san_migration Stack: file format (version 1)

Two files per stack, named from `fname`: `fname.stack` and
`fname.stack_data`. Little-endian throughout. CRC = CRC-32C (Castagnoli),
Go's `crc32.Checksum(b, crc32.MakeTable(crc32.Castagnoli))`, and
`crc32.Update(prev, table, b)` for the chained item crc.

## fname.stack

```
offset  size  what
0       128   header copy A   (written by commits with an even seq)
128     128   header copy B   (written by commits with an odd seq)
256     16    slot 0
272     16    slot 1
...           slot i at 256 + 16*i
```

The file starts at 64 KB (room for 4080 slots), doubles until 64 MB, then
grows by 64 MB. Bytes past the last slot in use are free (stale slots of
popped items, a finished redo area, zeros).

### Header copy (128 bytes)

```
offset  size  type    field
0       4     bytes   magic "SMSK"
4       2     u16     format version = 1
6       1     u8      V's layout: 1 raw (memory bytes), 2 tagged
7       1     -       0
8       4     u32     V's size (unsafe.Sizeof)
12      4     u32     redoCount: slots in the redo area, 0 = none
16      8     u64     V's shape hash (FNV-64a of the type description)
24      8     u64     file id (random at creation; also in fname.stack_data)
32      8     u64     seq: commit counter (1 at creation)
40      8     u64     count: items on the stack
48      8     u64     durable: items 0..durable-1 are synced and unchanged since
56      8     u64     redoFrom: first index the redo slots belong to
64      8     u64     redoAt: slot index where the redo copy sits
72      4     u32     redoCRC: CRC of the redo slots' bytes (16 * redoCount)
76      48    -       0
124     4     u32     CRC of bytes 0..123
```

A commit with sequence `seq` writes its copy at `(seq % 2) * 128`, so the
last commit's copy is never overwritten by the next commit. On open the
valid copies (magic, version and CRC good) are compared and the higher
`seq` wins. In SyncDurable `durable == count` in every header.

### Slot (16 bytes)

```
offset  size  type  field
0       8     u64   offset of the item's bytes in fname.stack_data (>= 64, multiple of 8)
8       4     u32   length of the item's encoded bytes
12      4     u32   item CRC (chained)
```

Item CRC of item i:

```
prev = (i == 0) ? uint32(fileID) ^ uint32(fileID >> 32) : slot[i-1].crc
crc  = crc32.Update(crc32.Update(prev, castagnoli, slot[i][0:12]), castagnoli, itemBytes)
```

A read of item i checks: slot inside the file, offset >= 64 and 8-aligned,
offset + length inside `fname.stack_data`, and the CRC. Any failure is a
`*CorruptError{Index: i}`.

## fname.stack_data

```
offset  size  what
0       64    header
64      ...   item bytes
```

### Header (64 bytes)

```
offset  size  type   field
0       4     bytes  magic "SMSD"
4       2     u16    format version = 1
6       2     -      0
8       8     u64    file id (must equal the stack header's)
16      44    -      0
60      4     u32    CRC of bytes 0..59
```

### Items

Item 0 starts at 64; item i+1 starts at the next 8-byte boundary after
item i ends (the gap is whatever was there: zeros or old bytes; it is not
covered by any CRC and never read). A batch that pops below the committed
top and pushes again puts its new items after the committed top item's
end, so the committed bytes stay intact until the batch is committed;
offsets still grow with the index. The file starts at 64 KB, doubles
until 1 GB, then grows by 1 GB; `Compact` cuts it at the top item's end
(rounded up to 4 KB, at least 64 KB).

### Item encoding (decision 1, san_btree's value encoding)

- **Raw layout** (V has no strings, pointers or slices): the `unsafe.Sizeof(V)`
  memory bytes of the value.
- **Tagged layout**: each field in struct order as `[type 1 B][value]`:
  - numbers and bools: their memory bytes; type byte = the `reflect.Kind`;
  - string: `[24][length u32][bytes]`;
  - a nested struct or array without strings, pointers or slices:
    `[200][size u32][memory bytes]`;
  - pointer: `[22][0]` nil, or `[22][1]` and the pointee's fields;
  - slice: `[23][length u32]` then the items' fields; nil slice length
    `0xFFFFFFFF`, empty 0; a slice of plain items (e.g. `[]byte`):
    `[23][length u32][length * item size memory bytes]`.

## Commit order

```
Push / Batch (SyncDurable)
  1. WriteAt item bytes -> fname.stack_data   (past the committed top)
  2. WriteAt slots      -> fname.stack        (past the committed top)
  3. sync fname.stack_data, fname.stack       (in parallel)
  4. WriteAt header copy (seq+1, count+n)     (the copy the last commit did not use)
  5. sync fname.stack

Pop (SyncDurable)
  1. WriteAt header copy (seq+1, count-1)
  2. sync fname.stack

Batch that pops below the committed top and pushes (both modes)
  1. WriteAt item bytes (after the committed top item's end)
  2. WriteAt the slots that replace committed ones -> redo area at slot index max(oldCount, newCount)
     WriteAt the slots past the old count in place
  3. sync both
  4. WriteAt header (count, redoFrom, redoAt, redoCount, redoCRC); sync fname.stack
  5. (readers wait) WriteAt the redo slots in place; sync fname.stack
  6. WriteAt header (seq+1, no redo); sync fname.stack

Sync (SyncFast)
  1. sync both files
  2. WriteAt header (seq+1, durable = count); sync fname.stack
```

## Open

1. Lock `fname.stack` (LockFileEx past the end / flock): busy = `ErrLocked`.
2. New (empty, or all zero bytes within 64 KB: a crash during creation):
   create the data file (header, synced), then the first header (seq 1,
   synced), then sync the folder (Linux). If `fname.stack_data` already
   holds items (bigger than 64 KB, or non-zero bytes after its header), the
   slot table was lost: `ErrCorrupt`, nothing is wiped.
3. Pick the header copy; check V's layout/size/hash (`ErrTypeMismatch`),
   the data header and file id, that `count` slots fit the file.
4. A redo in the header: check its CRC, copy it in place, write a header
   without it.
5. Items `durable..count-1`: the first that fails its check and all above
   are dropped (a header with the new count is written and synced).
6. The top 8 items (those not checked in step 5) must check out, else
   `ErrCorrupt` with the index.
