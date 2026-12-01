package san_vidhide

import (
	"errors"
	"strings"
	"testing"
)

func TestParseLink(t *testing.T) {
	for _, tc := range []struct {
		in, code, site string
		err            error
	}{
		{"https://vstream.id/embed/dwaulnr37425", sampleCode, "https://vstream.id", nil},
		{"  https://vstream.id/embed/dwaulnr37425  ", sampleCode, "https://vstream.id", nil},
		{"https://vstream.id/v/dwaulnr37425", sampleCode, "https://vstream.id", nil},
		{"https://vstream.id/e/dwaulnr37425", sampleCode, "https://vstream.id", nil},
		{"https://vstream.id/f/dwaulnr37425", sampleCode, "https://vstream.id", nil},
		{"https://vstream.id/f/dwaulnr37425/EmmaSukaKayaGiniHOT51", sampleCode, "https://vstream.id", nil},
		{"https://vstream.id/file/dwaulnr37425", sampleCode, "https://vstream.id", nil},
		{"https://vstream.id/d/dwaulnr37425", sampleCode, "https://vstream.id", nil},
		{"https://vstream.id/download/dwaulnr37425", sampleCode, "https://vstream.id", nil},
		{"https://vstream.id/download/dwaulnr37425_h", sampleCode, "https://vstream.id", nil},
		{"https://vstream.id/download/dwaulnr37425_n", sampleCode, "https://vstream.id", nil},
		{"https://vstream.id/d/dwaulnr37425_l", sampleCode, "https://vstream.id", nil},
		{"https://vstream.id/embed/dwaulnr37425.html", sampleCode, "https://vstream.id", nil},
		{"https://vstream.id/embed/dwaulnr37425?autostart=1#t=10", sampleCode, "https://vstream.id", nil},
		{"https://WWW.VStream.ID/embed/dwaulnr37425/", sampleCode, "https://www.vstream.id", nil},
		{"https://vidhide.com/embed/dwaulnr37425", sampleCode, "https://vidhide.com", nil},
		{"https://vidhidepro.com/v/dwaulnr37425", sampleCode, "https://vidhidepro.com", nil},
		{"https://vidhidevip.com/f/dwaulnr37425", sampleCode, "https://vidhidevip.com", nil},
		{"https://vidhideplus.com/embed/dwaulnr37425", sampleCode, "https://vidhideplus.com", nil},
		{"https://earnvids.com/embed/dwaulnr37425", sampleCode, "https://earnvids.com", nil},
		{"https://vidhidehub.net/embed/dwaulnr37425", sampleCode, "https://vidhidehub.net", nil},
		{"http://vstream.id:8080/embed/dwaulnr37425", sampleCode, "https://vstream.id:8080", nil},
		{"//vstream.id/embed/dwaulnr37425", sampleCode, "https://vstream.id", nil},
		{`<IFRAME SRC="https://vstream.id/embed/dwaulnr37425" FRAMEBORDER=0 MARGINWIDTH=0 MARGINHEIGHT=0 SCROLLING=NO WIDTH=640 HEIGHT=360 allowfullscreen></IFRAME>`, sampleCode, "https://vstream.id", nil},
		{`<iframe width=640 src='https://vidhidepro.com/embed/dwaulnr37425'></iframe>`, sampleCode, "https://vidhidepro.com", nil},
		{"dwaulnr37425", sampleCode, Home, nil},
		{"https://filelions.to/v/dwaulnr37425", "", "", ErrNotVidHide},
		{"https://streamwish.com/e/dwaulnr37425", "", "", ErrNotVidHide},
		{"https://vstream.id/", "", "", ErrNotVidHide},
		{"https://vstream.id/dwaulnr37425", "", "", ErrNotVidHide},
		{"https://vstream.id/embed/DWAULNR37425", "", "", ErrNotVidHide},
		{"https://vstream.id/embed/short", "", "", ErrNotVidHide},
		{"https://vstream.id/embed/dwaulnr37425/a/b", "", "", ErrNotVidHide},
		{"https://vstream.id/embed/dwaulnr37425_h", "", "", ErrNotVidHide},
		{"https://vstream.id.evil.example/embed/dwaulnr37425", "", "", ErrNotVidHide},
		{"https://avidhide.com/embed/dwaulnr37425", "", "", ErrNotVidHide},
		{"hello world", "", "", ErrBadLink},
		{"<iframe></iframe>", "", "", ErrBadLink},
		{"ftp://vstream.id/embed/dwaulnr37425", "", "", ErrBadLink},
		{"", "", "", ErrBadLink},
	} {
		code, site, err := parseLink(tc.in)
		if code != tc.code || site != tc.site || !errors.Is(err, tc.err) || (tc.err == nil) != (err == nil) {
			t.Errorf("parseLink(%q) = %q, %q, %v; want %q, %q, %v", tc.in, code, site, err, tc.code, tc.site, tc.err)
		}
		if c, err2 := ParseLink(tc.in); c != code || (err2 == nil) != (err == nil) {
			t.Errorf("ParseLink(%q) = %q, %v", tc.in, c, err2)
		}
	}
	if _, err := ParseLink("https://mixdrop.top/e/abcdefgh"); err == nil || !strings.HasPrefix(err.Error(), "Link https://mixdrop.top/e/abcdefgh is not a VidHide") {
		t.Errorf("err = %v", err)
	}
}

func TestIsHost(t *testing.T) {
	for host, want := range map[string]bool{
		"vstream.id": true, "VSTREAM.ID": true, "www.vstream.id:443": true, "vidhide.com.": true, "vidhidepro.com": true,
		"vidhidevip.com": true, "vidhideplus.com": true, "earnvids.com": true, "cdn.earnvids.com": true, "vidhidefoo.xyz": true,
		"vidhide": false, "filelions.to": false, "streamwish.com": false, "vstream.id.evil.example": false, "avidhide.com": false,
		"ystream.id": false,
	} {
		if got := IsHost(host); got != want {
			t.Errorf("IsHost(%q) = %v", host, got)
		}
	}
}

func TestIsCodeEmbedURL(t *testing.T) {
	if !IsCode(sampleCode) || IsCode("short") || IsCode("has space1234") || IsCode("DWAULNR37425") || IsCode("abcdefghijklmnopq") {
		t.Error("IsCode")
	}
	if got := EmbedURL(sampleCode); got != "https://vstream.id/embed/dwaulnr37425" {
		t.Errorf("EmbedURL = %q", got)
	}
	if got := FileURL(sampleCode); got != "https://vstream.id/f/dwaulnr37425" {
		t.Errorf("FileURL = %q", got)
	}
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{
		sampleTitle:              sampleTitle,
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

func TestPageTitleSize(t *testing.T) {
	for in, want := range map[string]string{
		filePageHTML("Emma Suka Kaya  GiniHOT51", sampleDesc): sampleTitle,
		"<title>Watch A &amp; B</title>":                      "A & B",
		"<title>watch   x</title>":                            "x",
		"<title>Embed</title>":                                "",
		"<title>File Not Found</title>":                       "",
		"<title>Watch</title>":                                "Watch",
		"no title":                                            "",
	} {
		if got := PageTitle([]byte(in)); got != want {
			t.Errorf("PageTitle(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[[2]string]int64{
		{"355.3", "MB"}: 372559052, {"1", "GB"}: 1 << 30, {"12", "KB"}: 12288, {"5", "B"}: 5, {"x", "MB"}: 0,
	} {
		if got := sizeBytes(in[0], in[1]); got != want {
			t.Errorf("sizeBytes(%q) = %d, want %d", in, got, want)
		}
	}
}
