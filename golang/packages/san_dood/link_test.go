package san_dood

import (
	"errors"
	"strings"
	"testing"
)

func TestParseLink(t *testing.T) {
	for _, tc := range []struct {
		link, code string
		err        error
	}{
		{"3t0o9cjemndd", goodCode, nil},
		{"  3t0o9cjemndd \n", goodCode, nil},
		{"https://playmogo.com/e/3t0o9cjemndd", goodCode, nil},
		{"https://playmogo.com/d/3t0o9cjemndd", goodCode, nil},
		{"https://playmogo.com/e/3t0o9cjemndd?autoplay=1#t=5", goodCode, nil},
		{"https://playmogo.com/d/3t0o9cjemndd/some-title", goodCode, nil},
		{"http://www.dood.la/e/3t0o9cjemndd", goodCode, nil},
		{"https://dood.watch/d/3t0o9cjemndd", goodCode, nil},
		{"https://doodstream.com/e/3t0o9cjemndd", goodCode, nil},
		{"https://d0000d.com/e/3t0o9cjemndd", goodCode, nil},
		{"https://ds2play.com/e/3t0o9cjemndd", goodCode, nil},
		{"https://myvidplay.com/e/3t0o9cjemndd", goodCode, nil},
		{"https://dood.newtld/e/3t0o9cjemndd", goodCode, nil}, // named after Dood
		{"https://doooodstream.xyz/e/3t0o9cjemndd", goodCode, nil},
		{"https://playmogo.com:443/e/3t0o9cjemndd", goodCode, nil},
		{`<iframe width="600" height="480" src="https://dood.la/e/3t0o9cjemndd" scrolling="no" frameborder="0" allowfullscreen="true"></iframe>`, goodCode, nil},
		{`<IFRAME SRC='//dood.so/e/3t0o9cjemndd'></IFRAME>`, goodCode, nil},
		{"//dood.to/e/3t0o9cjemndd", goodCode, nil},

		{"https://mixdrop.top/e/7kk6jnjvfd4dkzm", "", ErrNotDood},
		{"https://goodstream.com/e/3t0o9cjemndd", "", ErrNotDood},
		{"https://vidara.to/e/3t0o9cjemndd", "", ErrNotDood},
		{"https://playmogo.com/", "", ErrNotDood},
		{"https://playmogo.com/f/3t0o9cjemndd", "", ErrNotDood},
		{"https://playmogo.com/e/ab", "", ErrNotDood},
		{"https://playmogo.com.evil.com/e/3t0o9cjemndd", "", ErrNotDood},
		{"", "", ErrBadLink},
		{"hello world", "", ErrBadLink},
		{"ftp://dood.la/e/3t0o9cjemndd", "", ErrBadLink},
		{"<iframe width=600></iframe>", "", ErrBadLink},
	} {
		code, err := ParseLink(tc.link)
		if code != tc.code || !errors.Is(err, tc.err) || (tc.err == nil) != (err == nil) {
			t.Errorf("ParseLink(%q) = %q, %v; want %q, %v", tc.link, code, err, tc.code, tc.err)
		}
	}
}

// Every listed host is a DoodStream host, and so are its subdomains.
func TestHosts(t *testing.T) {
	for _, h := range Hosts {
		if !IsHost(h) || !IsHost("www."+h) || !IsHost(h+":8443") {
			t.Errorf("IsHost(%q) is false", h)
		}
	}
	for _, h := range []string{"", "example.com", "notplaymogo.com", "dood.la.example.com", "vidara.to", "food.la"} {
		if IsHost(h) {
			t.Errorf("IsHost(%q) is true", h)
		}
	}
}

func TestEmbedURL(t *testing.T) {
	if got := EmbedURL(goodCode); got != "https://playmogo.com/e/3t0o9cjemndd" {
		t.Errorf("EmbedURL = %q", got)
	}
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{
		`a/b\c:d*e?f"g<h>i|j`:       "a b c d e f g h i j",
		"  ..hello.  ":              "hello",
		"clip.MP4":                  "clip",
		"CON":                       "CON_",
		"nul.txt":                   "nul.txt_",
		"":                          "video",
		"tab\there\x00x":            "tab here x",
		"눈, 코, \ufffd - 태양 (cover)": "눈, 코, \ufffd - 태양 (cover)",
	} {
		if got := SafeName(in); got != want {
			t.Errorf("SafeName(%q) = %q, want %q", in, got, want)
		}
	}
	long := SafeName(strings.Repeat("태", 100))
	if len(long) > nameMax {
		t.Errorf("SafeName of a long title is %d bytes", len(long))
	}
}

func TestContentRange(t *testing.T) {
	for _, tc := range []struct {
		in           string
		start, total int64
		ok           bool
	}{
		{"bytes 0-1023/3386504", 0, 3386504, true},
		{"bytes 100-199/*", 100, -1, true},
		{"bytes */3386504", -1, 3386504, true},
		{"items 0-1/2", 0, 0, false},
		{"bytes x-1/2", 0, 0, false},
		{"", 0, 0, false},
	} {
		start, total, ok := contentRange(tc.in)
		if start != tc.start || total != tc.total || ok != tc.ok {
			t.Errorf("contentRange(%q) = %d, %d, %v", tc.in, start, total, ok)
		}
	}
}

func TestCleanTitle(t *testing.T) {
	for in, want := range map[string]string{
		"vidssave com 360P - DoodStream": "vidssave com 360P",
		"x | DoodStream":                 "x",
		" - DoodStream":                  "",
		"plain":                          "plain",
	} {
		if got := cleanTitle(in); got != want {
			t.Errorf("cleanTitle(%q) = %q, want %q", in, got, want)
		}
	}
}
