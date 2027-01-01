# Stack[V]: diagrams

Mermaid diagrams of the stack as built (San's decisions 1-9 and SM1 answers Q1-Q5;
notes in [../DESIGN_NOTES.md](../DESIGN_NOTES.md), byte layout in [design.md](design.md)).
GitHub and most Markdown viewers render them. Keep them in sync with the code: a change
to the file format, Push/Pop order or recovery updates the matching diagram in the same
change.

## 1. Files on disk

```mermaid
flowchart LR
    subgraph IDX["&lt;fname&gt;.stack (header copies + slot table)"]
        direction TB
        HA["Header A @0 (128 B), commits with an even seq<br/>magic SMSK · version · V layout/size/shape hash · file id<br/>seq · count · durable · redo fields · CRC32C"]
        HB["Header B @128 (128 B), commits with an odd seq<br/>same fields · the valid copy with the higher seq wins"]
        S0["slot 0 @256<br/>offset u64 · length u32 · chained CRC u32"]
        S1["slot 1 @272"]
        S2["slot 2 = top"]
        S3["slot 3 (popped, kept until a Push writes over it)"]
        HA --- HB --- S0 --- S1 --- S2 --- S3
    end
    subgraph DAT["&lt;fname&gt;.stack_data (encoded values)"]
        direction TB
        DH["header @0 (64 B)<br/>magic SMSD · version · file id · CRC32C"]
        V0["v0 @64"]
        V1["v1 (next 8-byte boundary)"]
        V2["v2"]
        V3["v3 (popped, overwritten by the next Push)"]
        FREE["free space · grows in chunks + remap"]
        DH --- V0 --- V1 --- V2 --- V3 --- FREE
    end
    S0 -.-> V0
    S1 -.-> V1
    S2 -.-> V2
    S3 -.-> V3
```

Slots are 16 bytes, so slot `i` sits at `256 + 16 × i`: `At(i)` is O(1). An item's CRC is
chained: it covers the previous item's CRC, its own offset + length and its bytes (item 0
chains on a seed from the file id), so a stale popped slot never checks out.

## 2. Push (SyncDurable, the default): two flush rounds

```mermaid
sequenceDiagram
    autonumber
    participant C as Caller
    participant S as Stack
    participant D as .stack_data
    participant X as .stack
    C->>S: Push(v)
    S->>S: encode v
    S->>D: WriteAt bytes at the end of the item below (8-aligned)
    S->>X: WriteAt slot[count] = offset · length · chained CRC
    par flush round 1
        S->>D: sync
    and
        S->>X: sync
    end
    S->>X: WriteAt the header copy the last commit did not use: seq+1, count+1, CRC
    S->>X: sync (flush round 2)
    S-->>C: nil (confirmed: survives a power cut)
```

Readers keep reading while the bytes and slot are written and synced (they sit past the
published top); readers wait only for the moment the new count is published.
With `SyncFast` the same writes happen without the syncs, and the header's `durable`
stays at the last synced count; `Sync()` syncs both files, then writes a header with
`durable = count` and syncs it.

## 3. Pop and Batch

```mermaid
sequenceDiagram
    participant C as Caller
    participant S as Stack
    participant X as .stack
    C->>S: Pop()
    alt empty
        S-->>C: zero, false, nil
    else top item damaged
        S-->>C: zero, false, *CorruptError{Index: top} (nothing popped)
    else
        S->>S: read + check + decode the top value (a copy)
        S->>X: WriteAt the other header copy: seq+1, count-1, CRC
        S->>X: sync (SyncDurable: one flush round)
        S-->>C: v, true, nil
    end
    Note over S: the popped value stays in .stack_data until a Push overwrites it, Compact() cuts both files after the top item
```

`Batch(fn)` runs its pushes and pops in memory, then commits once like a Push (one flush
round for all data + slots, one for the header); an error or panic in `fn` applies nothing.

```mermaid
flowchart TD
    B["Batch commit"] --> Q{"pops below the committed top<br/>AND pushes again?"}
    Q -- no --> P["same as Push: data + slots past the top, sync both,<br/>header (seq+1, new count), sync"]
    Q -- yes --> R1["new bytes after the committed top item's end;<br/>replacing slots go to a redo area at slot max(oldCount, newCount);<br/>slots past the old count in place"]
    R1 --> R2["sync both files"]
    R2 --> R3["header with count + redoFrom/redoAt/redoCount/redoCRC, sync<br/>(the batch is committed here)"]
    R3 --> R4["readers wait: copy the redo slots in place, sync"]
    R4 --> R5["header seq+1 without redo, sync"]
```

The redo path syncs in SyncFast too (4 flush rounds, only for such batches).

## 4. Open and crash recovery

```mermaid
flowchart TD
    A["NewStack(fname, config)"] --> L{"OS lock on .stack free?<br/>(LockFileEx / flock)"}
    L -- no --> EL["ErrLocked"]
    L -- yes --> N{".stack empty or all zero?"}
    N -- yes --> HI{".stack_data holds items?"}
    HI -- yes --> EC0["ErrCorrupt: slot table lost, nothing wiped"]
    HI -- no --> NEW["create .stack_data (header, sync),<br/>then ONE header copy: seq 1 = copy B, sync;<br/>sync the folder (Linux)"] --> OK
    N -- no --> H["read header A and B: magic, version, CRC"]
    H --> HV{"a valid copy?"}
    HV -- no --> EC1["ErrCorrupt (header)"]
    HV -- yes --> PICK["use the valid copy with the higher seq<br/>(bit rot in the newest copy = one op rolled back, Q3)"]
    PICK --> TY{"V layout/size/hash, data header,<br/>file id, slots fit?"}
    TY -- "V changed" --> ETM["ErrTypeMismatch"]
    TY -- "files don't match" --> EC3["ErrCorrupt"]
    TY -- ok --> RD{"redo in the header?"}
    RD -- yes --> RDO["check redoCRC, copy the redo slots in place,<br/>write a header without it"] --> FAST
    RD -- no --> FAST["items durable..count-1 (SyncFast leftovers):<br/>the first that fails its check and all above are dropped,<br/>new header written + synced"]
    FAST --> TOP{"top 8 items check out?"}
    TOP -- no --> EC2["NewStack fails: *CorruptError{Index: i}<br/>(Q2: no repair API yet)"]
    TOP -- yes --> OK["ready · deeper damage shows as<br/>*CorruptError{Index: i} when that item is read"]
```

A torn last push is never seen: its slot and bytes sit past the committed count until the
header that counts them is written, and that happens only after they are synced.

## 5. Reading and concurrency

```mermaid
flowchart LR
    R1["reader goroutines"] -->|"mu.RLock per read"| ST(("Stack"))
    W["one writer at a time<br/>(wmu held for the whole op)"] -->|"mu.Lock only to publish a count,<br/>remap, or copy redo slots"| ST
    ST --> CP["At · Peek · Pop · All · Reverse<br/>decoded COPIES (yours to keep)"]
    ST --> ZC["View(i, fn)<br/>zero-copy from mmap, valid only inside fn"]
    ST --> IT["All / Reverse: one item per step under the read lock,<br/>not a frozen snapshot (Q4); the loop body may Push/Pop"]
    ST --> GR["grow / Compact: unmap, truncate, remap<br/>under mu.Lock (readers wait, never see the old map)"]
```

## 6. API

```mermaid
classDiagram
    class StackConfig {
        +SyncMode Sync
    }
    class SyncMode {
        <<enumeration>>
        SyncDurable = 0 (default)
        SyncFast
    }
    class Stack~V~ {
        +Push(v V) error
        +Pop() (V, bool, error)
        +Peek() (V, bool, error)
        +At(i int) (V, error)
        +View(i int, fn func(*V)) error
        +Len() int
        +All() iter.Seq2[int, V]
        +Reverse() iter.Seq2[int, V]
        +Batch(fn func(*StackBatch~V~) error) error
        +Sync() error
        +Compact() error
        +Close() error
    }
    class StackBatch~V~ {
        +Push(v V) error
        +Pop() (V, bool, error)
        +Peek() (V, bool, error)
        +Len() int
    }
    StackConfig --> SyncMode
    Stack~V~ ..> StackConfig : NewStack(fname, config)
    Stack~V~ ..> StackBatch~V~ : Batch(fn)
```

Errors: `ErrCorrupt` (`*CorruptError{Index}`), `ErrLocked`, `ErrOutOfRange`, plus
`ErrClosed`, `ErrBroken`, `ErrBadValueType`, `ErrTypeMismatch`, `ErrValueTooLarge`,
`ErrBadConfig`.
