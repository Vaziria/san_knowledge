package san_filemoon

import (
	"errors"
	"strings"
	"testing"
)

func TestParseLink(t *testing.T) {
	for _, tc := range []struct {
		in, code, origin string
		err              error
	}{
		{"https://filemoon.org/b5OzdoZW3B8L/embed", sampleCode, "", nil},
		{"  https://filemoon.org/en/b5OzdoZW3B8L/embed  ", sampleCode, "", nil},
		{"https://www.filemoon.org/b5OzdoZW3B8L/embed/", sampleCode, "", nil},
		{"https://filemoon.org/e/b5OzdoZW3B8L", sampleCode, "", nil},
		{"https://filemoon.sx/e/b5OzdoZW3B8L", sampleCode, "https://filemoon.sx/e/b5OzdoZW3B8L", nil},
		{"https://filemoon.to/d/b5OzdoZW3B8L/my-video.mp4", sampleCode, "https://filemoon.to/e/b5OzdoZW3B8L", nil},
		{"https://filemoon.in/e/b5OzdoZW3B8L?autostart=1", sampleCode, "https://filemoon.in/e/b5OzdoZW3B8L", nil},
		{"https://kerapoxy.cc/e/b5OzdoZW3B8L", sampleCode, "https://kerapoxy.cc/e/b5OzdoZW3B8L", nil},
		{"//filemoon.nl/e/b5OzdoZW3B8L", sampleCode, "https://filemoon.nl/e/b5OzdoZW3B8L", nil},
		{`<iframe src="https://filemoon.org/b5OzdoZW3B8L/embed" frameborder="0" allowfullscreen></iframe>`, sampleCode, "", nil},
		{`<IFRAME width=640 SRC='https://filemoon.org/en/b5OzdoZW3B8L/embed'></IFRAME>`, sampleCode, "", nil},
		{"b5OzdoZW3B8L", sampleCode, "", nil},
		{"https://mixdrop.top/e/b5OzdoZW3B8L", "", "", ErrNotFilemoon},
		{"https://filemoon.org/en", "", "", ErrNotFilemoon},
		{"https://filemoon.org/b5OzdoZW3B8L/watch", "", "", ErrNotFilemoon},
		{"https://filemoon.org/e/b5OzdoZW3B8L/x/y", "", "", ErrNotFilemoon},
		{"https://notfilemoon.example/e/b5OzdoZW3B8L", "", "", ErrNotFilemoon},
		{"hello world", "", "", ErrBadLink},
		{"<iframe></iframe>", "", "", ErrBadLink},
		{"ftp://filemoon.org/e/b5OzdoZW3B8L", "", "", ErrBadLink},
		{"", "", "", ErrBadLink},
	} {
		code, origin, err := parseLink(tc.in)
		if code != tc.code || origin != tc.origin || !errors.Is(err, tc.err) || (tc.err == nil) != (err == nil) {
			t.Errorf("parseLink(%q) = %q, %q, %v; want %q, %q, %v", tc.in, code, origin, err, tc.code, tc.origin, tc.err)
		}
		if c, err2 := ParseLink(tc.in); c != code || (err2 == nil) != (err == nil) {
			t.Errorf("ParseLink(%q) = %q, %v", tc.in, c, err2)
		}
	}
	if _, err := ParseLink("https://mixdrop.top/e/abcdefgh"); err == nil || !strings.HasPrefix(err.Error(), "Link https://mixdrop.top/e/abcdefgh is not a Filemoon") {
		t.Errorf("err = %v", err)
	}
}

func TestIsHost(t *testing.T) {
	for host, want := range map[string]bool{
		"filemoon.org": true, "FILEMOON.SX": true, "www.filemoon.to:443": true, "filemoon.art.": true,
		"kerapoxy.cc": true, "filemoon": false, "mixdrop.top": false, "filemoon.org.evil.example": false,
	} {
		if got := IsHost(host); got != want {
			t.Errorf("IsHost(%q) = %v", host, got)
		}
	}
}

func TestEmbedURL(t *testing.T) {
	if got := EmbedURL(sampleCode); got != "https://filemoon.org/b5OzdoZW3B8L/embed" {
		t.Errorf("EmbedURL = %q", got)
	}
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{
		sampleFile:               sampleTitle,
		`a<b>c:d"e/f\g|h?i*j`:    "a b c d e f g h i j",
		"  ..dots..  ":           "dots",
		"CON":                    "CON_",
		"nul.mp4":                "nul_",
		"":                       "video",
		"tab\there\nnew.MKV":     "tab here new",
		strings.Repeat("é", 200): strings.Repeat("é", 90),
	} {
		if got := SafeName(in); got != want {
			t.Errorf("SafeName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTrimExt(t *testing.T) {
	for in, want := range map[string]string{"a.mp4": "a", "a.MKV": "a", "a.b": "a.b", "a": "a", "x 360P.mp4": "x 360P"} {
		if got := trimExt(in); got != want {
			t.Errorf("trimExt(%q) = %q", in, got)
		}
	}
}

func TestContentRange(t *testing.T) {
	for in, want := range map[string][3]int64{
		"bytes 0-99/100":  {0, 100, 1},
		"bytes 50-99/*":   {50, -1, 1},
		"bytes */100":     {-1, 100, 1},
		"bytes 99-50/100": {0, 0, 0},
		"bytes 0-100/100": {0, 0, 0},
		"items 0-1/2":     {0, 0, 0},
		"":                {0, 0, 0},
	} {
		s, tot, ok := contentRange(in)
		if ok != (want[2] == 1) || (ok && (s != want[0] || tot != want[1])) {
			t.Errorf("contentRange(%q) = %d, %d, %v", in, s, tot, ok)
		}
	}
}

func TestUnpack(t *testing.T) {
	src := `jwplayer("vplayer").setup({sources:[{file:"https://x.example/master.m3u8?t=1"}]});`
	got, err := Unpack([]byte("<script>" + pack(src, 36) + "</script>"))
	if err != nil || got != src {
		t.Errorf("Unpack = %q, %v", got, err)
	}
	if _, err := Unpack([]byte("<script>var a=1</script>")); err == nil {
		t.Error("Unpack of no packed script worked")
	}
}
