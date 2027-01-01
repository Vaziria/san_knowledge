package san_migration

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
)

var (
	le         = binary.LittleEndian
	castagnoli = crc32.MakeTable(crc32.Castagnoli)
)

// fname.stack: two header copies, then one fixed-size slot per item.
//
//	0     header copy A (128 B)   written by commits with an even seq
//	128   header copy B (128 B)   written by commits with an odd seq
//	256   slot 0 (16 B)           offset u64 | length u32 | crc32 u32
//	272   slot 1 ...
//
// fname.stack_data: a 64-byte header, then the encoded items, each at an
// 8-byte aligned offset, in index order (item i+1 starts after item i).
//
// docs/design.md has the byte layout of every field.
const (
	stackMagic   = "SMSK"
	dataMagic    = "SMSD"
	formatVer    = 1
	headerSize   = 128
	slotsStart   = 2 * headerSize
	slotSize     = 16
	dataStart    = 64
	initialSize  = 64 << 10 // both files start at 64 KB
	stackGrowCap = 64 << 20 // fname.stack doubles until 64 MB, then grows by 64 MB
	dataGrowCap  = 1 << 30  // fname.stack_data doubles until 1 GB, then grows by 1 GB
	maxItem      = 1 << 30  // one encoded item is at most 1 GB
	checkTop     = 8        // items verified when a stack opens
)

func align8(n uint64) uint64 { return (n + 7) &^ 7 }

func slotPos(i int) int { return slotsStart + slotSize*i }

// header is one copy of the fname.stack header: one commit.
type header struct {
	layout    byte
	valueSize uint32
	valueHash uint64
	fileID    uint64 // random, also in the data header: the two files belong together
	seq       uint64 // commit counter: the valid copy with the higher seq wins
	count     uint64 // items on the stack
	durable   uint64 // items 0..durable-1 were synced and not changed since

	// A batch that pops below the committed top and pushes again rewrites
	// slots that the last commit still uses. Those new slots are first
	// written to a redo area (past every live slot) and the header that
	// commits the batch points at it; the slots are copied into place after
	// that header is synced, and the next header clears the redo. An open
	// that finds a redo copies it again (idempotent).
	redoFrom  uint64 // first index the redo slots belong to
	redoAt    uint64 // slot index where the redo copy sits
	redoCount uint32 // slots in the redo; 0 = none
	redoCRC   uint32 // crc32 of the redo slots' bytes
}

func encodeHeader(h *header) []byte { return putHeader(make([]byte, headerSize), h) }

// putHeader fills b (headerSize bytes) with h and returns it.
func putHeader(b []byte, h *header) []byte {
	clear(b)
	copy(b, stackMagic)
	le.PutUint16(b[4:], formatVer)
	b[6] = h.layout
	le.PutUint32(b[8:], h.valueSize)
	le.PutUint32(b[12:], h.redoCount)
	le.PutUint64(b[16:], h.valueHash)
	le.PutUint64(b[24:], h.fileID)
	le.PutUint64(b[32:], h.seq)
	le.PutUint64(b[40:], h.count)
	le.PutUint64(b[48:], h.durable)
	le.PutUint64(b[56:], h.redoFrom)
	le.PutUint64(b[64:], h.redoAt)
	le.PutUint32(b[72:], h.redoCRC)
	le.PutUint32(b[124:], crc32.Checksum(b[:124], castagnoli))
	return b
}

// decodeHeader reads one header copy; ok is false when it is not a valid
// one (wrong magic or version, crc32 fails).
func decodeHeader(b []byte) (h header, ok bool) {
	if len(b) < headerSize || string(b[:4]) != stackMagic || le.Uint16(b[4:]) != formatVer ||
		le.Uint32(b[124:]) != crc32.Checksum(b[:124], castagnoli) {
		return h, false
	}
	h = header{
		layout:    b[6],
		valueSize: le.Uint32(b[8:]),
		redoCount: le.Uint32(b[12:]),
		valueHash: le.Uint64(b[16:]),
		fileID:    le.Uint64(b[24:]),
		seq:       le.Uint64(b[32:]),
		count:     le.Uint64(b[40:]),
		durable:   le.Uint64(b[48:]),
		redoFrom:  le.Uint64(b[56:]),
		redoAt:    le.Uint64(b[64:]),
		redoCRC:   le.Uint32(b[72:]),
	}
	return h, true
}

// headerOff is where the commit with this seq writes its header copy.
func headerOff(seq uint64) int64 { return int64(seq%2) * headerSize }

func encodeDataHeader(fileID uint64) []byte {
	b := make([]byte, dataStart)
	copy(b, dataMagic)
	le.PutUint16(b[4:], formatVer)
	le.PutUint64(b[8:], fileID)
	le.PutUint32(b[60:], crc32.Checksum(b[:60], castagnoli))
	return b
}

func checkDataHeader(m []byte, fileID uint64, path string) error {
	if len(m) < dataStart || string(m[:4]) != dataMagic || le.Uint16(m[4:]) != formatVer ||
		le.Uint32(m[60:]) != crc32.Checksum(m[:60], castagnoli) {
		return fmt.Errorf("%w: %s has a bad header", ErrCorrupt, path)
	}
	if le.Uint64(m[8:]) != fileID {
		return fmt.Errorf("%w: %s belongs to another stack (file id differs)", ErrCorrupt, path)
	}
	return nil
}

// chainSeed is the "previous crc" of item 0: the stack's file id, so an
// item copied in from another stack does not check out.
func chainSeed(fileID uint64) uint32 { return uint32(fileID) ^ uint32(fileID>>32) }

// itemCRC is an item's crc32 (Castagnoli): over the previous item's crc
// (chained), the item's offset and length (the first 12 bytes of its slot)
// and its encoded bytes. The chain means a slot left over from an earlier,
// popped push does not check out on top of items pushed since.
func itemCRC(prev uint32, slot12, data []byte) uint32 {
	c := crc32.Update(prev, castagnoli, slot12)
	return crc32.Update(c, castagnoli, data)
}

// putSlot fills a 16-byte slot and returns its crc.
func putSlot(b []byte, prev uint32, off uint64, data []byte) uint32 {
	le.PutUint64(b, off)
	le.PutUint32(b[8:], uint32(len(data)))
	c := itemCRC(prev, b[:12], data)
	le.PutUint32(b[12:], c)
	return c
}
