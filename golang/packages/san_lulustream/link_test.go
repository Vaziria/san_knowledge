package san_lulustream

import (
	"errors"
	"testing"
)

func TestParseLink(t *testing.T) {
	ok := map[string]string{
		"z7luhgdsweq7":                                 sampleCode,
		"  z7luhgdsweq7 ":                              sampleCode,
		"https://lplaygo.com/e/z7luhgdsweq7":           sampleCode,
		"https://lulustream.com/e/z7luhgdsweq7":        sampleCode,
		"https://www.lulustream.com/e/z7luhgdsweq7/":   sampleCode,
		"https://lulustream.com/z7luhgdsweq7":          sampleCode,
		"https://lulustream.com/z7luhgdsweq7.html":     sampleCode,
		"https://lulustream.com/z7luhgdsweq7/clip.mp4": sampleCode,
		"https://lulustream.com/d/z7luhgdsweq7":        sampleCode,
		"https://lulustream.com/d/z7luhgdsweq7_h":      "",
		"https://lplaygo.com/d/z7luhgdsweq7/clip":      sampleCode,
		"http://luluvdo.com/e/z7luhgdsweq7?x=1":        sampleCode,
		"https://lulu.st/z7luhgdsweq7":                 sampleCode,
		"https://lulustream.live/e/z7luhgdsweq7":       sampleCode,
		"https://cdn.luluvid.com/v/z7luhgdsweq7":       sampleCode,
		"//lplaygo.com/e/z7luhgdsweq7":                 sampleCode,
		"https://LPLAYGO.COM:443/e/z7luhgdsweq7":       sampleCode,
		`<iframe src="https://lplaygo.com/e/z7luhgdsweq7" scrolling="no" frameborder="0" width="640" height="360" allowfullscreen="true"></iframe>`: sampleCode,
		`<IFRAME width=640 SRC='//luluvdo.com/e/z7luhgdsweq7'></IFRAME>`:                                                                            sampleCode,
	}
	for link, want := range ok {
		got, err := ParseLink(link)
		if want == "" {
			if !errors.Is(err, ErrNotLulustream) {
				t.Errorf("ParseLink(%q) = %q, %v; want ErrNotLulustream", link, got, err)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("ParseLink(%q) = %q, %v; want %q", link, got, err, want)
		}
	}
	not := []string{
		"https://mixdrop.top/e/z7luhgdsweq7",
		"https://lulustream.com/e/Z7LUHGDSWEQ7",
		"https://lulustream.com/e/short",
		"https://lulustream.com/e/z7luhgdsweq7/extra",
		"https://lulustream.com/",
		"https://lulustream.com/a/b/z7luhgdsweq7",
		"https://lulustream.com/premium",
		"https://notlulustream.example/e/z7luhgdsweq7",
		"https://lulustream.com.evil.example/e/z7luhgdsweq7",
	}
	for _, link := range not {
		if c, err := ParseLink(link); !errors.Is(err, ErrNotLulustream) {
			t.Errorf("ParseLink(%q) = %q, %v; want ErrNotLulustream", link, c, err)
		}
	}
	for _, bad := range []string{"", "hello world", "ftp://lulustream.com/e/z7luhgdsweq7", "<iframe></iframe>", "Z7LUHGDSWEQ7"} {
		if c, err := ParseLink(bad); !errors.Is(err, ErrBadLink) {
			t.Errorf("ParseLink(%q) = %q, %v; want ErrBadLink", bad, c, err)
		}
	}
}

func TestHosts(t *testing.T) {
	for _, h := range []string{"lulustream.com", "www.lulustream.com", "luluvdo.com", "lulu.st", "www.lulu.st", "lplaygo.com", "lplaygo.com:8443", "lulustream.live", "luluvid.com", "LuluStream.com."} {
		if !IsHost(h) {
			t.Errorf("IsHost(%q) = false", h)
		}
	}
	for _, h := range []string{"", "lulu.com", "st", "mixdrop.top", "lulustream.com.evil.example", "tnmr.org", "img.lulustream.co.uk.example"} {
		if IsHost(h) {
			t.Errorf("IsHost(%q) = true", h)
		}
	}
	if !IsCode(sampleCode) || IsCode("Z7luhgdsweq7") || IsCode("z7luhgdsweq") || IsCode("z7luhgdsweq77") {
		t.Error("IsCode")
	}
	if EmbedURL(sampleCode) != "https://lulustream.com/e/z7luhgdsweq7" || FileURL(sampleCode) != "https://lulustream.com/z7luhgdsweq7" {
		t.Errorf("EmbedURL %s, FileURL %s", EmbedURL(sampleCode), FileURL(sampleCode))
	}
}
