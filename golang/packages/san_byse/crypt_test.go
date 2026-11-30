package san_byse

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

// testdata/video.json is the real API answer's shape (2026-11-30) with
// every value replaced, its playback encrypted by Node's crypto (not this
// package's): version "9", so parts 9 and 22 are the key.
func TestDecryptFixture(t *testing.T) {
	b, err := os.ReadFile("testdata/video.json")
	if err != nil {
		t.Fatal(err)
	}
	var v apiVideo
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	if v.Code != "abcd1234efgh" || v.DurationSeconds != 101 || !v.DownloadAllowed || v.Playback == nil || len(v.Playback.KeyParts) != 30 {
		t.Fatalf("fixture = %+v", v)
	}
	if got := keyParts(v.Playback); !slices.Equal(got, []string{v.Playback.KeyParts[8], v.Playback.KeyParts[21]}) {
		t.Errorf("keyParts = %v", got)
	}
	pb, err := decrypt(v.Playback)
	if err != nil {
		t.Fatal(err)
	}
	if len(pb.Sources) != 1 {
		t.Fatalf("sources = %+v", pb.Sources)
	}
	s := pb.Sources[0]
	want := "https://edge9-test-sprintcdn.example.com/hls2/01/00001/abcd1234efgh_x/master.m3u8?t=TOKEN&s=1795985753&e=10800&f=1&srv=1&asn=1&sp=5500&p=0"
	if s.URL != want || s.Label != "1080p" || s.Height != 1080 || s.BitrateKbps != 262 || s.SizeBytes != 3386452 || !s.hls() {
		t.Errorf("source = %+v", s)
	}
	if pb.PosterURL != "https://img-place.com/abcd1234efgh.jpg" || pb.ExpiresAt != "2026-11-29T21:10:53.987255831Z" {
		t.Errorf("payload = %+v", pb)
	}
	if got := expiry(s.URL).UTC().Format("2006-01-02T15:04:05Z"); got != "2026-11-29T23:55:53Z" {
		t.Errorf("expiry = %s", got)
	}
}

// The parts a version picks, as the player's code does.
func TestKeyParts(t *testing.T) {
	parts := make([]string, 30)
	for i := range parts {
		parts[i] = string(rune('A'+i%26)) + string(rune('0'+i/26))
	}
	raw := func(s string) json.RawMessage { return json.RawMessage(s) }
	for _, tc := range []struct {
		version json.RawMessage
		parts   []string
		want    []string
	}{
		{raw(`"1"`), parts, []string{parts[0], parts[29]}},
		{raw(`"9"`), parts, []string{parts[8], parts[21]}},
		{raw(`" 20 "`), parts, []string{parts[19], parts[10]}},
		{raw(`"21"`), parts, parts},          // past 20: every part
		{raw(`"09"`), parts, parts},          // not a key the player knows
		{raw(`9`), parts, parts},             // a number: the player reads strings only
		{nil, parts, parts},                  // none
		{raw(`"9"`), parts[:21], parts[:21]}, // part 22 is not there
		{raw(`"9"`), append(append([]string{}, parts[:8]...), append([]string{""}, parts[9:]...)...), []string{parts[21]}},
	} {
		got := keyParts(&playback{KeyParts: tc.parts, Version: tc.version})
		if !slices.Equal(got, tc.want) {
			t.Errorf("version %s of %d parts: %v, want %v", tc.version, len(tc.parts), got, tc.want)
		}
	}
}

// encrypt (the fake's) and decrypt agree for every version; tampering is
// ErrDecrypt.
func TestDecrypt(t *testing.T) {
	for v := 1; v <= 20; v++ {
		b, _ := json.Marshal(encrypt(sourcesPayload(map[string]any{"url": "https://x.example/a.m3u8"}), v))
		var p playback
		json.Unmarshal(b, &p)
		pb, err := decrypt(&p)
		if err != nil || len(pb.Sources) != 1 || pb.Sources[0].URL != "https://x.example/a.m3u8" {
			t.Fatalf("version %d: %+v, %v", v, pb, err)
		}
	}
	good := func() *playback {
		b, _ := json.Marshal(encrypt(sourcesPayload(), 5))
		var p playback
		json.Unmarshal(b, &p)
		return &p
	}
	for name, tc := range map[string]struct {
		change func(*playback)
		text   string
	}{
		"swapped halves": {func(p *playback) { p.KeyParts[4], p.KeyParts[25] = p.KeyParts[25], p.KeyParts[4] }, "AES-GCM"},
		"wrong version":  {func(p *playback) { p.Version = json.RawMessage(`"6"`) }, "is 48 bytes"},
		"no version":     {func(p *playback) { p.Version = nil }, "bytes"},
		"cut payload":    {func(p *playback) { p.Payload = p.Payload[:len(p.Payload)-4] }, "AES-GCM"},
		"bad base64":     {func(p *playback) { p.IV = "!!" }, "iv is no base64url"},
		"other cipher":   {func(p *playback) { p.Algorithm = "AES-256-CBC" }, "not AES-GCM"},
		"no parts":       {func(p *playback) { p.KeyParts = nil }, "no key_parts"},
	} {
		p := good()
		tc.change(p)
		_, err := decrypt(p)
		if !errors.Is(err, ErrDecrypt) || !strings.Contains(err.Error(), tc.text) {
			t.Errorf("%s: err = %v, want ErrDecrypt with %q", name, err, tc.text)
		}
	}
}

func TestPick(t *testing.T) {
	srcs := []source{
		{Label: "bad", URL: "javascript:x", Height: 4000},
		{Label: "360 mp4", MimeType: "video/mp4", URL: "https://x/a.mp4", Height: 360},
		{Label: "720 hls", MimeType: "application/vnd.apple.mpegurl", URL: "https://x/b.m3u8", Height: 720, BitrateKbps: 100},
		{Label: "720 hls hi", URL: "https://x/c.m3u8?t=1", Height: 720, BitrateKbps: 900},
		{Label: "720 mp4 hi", MimeType: "video/mp4", URL: "https://x/c.mp4", Height: 720, BitrateKbps: 900},
	}
	if s, ok := pick(srcs); !ok || s.Label != "720 hls hi" || !s.hls() {
		t.Errorf("pick = %+v, %v", s, ok)
	}
	if _, ok := pick(srcs[:1]); ok {
		t.Error("a source without an http link was picked")
	}
}
