package san_vidhide

import (
	"maps"
	"strings"
	"testing"
)

// The real page's packed script (the short while(c--) packer, radix 36)
// unpacks to its links, setup and the counters that must not be called.
func TestUnpackReal(t *testing.T) {
	page := []byte(embedPage(sampleCode, sampleDesc, realPacked))
	if !HasPacked(page) {
		t.Fatal("HasPacked = false")
	}
	script, err := Unpack(page)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`jwplayer("vplayer").setup({sources:[{file:links.hls4||links.hls3||links.hls2,type:"hls"}]`,
		`abouttext:"VidHide"`, `'qualityLabels':{"1339":"1080p","624":"720p","331":"480p"}`, "/dl?op=view&file_code=dwaulnr37425"} {
		if !strings.Contains(script, want) {
			t.Errorf("the unpacked script lacks %s", want)
		}
	}
	p := PlayerScript(script)
	want := map[string]string{"hls4": strings.TrimPrefix(hls4Master, "https://vstream.id"), "hls3": hls3Master, "hls2": hls2Master}
	if !maps.Equal(p.Links, want) || p.File != "" || p.Image != "https://pixibay.cc/dwaulnr37425_xt.jpg" || p.Duration != "2208.78" {
		t.Errorf("PlayerScript = %+v", p)
	}
}

// The long packer form, a radix of 62, quotes and backslashes survive.
func TestUnpackRoundTrip(t *testing.T) {
	src := `var links={'hls2':'https://x.example/a\'b/master.m3u8?t=1&s=2'};jwplayer("v").setup({sources:[{file:links.hls2}],image:'https://p.example/i.jpg',duration:"12.5"});var s="a\\b";`
	for _, radix := range []int{10, 36, 62} {
		got, err := Unpack([]byte("<script>" + pack(src, radix) + "</script>"))
		if err != nil {
			t.Fatal(err)
		}
		if got != src {
			t.Errorf("radix %d: Unpack =\n%s\nwant\n%s", radix, got, src)
		}
		p := PlayerScript(got)
		if p.Links["hls2"] != "https://x.example/a'b/master.m3u8?t=1&s=2" || p.Image != "https://p.example/i.jpg" || p.Duration != "12.5" {
			t.Errorf("radix %d: PlayerScript = %+v", radix, p)
		}
	}
	if _, err := Unpack([]byte("<script>var x=1;</script>")); err == nil || HasPacked([]byte("eval(1)")) {
		t.Errorf("no packed script: err = %v", err)
	}
}

// A setup that names its source as a string, and empty links.
func TestPlayerScriptFile(t *testing.T) {
	p := PlayerScript(`var links={"hls4":"","hls2":"https://c/m.m3u8"};jwplayer().setup({sources:[{file:"https:\/\/c\/x.m3u8",type:"hls"}]})`)
	if !maps.Equal(p.Links, map[string]string{"hls2": "https://c/m.m3u8"}) || p.File != "https://c/x.m3u8" {
		t.Errorf("PlayerScript = %+v", p)
	}
	if got := jsUnquote(`a\x41\u00e9\n\'\\`); got != "aAé\n'\\" {
		t.Errorf("jsUnquote = %q", got)
	}
}
