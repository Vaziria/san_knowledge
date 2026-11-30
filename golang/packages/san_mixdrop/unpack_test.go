package san_mixdrop

import (
	"fmt"
	"strings"
	"testing"
)

// realPacked is the packed script of the user's test video's /e/ page as
// MixDrop served it on 2026-11-30 (radix 10, the short e=function(c)
// form), its link's token and times replaced.
const realPacked = `eval(function(p,a,c,k,e,d){e=function(c){return c};if(!''.replace(/^/,String)){while(c--){d[c]=k[c]||c}k=[function(e){return d[e]}];e=function(){return'\\w+'};c=1};while(c--){if(k[c]){p=p.replace(new RegExp('\\b'+e(c)+'\\b','g'),k[c])}}return p}('1.25="//2.6.5/24/4.23";1.22=" ";1.21="//2.6.5/20/4.3?19=18&17=16&15=14";1.13="12.3";1.11="2";1.10="";1.9=0;1.8="";1.7="";',10,26,'|MDCore|n1sxu2vld|mp4|7kk6jnjvfd4dkzm|net|mxcontent|referrer|adTagUrl|chromeInject|remotesub|vserver|760304305e7eacdb1f034ab0fa5d23ca|vfile|1700000001|_t|1700003600|e|TESTTOKEN|s|v2|wurl|furl|jpg|thumbs|poster'.split('|'),0,{}))`

func TestUnpackReal(t *testing.T) {
	script, err := Unpack(playerPage(realPacked))
	if err != nil {
		t.Fatal(err)
	}
	want := `MDCore.poster="//n1sxu2vld.mxcontent.net/thumbs/7kk6jnjvfd4dkzm.jpg";MDCore.furl=" ";MDCore.wurl="//n1sxu2vld.mxcontent.net/v2/7kk6jnjvfd4dkzm.mp4?s=TESTTOKEN&e=1700003600&_t=1700000001";MDCore.vfile="760304305e7eacdb1f034ab0fa5d23ca.mp4";MDCore.vserver="n1sxu2vld";MDCore.remotesub="";MDCore.chromeInject=0;MDCore.adTagUrl="";MDCore.referrer="";`
	if script != want {
		t.Errorf("unpacked\n%s\nwant\n%s", script, want)
	}
	v := PlayerVars(script)
	if v["wurl"] != "//n1sxu2vld.mxcontent.net/v2/7kk6jnjvfd4dkzm.mp4?s=TESTTOKEN&e=1700003600&_t=1700000001" || v["vfile"] != sampleVFile || v["furl"] != "" || v["remotesub"] != "" || v["vserver"] != "n1sxu2vld" {
		t.Errorf("vars = %v", v)
	}
}

// Our packer and Unpack agree at every radix, with more words than the
// radix (two-digit numbers, A-Z digits above 36) and words that are their
// own number (an empty keyword).
func TestUnpackRadix(t *testing.T) {
	var b strings.Builder
	b.WriteString("0;1;") // index 0 and 1 are their own number: keywords ""
	b.WriteString(playerScript("//cdn.example/v2/x.mp4?s=a_b&e=1796004523", "//cdn.example/t.jpg", "f.mp4", "//cdn.example/sub.vtt"))
	for i := range 150 {
		fmt.Fprintf(&b, "var w%d_x=\"it's \\\\ v%d\";", i, i*i)
	}
	src := b.String()
	for _, radix := range []int{2, 10, 16, 36, 37, 50, 62} {
		packed := pack(src, radix)
		if radix == 62 && !strings.Contains(packed, "'|") {
			t.Errorf("radix 62: no empty keyword in %.200s", packed)
		}
		got, err := Unpack([]byte("<script>" + packed + "</script>"))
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
		strings.Replace(realPacked, "',10,26,'", "',99,26,'", 1),
		strings.Replace(realPacked, "',10,26,'", "',1,26,'", 1),
	} {
		if _, err := Unpack([]byte(page)); err == nil {
			t.Errorf("%.60s: no error", page)
		}
	}
	if HasPacked([]byte("eval(x)")) || !HasPacked([]byte(realPacked)) {
		t.Error("HasPacked")
	}
}

func TestJSUnquote(t *testing.T) {
	for in, want := range map[string]string{
		`plain`:            "plain",
		`it\'s`:            "it's",
		`a\\b`:             `a\b`,
		`q\"x`:             `q"x`,
		`l1\nl2\r\t`:       "l1\nl2\r\t",
		`\x41\u00e9\u20ac`: "Aé€",
		`\/x`:              "/x",
		`\é`:               "é",
		`\xZZ`:             "xZZ",
		`end\`:             `end\`,
	} {
		if got := jsUnquote(in); got != want {
			t.Errorf("jsUnquote(%q) = %q, want %q", in, got, want)
		}
	}
}
