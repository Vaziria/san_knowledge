package san_lulustream

import (
	"bytes"
	"crypto/rand"
	"errors"
	"testing"
)

// The real media playlist's form (2026-11-30): the key before the media
// sequence, no IV, a token on every link.
const realMedia = `#EXTM3U
#EXT-X-TARGETDURATION:16
#EXT-X-ALLOW-CACHE:YES
#EXT-X-PLAYLIST-TYPE:VOD
#EXT-X-KEY:METHOD=AES-128,URI="https://cdn.example/hls2/02/04835/x_h/encryption.key?t=T&s=1"
#EXT-X-VERSION:3
#EXT-X-MEDIA-SEQUENCE:1
#EXTINF:10.067,
https://cdn.example/hls2/02/04835/x_h/seg-1-v1-a1.ts?t=T&s=1
#EXTINF:16.000,
seg-2-v1-a1.ts?t=T&s=1
#EXT-X-KEY:METHOD=AES-128,URI="k2.key",IV=0x0000000000000000000000000000ABCD
#EXTINF:6.000,
seg-3-v1-a1.ts?t=T&s=1
#EXT-X-KEY:METHOD=NONE
#EXTINF:7.000,
seg-4-v1-a1.ts?t=T&s=1
#EXT-X-ENDLIST
`

func TestParseMedia(t *testing.T) {
	m := parseMedia("https://cdn.example/hls2/02/04835/x_h/index-v1-a1.m3u8?t=T&s=1", realMedia)
	if len(m.segments) != 4 || m.duration != 39.067 || !m.ended || m.encryption != "AES-128" || m.init != nil || m.byteRange {
		t.Fatalf("media = %+v", m)
	}
	s := m.segments
	if s[1].uri != "https://cdn.example/hls2/02/04835/x_h/seg-2-v1-a1.ts?t=T&s=1" || s[0].seq != 1 || s[3].seq != 4 || s[2].duration != 6 {
		t.Errorf("segments = %+v", s)
	}
	if s[0].key == nil || s[0].key != s[1].key || s[0].key.uri != "https://cdn.example/hls2/02/04835/x_h/encryption.key?t=T&s=1" || s[0].key.iv != nil {
		t.Errorf("key 1 = %+v", s[0].key)
	}
	if k := s[2].key; k == nil || k.uri != "https://cdn.example/hls2/02/04835/x_h/k2.key" || !bytes.Equal(k.iv, append(make([]byte, 14), 0xab, 0xcd)) {
		t.Errorf("key 2 = %+v", s[2].key)
	}
	if s[3].key != nil {
		t.Errorf("METHOD=NONE: key = %+v", s[3].key)
	}
	if !bytes.Equal(ivOf(s[1]), seqIV(2)) || !bytes.Equal(ivOf(s[2]), s[2].key.iv) {
		t.Errorf("ivOf = %x, %x", ivOf(s[1]), ivOf(s[2]))
	}
	// The identity keeps neither the token nor the host.
	other := parseMedia("https://cdn2.example/hls2/02/04835/x_h/index-v1-a1.m3u8?t=U&s=2",
		bytes.NewBuffer(bytes.ReplaceAll([]byte(realMedia), []byte("https://cdn.example"), []byte("https://cdn2.example"))).String())
	if identity(other.segments) != identity(m.segments) {
		t.Error("the identity changed with the host or token")
	}
	shifted := parseMedia("https://cdn.example/x_h/i.m3u8", bytes.NewBuffer(bytes.Replace([]byte(realMedia), []byte("SEQUENCE:1"), []byte("SEQUENCE:2"), 1)).String())
	if identity(shifted.segments) == identity(m.segments) {
		t.Error("the identity did not change with the media sequence")
	}
}

func TestParseIV(t *testing.T) {
	for in, ok := range map[string]bool{"0x1": true, "0X00000000000000000000000000000001": true, "1": false, "0x": false, "0xZZ": false,
		"0x000000000000000000000000000000001": false} {
		iv, got := parseIV(in)
		if got != ok || (ok && (len(iv) != 16 || iv[15] != 1)) {
			t.Errorf("parseIV(%q) = %x, %v", in, iv, got)
		}
	}
}

// decrypt undoes encrypt for every length around the block size, and
// refuses a wrong key (bad padding) or a cut ciphertext.
func TestDecrypt(t *testing.T) {
	key, iv := testKeys[0], seqIV(7)
	for n := range 70 {
		plain := make([]byte, n)
		rand.Read(plain)
		got, err := decrypt(encrypt(plain, key, iv), key, iv)
		if err != nil || !bytes.Equal(got, plain) {
			t.Fatalf("%d bytes: %x, %v", n, got, err)
		}
	}
	plain := segData(1, 3000)
	enc := encrypt(plain, key, iv)
	if bytes.Equal(enc[:16], plain[:16]) || len(enc) != 3008 {
		t.Fatal("not encrypted")
	}
	if _, err := decrypt(enc[:len(enc)-3], key, iv); err == nil {
		t.Error("a cut ciphertext decrypted")
	}
	if got, err := decrypt(enc, testKeys[1], iv); err == nil && bytes.Equal(got, plain) {
		t.Error("the wrong key decrypted")
	}
	// The wrong IV spoils only the first block.
	got, err := decrypt(enc, key, seqIV(8))
	if err != nil || bytes.Equal(got[:16], plain[:16]) || !bytes.Equal(got[16:], plain[16:]) {
		t.Errorf("wrong IV: %v", err)
	}
}

// Unsupported encryptions are ErrNoVideo before anything is fetched.
func TestStreamRefuses(t *testing.T) {
	for name, text := range map[string]string{
		"sample-aes": "#EXTM3U\n#EXT-X-KEY:METHOD=SAMPLE-AES,URI=\"k\"\n#EXTINF:1,\na.ts\n#EXT-X-ENDLIST\n",
		"no uri":     "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128\n#EXTINF:1,\na.ts\n#EXT-X-ENDLIST\n",
		"bad iv":     "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"k\",IV=12\n#EXTINF:1,\na.ts\n#EXT-X-ENDLIST\n",
		"init no iv": "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"k\"\n#EXT-X-MAP:URI=\"i.mp4\"\n#EXTINF:1,\na.m4s\n#EXT-X-ENDLIST\n",
		"byterange":  "#EXTM3U\n#EXTINF:1,\n#EXT-X-BYTERANGE:100@0\na.ts\n#EXT-X-ENDLIST\n",
		"empty":      "#EXTM3U\n#EXT-X-ENDLIST\n",
	} {
		_, err := checkStream(&stream{url: "https://x.example/i.m3u8", media: parseMedia("https://x.example/i.m3u8", text)})
		if !errors.Is(err, ErrNoVideo) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
