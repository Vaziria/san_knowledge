package san_byse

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
		{"https://bysekoze.com/e/pi7r7r29w7e2", sampleCode, "", nil},
		{"  https://bysekoze.com/e/pi7r7r29w7e2/vidssave-com-360P  ", sampleCode, "", nil},
		{"https://www.bysekoze.com/e/pi7r7r29w7e2/", sampleCode, "", nil},
		{"https://bysekoze.com/dwn/pi7r7r29w7e2/vidssave-com", sampleCode, "", nil},
		{"https://bysekoze.com/d/pi7r7r29w7e2", sampleCode, "", nil},
		{"https://bysekoze.com/download/pi7r7r29w7e2", sampleCode, "", nil},
		{"https://bysekoze.com/e/pi7r7r29w7e2?autostart=1#t=10", sampleCode, "", nil},
		{"https://bysejikuar.com/e/pi7r7r29w7e2", sampleCode, "https://bysejikuar.com", nil},
		{"https://byse.sx/e/pi7r7r29w7e2", sampleCode, "https://byse.sx", nil},
		{"https://filemoon.sx/e/pi7r7r29w7e2", sampleCode, "https://filemoon.sx", nil},
		{"https://filemoon.to/d/pi7r7r29w7e2/x.mp4", sampleCode, "https://filemoon.to", nil},
		{"https://ystream.id/e/pi7r7r29w7e2", sampleCode, "https://ystream.id", nil},
		{"https://bysenewdomain.net/e/pi7r7r29w7e2", sampleCode, "https://bysenewdomain.net", nil},
		{"//bysekoze.com/e/pi7r7r29w7e2", sampleCode, "", nil},
		{`<iframe src="https://bysekoze.com/e/pi7r7r29w7e2" frameborder="0" allowfullscreen></iframe>`, sampleCode, "", nil},
		{`<IFRAME width=640 SRC='https://bysejikuar.com/e/pi7r7r29w7e2/t'></IFRAME>`, sampleCode, "https://bysejikuar.com", nil},
		{"pi7r7r29w7e2", sampleCode, "", nil},
		{"https://filemoon.org/e/pi7r7r29w7e2", "", "", ErrNotByse},
		{"https://mixdrop.top/e/pi7r7r29w7e2", "", "", ErrNotByse},
		{"https://bysekoze.com/", "", "", ErrNotByse},
		{"https://bysekoze.com/f/pi7r7r29w7e2", "", "", ErrNotByse},
		{"https://bysekoze.com/e/pi7r7r29w7e2/a/b", "", "", ErrNotByse},
		{"https://bysekoze.com/e/short", "", "", ErrNotByse},
		{"https://notbyse.example/e/pi7r7r29w7e2", "", "", ErrNotByse},
		{"https://bysekoze.com.evil.example/e/pi7r7r29w7e2", "", "", ErrNotByse},
		{"hello world", "", "", ErrBadLink},
		{"<iframe></iframe>", "", "", ErrBadLink},
		{"ftp://bysekoze.com/e/pi7r7r29w7e2", "", "", ErrBadLink},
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
	if _, err := ParseLink("https://mixdrop.top/e/abcdefgh"); err == nil || !strings.HasPrefix(err.Error(), "Link https://mixdrop.top/e/abcdefgh is not a Byse") {
		t.Errorf("err = %v", err)
	}
}

func TestIsHost(t *testing.T) {
	for host, want := range map[string]bool{
		"bysekoze.com": true, "BYSEJIKUAR.COM": true, "www.bysekoze.com:443": true, "byse.sx.": true,
		"filemoon.sx": true, "cdn.filemoon.to": true, "ystream.id": true, "bysefoo.xyz": true,
		"byse": false, "filemoon.org": false, "mixdrop.top": false, "bysekoze.com.evil.example": false, "abyse.com": false,
	} {
		if got := IsHost(host); got != want {
			t.Errorf("IsHost(%q) = %v", host, got)
		}
	}
}

func TestIsCodeEmbedURL(t *testing.T) {
	if !IsCode(sampleCode) || IsCode("short") || IsCode("has space1234") {
		t.Error("IsCode")
	}
	if got := EmbedURL(sampleCode); got != "https://bysekoze.com/e/pi7r7r29w7e2" {
		t.Errorf("EmbedURL = %q", got)
	}
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{
		sampleTitle:              foldedTitle,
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
