package san_streamtape

import (
	"errors"
	"testing"
)

func TestParseLink(t *testing.T) {
	for _, c := range []struct{ link, code, origin string }{
		{"https://streamtape.com/e/PkwaejoAp6U028M/", goodCode, "https://streamtape.com"},
		{"https://streamtape.com/e/PkwaejoAp6U028M", goodCode, "https://streamtape.com"},
		{"  https://www.streamtape.com/e/PkwaejoAp6U028M/  ", goodCode, "https://www.streamtape.com"},
		{"https://streamtape.com/v/PkwaejoAp6U028M/vidssave.com_360P.mp4", goodCode, "https://streamtape.com"},
		{"http://streamtape.net/e/PkwaejoAp6U028M/", goodCode, "http://streamtape.net"},
		{"https://streamtape.to/v/PkwaejoAp6U028M", goodCode, "https://streamtape.to"},
		{"https://streamtape.xyz/e/PkwaejoAp6U028M/", goodCode, "https://streamtape.xyz"},
		{"https://streamtape.cc/e/PkwaejoAp6U028M/", goodCode, "https://streamtape.cc"},
		{"https://streamtape.site/e/PkwaejoAp6U028M/", goodCode, "https://streamtape.site"},
		{"https://strtape.cloud/e/PkwaejoAp6U028M/", goodCode, "https://strtape.cloud"},
		{"https://strtape.tech/e/PkwaejoAp6U028M/", goodCode, "https://strtape.tech"},
		{"https://streamta.pe/e/PkwaejoAp6U028M/", goodCode, "https://streamta.pe"},
		{"https://strcloud.link/e/PkwaejoAp6U028M/", goodCode, "https://strcloud.link"},
		{"https://shavetape.cash/e/PkwaejoAp6U028M/", goodCode, "https://shavetape.cash"},
		{"https://streamtape.newtld/e/PkwaejoAp6U028M/", goodCode, "https://streamtape.newtld"},
		{"https://StreamTape.COM:443/e/PkwaejoAp6U028M/", goodCode, "https://StreamTape.COM:443"},
		{"//streamtape.com/e/PkwaejoAp6U028M/", goodCode, "https://streamtape.com"},
		{"https://908510015.tapecontent.net/radosgw/PkwaejoAp6U028M/ZsJd/x.mp4?stream=1", goodCode, ""},
		{"https://thumb.tapecontent.net/thumb/PkwaejoAp6U028M/kba6b3KzoJTOGMq.jpg", goodCode, ""},
		{`<iframe src="https://streamtape.com/e/PkwaejoAp6U028M/" width="800" height="600" allowfullscreen allowtransparency allow="autoplay" scrolling="no" frameborder="0"></iframe>`, goodCode, "https://streamtape.com"},
		{`<IFRAME width=800 SRC='//streamtape.com/e/PkwaejoAp6U028M/'></IFRAME>`, goodCode, "https://streamtape.com"},
		{"PkwaejoAp6U028M", goodCode, ""},
		{" PkwaejoAp6U028M\n", goodCode, ""},
	} {
		code, origin, err := parseLink(c.link)
		if err != nil || code != c.code || origin != c.origin {
			t.Errorf("parseLink(%q) = %q, %q, %v; want %q, %q", c.link, code, origin, err, c.code, c.origin)
		}
		if code2, err := ParseLink(c.link); code2 != code || err != nil {
			t.Errorf("ParseLink(%q) = %q, %v", c.link, code2, err)
		}
	}
}

func TestParseLinkRefused(t *testing.T) {
	for link, want := range map[string]error{
		"https://mixdrop.top/e/7kk6jnjvfd4dkzm":           ErrNotStreamtape,
		"https://streamtape.com.evil.com/e/PkwaejoAp6U0":  ErrNotStreamtape,
		"https://notstreamtape.com/e/PkwaejoAp6U028M/":    ErrNotStreamtape,
		"https://streamtape.com/":                         ErrNotStreamtape,
		"https://streamtape.com/e/":                       ErrNotStreamtape,
		"https://streamtape.com/x/PkwaejoAp6U028M/":       ErrNotStreamtape,
		"https://streamtape.com/e/ab/":                    ErrNotStreamtape,
		"https://streamtape.com/get_video?id=Pkwaejo":     ErrNotStreamtape,
		"https://thumb.tapecontent.net/e/PkwaejoAp6U028M": ErrNotStreamtape,
		"":            ErrBadLink,
		"hello world": ErrBadLink,
		"abc":         ErrBadLink,
		"ftp://streamtape.com/e/PkwaejoAp6U028M/": ErrBadLink,
		"<iframe width=800></iframe>":             ErrBadLink,
	} {
		if code, err := ParseLink(link); !errors.Is(err, want) || code != "" {
			t.Errorf("ParseLink(%q) = %q, %v; want %v", link, code, err, want)
		}
	}
}

func TestIsHost(t *testing.T) {
	for _, h := range Hosts {
		if !IsHost(h) || !IsHost("www."+h) || !IsHost(h+":443") {
			t.Errorf("IsHost(%q) is false", h)
		}
	}
	for _, h := range []string{"streamtape.com.", "STREAMTAPE.COM", "strtape.example", "908510015.tapecontent.net"} {
		if !IsHost(h) {
			t.Errorf("IsHost(%q) is false", h)
		}
	}
	for _, h := range []string{"", "example.com", "streamtape.com.evil.com", "mystreamtape.com", "tapecontent.net.evil", "mixdrop.top"} {
		if IsHost(h) {
			t.Errorf("IsHost(%q) is true", h)
		}
	}
}

func TestIsCodeAndEmbedURL(t *testing.T) {
	if !IsCode(goodCode) || IsCode("abc") || IsCode("Pkwaejo-p6U028M") || IsCode("") {
		t.Error("IsCode")
	}
	if got := EmbedURL(goodCode); got != "https://streamtape.com/e/PkwaejoAp6U028M/" {
		t.Errorf("EmbedURL = %q", got)
	}
}
