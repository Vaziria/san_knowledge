package san_mixdrop

import (
	"errors"
	"strings"
	"testing"
)

// The player's and the file's links on MixDrop's sites, the <iframe> code
// or the bare code; another site's link is no MixDrop video, other text a
// mistake.
func TestParseLink(t *testing.T) {
	for _, c := range []struct{ in, code, err string }{
		{sampleCode, sampleCode, ""},
		{" https://mixdrop.top/e/" + sampleCode + " ", sampleCode, ""},
		{"https://mixdrop.top/f/" + sampleCode, sampleCode, ""},
		{"https://mixdrop.co/f/" + sampleCode + "/vidssave.com_360P.mp4?download", sampleCode, ""},
		{"https://www.mixdrop.to/e/" + sampleCode + "/", sampleCode, ""},
		{"http://mixdrp.ag/e/" + sampleCode + "?autoplay=1#t", sampleCode, ""},
		{"https://m1xdrop.bz/e/" + sampleCode, sampleCode, ""},
		{"https://mxdrop.click/e/" + sampleCode, sampleCode, ""},
		{"https://MIXDROP.SX:443/e/" + sampleCode, sampleCode, ""},
		{"//mixdrop.ps/e/" + sampleCode, sampleCode, ""},
		{`<iframe width="640" height="360" src="https://mixdrop.top/e/` + sampleCode + `" frameborder="0" allowfullscreen></iframe>`, sampleCode, ""},
		{`<IFRAME width=640 SRC='//mixdrop.is/e/` + sampleCode + `?a=1&amp;b=2'></IFRAME>`, sampleCode, ""},
		{"https://www.youtube.com/watch?v=dQw4w9WgXcQ", "", "is not a MixDrop video's link"},
		{"https://vidara.to/e/" + sampleCode, "", "is not a MixDrop video's link"},
		{"https://mixdrop.example.com/e/" + sampleCode, "", "is not a MixDrop video's link"},
		{"https://notmixdrop.top/e/" + sampleCode, "", "is not a MixDrop video's link"},
		{`<iframe src="https://player.example/embed/1"></iframe>`, "", "is not a MixDrop video's link"},
		{"https://mixdrop.top/e/", "", "is not a MixDrop video's link"},
		{"https://mixdrop.top/e/abc", "", "is not a MixDrop video's link"},
		{"https://mixdrop.top/e/" + sampleCode + "/more", "", "is not a MixDrop video's link"},
		{"https://mixdrop.top/x/" + sampleCode, "", "is not a MixDrop video's link"},
		{"hello world", "", `Link "hello world": give a MixDrop video's link`},
		{"abc", "", `Link "abc": give`},
		{"<iframe width=640></iframe>", "", "the <iframe> code has no src link"},
	} {
		code, err := ParseLink(c.in)
		if code != c.code || (err == nil) != (c.err == "") || (err != nil && !strings.Contains(err.Error(), c.err)) {
			t.Errorf("%q: %q %v, want %q %q", c.in, code, err, c.code, c.err)
		}
		not := strings.Contains(c.err, "not a MixDrop")
		if not != errors.Is(err, ErrNotMixDrop) || (c.err != "" && !not) != errors.Is(err, ErrBadLink) {
			t.Errorf("%q: ErrNotMixDrop %v, ErrBadLink %v", c.in, errors.Is(err, ErrNotMixDrop), errors.Is(err, ErrBadLink))
		}
	}
	_, err := ParseLink("https://www.youtube.com/watch?v=dQw4w9WgXcQ")
	if want := "Link https://www.youtube.com/watch?v=dQw4w9WgXcQ is not a MixDrop video's link (/e/<code> or /f/<code>)"; err.Error() != want {
		t.Errorf("error %q, want %q", err, want)
	}
}

// Every family on any top-level domain, with a subdomain or port; nothing
// that only looks like one.
func TestIsHost(t *testing.T) {
	for _, fam := range HostFamilies {
		for _, tld := range []string{"co", "to", "ag", "sx", "bz", "ch", "club", "top", "ps", "is", "click", "net"} {
			if h := fam + "." + tld; !IsHost(h) || !IsHost("www."+h) || !IsHost(h+":443") {
				t.Errorf("%s is not MixDrop's", h)
			}
		}
	}
	for _, h := range []string{"", "mixdrop", "mixdrop.top.example.com", "xmixdrop.top", "mxcontent.net", "n1sxu2vld.mxcontent.net", "127.0.0.1"} {
		if IsHost(h) {
			t.Errorf("%q is MixDrop's", h)
		}
	}
}

func TestLinks(t *testing.T) {
	if got := EmbedURL(sampleCode); got != "https://mixdrop.top/e/"+sampleCode {
		t.Errorf("EmbedURL = %s", got)
	}
	if got := FileURL(sampleCode); got != "https://mixdrop.top/f/"+sampleCode {
		t.Errorf("FileURL = %s", got)
	}
	if !IsCode(sampleCode) || IsCode("abc") || IsCode("a/b-c_d.ef") {
		t.Error("IsCode")
	}
}
