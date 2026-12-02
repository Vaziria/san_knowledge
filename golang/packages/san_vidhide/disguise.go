package san_vidhide

import (
	"bytes"
	"encoding/binary"
)

// pngSignature starts every PNG file.
var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// tsPacket is the size of an MPEG-TS packet; each starts with tsSync.
const (
	tsPacket = 188
	tsSync   = 0x47
)

// tsSearch is how far into a segment unwrapTS looks for its MPEG-TS when the
// bytes before it are no PNG it can read.
const tsSearch = 64 << 10

// unwrapTS takes off what a host put before a segment's MPEG-TS to pass it
// off as another kind of file, and gives the MPEG-TS; nil when there is none.
//
// VidHide's hls4 playlists name their segments on TikTok's ad image CDN
// (p16-ad-site-sign-sg.tiktokcdn.com/...~tplv-...-origin.image, served as
// image/png): each is a 1x1 PNG of 70 bytes (signature, IHDR, IDAT, IEND)
// with the segment's MPEG-TS right after its IEND chunk (2026-12-02).
//
// Bytes that start with the sync byte already (and are no GIF, whose "GIF8"
// starts with it too) are given as they are. A PNG is cut after its IEND
// chunk. Anything else is cut where MPEG-TS packets
// first start, in the first tsSearch bytes: an offset whose next packets
// (up to 5 of them, at least 2), all start with the sync byte, so a stray
// 0x47 in the disguise is not taken for the stream.
func unwrapTS(b []byte) []byte {
	// "GIF8" starts with the sync byte too: a GIF disguise is searched.
	if len(b) > 0 && b[0] == tsSync && !bytes.HasPrefix(b, []byte("GIF8")) {
		return b
	}
	if end, ok := pngEnd(b); ok {
		if end < len(b) && b[end] == tsSync {
			return b[end:]
		}
		return nil
	}
	for i := 0; i < len(b) && i < tsSearch; i++ {
		if b[i] == tsSync && packetsAt(b, i) {
			return b[i:]
		}
	}
	return nil
}

// pngEnd reads b's PNG chunks (length, type, data, CRC) up to IEND: the
// offset right after it, and whether b starts with a whole PNG.
func pngEnd(b []byte) (int, bool) {
	if !bytes.HasPrefix(b, pngSignature) {
		return 0, false
	}
	p := len(pngSignature)
	for p+12 <= len(b) {
		n := int(binary.BigEndian.Uint32(b[p:]))
		if n < 0 || n > len(b)-p-12 {
			return 0, false
		}
		typ := string(b[p+4 : p+8])
		p += 12 + n
		if typ == "IEND" {
			return p, true
		}
	}
	return 0, false
}

// packetsAt says whether MPEG-TS packets start at b[i]: the sync byte at i
// and every tsPacket bytes after it, for up to 5 packets; at least 2 must
// fit in b.
func packetsAt(b []byte, i int) bool {
	fit := (len(b) - i + tsPacket - 1) / tsPacket
	need := min(5, fit)
	if need < 2 {
		return false
	}
	for k := range need {
		if b[i+k*tsPacket] != tsSync {
			return false
		}
	}
	return true
}
