package san_lulustream

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"

	"github.com/wargasipil/san_remote/hls"
)

// The shared parser's hls.ParseMedia gives the segments' links and the
// first #EXT-X-KEY's METHOD only, not which key and IV each segment has nor
// the media sequence its IV comes from, so a media playlist is read here,
// with hls.Lines, hls.Attrs and hls.Resolve.

// key is an #EXT-X-KEY that applies to segments: METHOD, its URI resolved,
// and its IV when the tag gives one (nil: the segment's media sequence
// number is the IV, RFC 8216 section 5.2).
type key struct {
	method, uri string
	iv          []byte
}

// segment is one media segment, or the init segment (#EXT-X-MAP).
type segment struct {
	uri      string
	duration float64
	// seq is its media sequence number: #EXT-X-MEDIA-SEQUENCE plus its
	// place in the playlist.
	seq int64
	// key decrypts it; nil for a segment that is not encrypted.
	key *key
}

// media is a media playlist as a download needs it.
type media struct {
	segments []segment
	// init is the init segment of a fragmented-MP4 stream (#EXT-X-MAP).
	init *segment
	// duration is the sum of the segments' #EXTINF, in seconds, to the
	// millisecond.
	duration float64
	ended    bool
	// encryption is the first METHOD other than NONE ("AES-128"), "" for
	// a stream that is not encrypted.
	encryption string
	// byteRange is set when the playlist cuts segments out of a file
	// (#EXT-X-BYTERANGE), which is not read.
	byteRange bool
}

// parseMedia reads a media playlist; base is its own link.
func parseMedia(base, text string) media {
	var m media
	var cur *key
	var seq int64
	var dur float64
	for _, l := range hls.Lines(text) {
		switch {
		case strings.HasPrefix(l, "#EXT-X-MEDIA-SEQUENCE:"):
			if n, err := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(l, "#EXT-X-MEDIA-SEQUENCE:")), 10, 64); err == nil && n >= 0 && len(m.segments) == 0 {
				seq = n
			}
		case strings.HasPrefix(l, "#EXTINF:"):
			d, _, _ := strings.Cut(strings.TrimPrefix(l, "#EXTINF:"), ",")
			dur = 0
			if f, err := strconv.ParseFloat(strings.TrimSpace(d), 64); err == nil && f > 0 {
				dur = f
			}
		case l == "#EXT-X-ENDLIST":
			m.ended = true
		case strings.HasPrefix(l, "#EXT-X-BYTERANGE:"):
			m.byteRange = true
		case strings.HasPrefix(l, "#EXT-X-KEY:"):
			a := hls.Attrs(strings.TrimPrefix(l, "#EXT-X-KEY:"))
			method := strings.ToUpper(strings.TrimSpace(a["METHOD"]))
			if method == "" || method == "NONE" {
				cur = nil
				continue
			}
			k := &key{method: method, uri: hls.Resolve(base, a["URI"])}
			if a["URI"] == "" {
				k.uri = ""
			}
			if iv, ok := parseIV(a["IV"]); ok {
				k.iv = iv
			} else if a["IV"] != "" {
				k.method = method + " (IV " + a["IV"] + " is no 128-bit hex number)"
			}
			cur = k
			if m.encryption == "" {
				m.encryption = method
			}
		case strings.HasPrefix(l, "#EXT-X-MAP:"):
			a := hls.Attrs(strings.TrimPrefix(l, "#EXT-X-MAP:"))
			m.init = &segment{uri: hls.Resolve(base, a["URI"]), seq: -1, key: cur}
			if _, ok := a["BYTERANGE"]; ok {
				m.byteRange = true
			}
		case strings.HasPrefix(l, "#"):
		default:
			m.segments = append(m.segments, segment{uri: hls.Resolve(base, l), duration: dur, seq: seq, key: cur})
			m.duration += dur
			seq++
			dur = 0
		}
	}
	// To the millisecond: the sum of 10.067 + 16.000 + ... is no
	// 101.10000000000001.
	m.duration = math.Round(m.duration*1000) / 1000
	return m
}

// parseIV reads an IV attribute: 0x and up to 32 hex digits, a 128-bit
// number (big-endian, zeros in front).
func parseIV(s string) ([]byte, bool) {
	h, ok := strings.CutPrefix(strings.TrimSpace(s), "0x")
	if !ok {
		h, ok = strings.CutPrefix(strings.TrimSpace(s), "0X")
	}
	if !ok || h == "" || len(h) > 32 {
		return nil, false
	}
	h = strings.Repeat("0", 32-len(h)) + h
	b, err := hex.DecodeString(h)
	if err != nil {
		return nil, false
	}
	return b, true
}

// ivOf is the IV that decrypts s: its key's IV, else its media sequence
// number as a 16-byte big-endian number.
func ivOf(s segment) []byte {
	if s.key != nil && s.key.iv != nil {
		return s.key.iv
	}
	iv := make([]byte, aes.BlockSize)
	binary.BigEndian.PutUint64(iv[8:], uint64(max(s.seq, 0)))
	return iv
}

// decrypt undoes AES-128 CBC with PKCS#7 padding, as HLS's METHOD=AES-128
// encrypts each segment whole.
func decrypt(data, keyBytes, iv []byte) ([]byte, error) {
	if len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("%d bytes are no whole number of 16-byte blocks", len(data))
	}
	block, err := aes.NewCipher(keyBytes)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, data)
	pad := int(out[len(out)-1])
	if pad == 0 || pad > aes.BlockSize || pad > len(out) {
		return nil, fmt.Errorf("bad padding (last byte %d)", pad)
	}
	for _, b := range out[len(out)-pad:] {
		if int(b) != pad {
			return nil, fmt.Errorf("bad padding (%d bytes of %d expected)", pad, pad)
		}
	}
	return out[:len(out)-pad], nil
}

// all is what a download saves of m, in order: the init segment
// (fragmented MP4), then every media segment.
func (m media) all() []segment {
	if m.init != nil {
		return append([]segment{*m.init}, m.segments...)
	}
	return m.segments
}

// identity names a stream's segments and how they decrypt: a hash of each
// one's link path (no host or query: the token and the server may change
// between reads; the files do not), media sequence number, key method,
// key path and IV.
func identity(segs []segment) string {
	h := sha256.New()
	bare := func(s string) string {
		if u, err := url.Parse(s); err == nil {
			return u.EscapedPath()
		}
		return s
	}
	for _, s := range segs {
		k := ""
		if s.key != nil {
			k = s.key.method + " " + bare(s.key.uri) + " " + hex.EncodeToString(s.key.iv)
		}
		fmt.Fprintf(h, "%s %d %s\n", bare(s.uri), s.seq, k)
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}
