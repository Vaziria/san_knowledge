package san_lulustream

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// The real page's packed script unpacks to its JW Player setup.
func TestUnpackReal(t *testing.T) {
	script, err := Unpack([]byte(playerHTML(realPacked)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(script, `jwplayer("vplayer").setup({sources:[{file:"https://cdntest00001.tnmr.org/hls2/02/04835/z7luhgdsweq7_h/master.m3u8?`+sampleToken+`"}],image:"https://img.lulustream.co/z7luhgdsweq7_xt.jpg",`) {
		t.Errorf("unpacked = %.400s", script)
	}
	s := PlayerSetup(script)
	want := Setup{File: "https://" + sampleCDN + "/hls2/02/04835/z7luhgdsweq7_h/master.m3u8?" + sampleToken,
		Image: "https://img.lulustream.co/z7luhgdsweq7_xt.jpg", Duration: "101.10"}
	if s.File != want.File || s.Image != want.Image || s.Duration != want.Duration || len(s.Tracks) != 0 {
		t.Errorf("setup = %+v", s)
	}
}

// PlayerSetup skips the empty placeholder and thumbnails tracks, reads
// single quotes and the first source only.
func TestPlayerSetup(t *testing.T) {
	s := PlayerSetup(`jwplayer("v").setup({sources:[{type:'hls',file:'https://a.example/m.m3u8?x=1'},{file:"https://b.example/2.m3u8"}],` +
		`'image':"//img.example/p.jpg",duration:12,tracks:[{file:"/srt/empty.srt",kind:"captions"},{file:"/t/thumbs.vtt",kind:"thumbnails"},` +
		`{file:"/srt/en.vtt",label:"English",kind:"captions"}],logo:{file:"https://lulustream.com/logo.svg"}})`)
	if s.File != "https://a.example/m.m3u8?x=1" || s.Image != "//img.example/p.jpg" || s.Duration != "12" || !slices.Equal(s.Tracks, []string{"/srt/en.vtt"}) {
		t.Errorf("setup = %+v", s)
	}
	if s := PlayerSetup(`var a = {logo:{file:"x.svg"}};`); s.File != "" {
		t.Errorf("no sources: %+v", s)
	}
}

// Our packer and Unpack agree at every radix, with more words than the
// radix (two-digit numbers, A-Z digits above 36) and words that are their
// own number (an empty keyword).
func TestUnpackRadix(t *testing.T) {
	var b strings.Builder
	b.WriteString("0;1;") // index 0 and 1 are their own number: keywords ""
	b.WriteString(jwScript(sampleCode))
	for i := range 150 {
		fmt.Fprintf(&b, "var w%d_x=\"it's \\\\ v%d\";", i, i*i)
	}
	src := b.String()
	for _, radix := range []int{2, 10, 16, 36, 37, 50, 62} {
		got, err := Unpack([]byte("<script>" + pack(src, radix) + "</script>"))
		if err != nil {
			t.Fatalf("radix %d: %v", radix, err)
		}
		if got != src {
			t.Errorf("radix %d: unpacked\n%.300s\nwant\n%.300s", radix, got, src)
		}
	}
	if got := baseN(61, 62) + baseN(62, 62) + baseN(36, 62) + baseN(3843, 62); got != "Z10AZZ" {
		t.Errorf("baseN = %s", got)
	}
}

func TestUnpackErrors(t *testing.T) {
	for _, page := range []string{
		"<script>var x = 1;</script>",
		`eval(function(p,a,c,k,e,d){}('0',99,1,'x'.split('|'),0,{}))`,
	} {
		if _, err := Unpack([]byte(page)); err == nil {
			t.Errorf("Unpack(%q) worked", page)
		}
	}
	if HasPacked([]byte("<html></html>")) || !HasPacked([]byte(realPacked)) {
		t.Error("HasPacked")
	}
}

func TestJSUnquote(t *testing.T) {
	for in, want := range map[string]string{
		`a\'b`: "a'b", `\\`: `\`, `\x41\u00e9`: "Aé", `\/x`: "/x", `\n\t`: "\n\t", `end\`: `end\`,
	} {
		if got := jsUnquote(in); got != want {
			t.Errorf("jsUnquote(%q) = %q, want %q", in, got, want)
		}
	}
}
