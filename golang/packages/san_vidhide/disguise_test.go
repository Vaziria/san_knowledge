package san_vidhide

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"slices"
	"testing"
)

// pngChunk is one PNG chunk: length, type, data, CRC of type and data.
func pngChunk(typ string, data []byte) []byte {
	var b bytes.Buffer
	binary.Write(&b, binary.BigEndian, uint32(len(data)))
	b.WriteString(typ)
	b.Write(data)
	binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(append([]byte(typ), data...)))
	return b.Bytes()
}

// pngWrap puts data after a 1x1 PNG of 70 bytes (signature, IHDR, IDAT,
// IEND), the way hls4's TikTok-CDN segments come.
func pngWrap(data []byte) []byte {
	var b bytes.Buffer
	b.Write(pngSignature)
	b.Write(pngChunk("IHDR", []byte{0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0}))
	b.Write(pngChunk("IDAT", []byte{0x78, 0x9c, 0x63, 0x60, 0, 0, 0, 2, 0, 1, 0xe5, 0x27, 0xde}))
	b.Write(pngChunk("IEND", nil))
	b.Write(data)
	return b.Bytes()
}

// tsPackets is n MPEG-TS packets, each the sync byte and filler.
func tsPackets(n int) []byte {
	b := make([]byte, n*tsPacket)
	for i := range b {
		b[i] = byte(i*13 + 1)
		if i%tsPacket == 0 {
			b[i] = tsSync
		}
	}
	return b
}

func TestUnwrapTS(t *testing.T) {
	ts := tsPackets(6)
	if got := len(pngWrap(nil)); got != 70 {
		t.Fatalf("pngWrap's PNG is %d bytes, not 70 as VidHide's", got)
	}
	// A disguise holding stray 0x47 bytes, also 188 apart once.
	junk := []byte("GIF89a\x01\x00\x01\x00G")
	junk = append(junk, make([]byte, 300)...)
	junk[11+tsPacket] = tsSync
	for _, tc := range []struct {
		name string
		in   []byte
		want []byte
	}{
		{"plain", ts, ts},
		{"png", pngWrap(ts), ts},
		{"png then no TS", pngWrap([]byte("not a stream at all")), nil},
		{"png alone", pngWrap(nil), nil},
		{"cut png", pngWrap(ts)[:40], nil},
		{"other disguise", append(append([]byte(nil), junk...), ts...), ts},
		{"no TS", bytes.Repeat([]byte("x"), 2000), nil},
		{"one packet after junk", append([]byte("junk"), ts[:tsPacket]...), nil},
		{"empty", nil, nil},
	} {
		got := unwrapTS(tc.in)
		if !bytes.Equal(got, tc.want) || (tc.want == nil) != (got == nil) {
			t.Errorf("%s: got %d bytes, want %d", tc.name, len(got), len(tc.want))
		}
	}
}

// Segments disguised as PNG images (hls4 on TikTok's CDN) are saved as
// their MPEG-TS alone, also when one is cut mid-way and asked again with
// Range.
func TestDownloadPNGSegments(t *testing.T) {
	f, c := newFake(t, 4, 3000)
	f.wrap = true
	f.cut[1] = 1200
	d, err := c.Download(context.Background(), sampleCode, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"0", "1", "1@bytes=1200-", "2", "3"}; !slices.Equal(f.requests(), want) {
		t.Errorf("requests = %v, want %v", f.requests(), want)
	}
	checkFile(t, d.Path, f.whole())
	f.checks(t)
}
