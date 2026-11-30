package san_streamtape

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestEval(t *testing.T) {
	for _, c := range []struct{ expr, want string }{
		{`'abc'`, "abc"},
		{`"abc"`, "abc"},
		{`'//str'+ ('xcdeamtape.com/get_video?id=X').substring(2).substring(1)`, "//streamtape.com/get_video?id=X"},
		{`"/stre" + ''+ ('xyzamtape.com/get').substring(1).substring(2)`, "/streamtape.com/get"},
		{`"/streamtape.com/" + ''+ ('xcdbget_video?a=1').substring(1).substring(2)`, "/streamtape.com/bget_video?a=1"},
		{`'//streamtape.com'+ ('xyza/get_video').substring(4)`, "//streamtape.com/get_video"},
		{`  'a'  +  ( 'bcd' ) . substring ( 1 , 2 )  ;  `, "ac"},
		{`('abcdef').substring(4,1)`, "bcd"},
		{`('abcdef').substring(-3)`, "abcdef"},
		{`('abcdef').substring(2,100)`, "cdef"},
		{`('abcdef').slice(2)`, "cdef"},
		{`('abcdef').slice(-2)`, "ef"},
		{`('abcdef').slice(1,-1)`, "bcde"},
		{`('abcdef').slice(4,1)`, ""},
		{`('abcdef').substr(1,3)`, "bcd"},
		{`('abcdef').substr(-2)`, "ef"},
		{`'a' + ('b' + 'cd').substring(1)`, "acd"},
		{`'it\'s' + "\"q\"" + '\x41\u0042\\'`, `it's"q"AB\`},
		{`('눈코입xyz').substring(1, 3)`, "코입"},
		{`('abc').substring()`, "abc"},
		{`('abc').toString()`, "abc"},
	} {
		got, err := Eval(c.expr)
		if err != nil || got != c.want {
			t.Errorf("Eval(%s) = %q, %v; want %q", c.expr, got, err, c.want)
		}
	}
	for _, bad := range []string{``, `'abc`, `'a' +`, `abc`, `('a').substring(x)`, `('a').foo(1)`, `('a').substring(1,2,3)`, `'a' 'b'`, `('a'`, `'a'.substring(1`} {
		if got, err := Eval(bad); err == nil {
			t.Errorf("Eval(%s) = %q, want an error", bad, got)
		}
	}
}

const wantLink = "https://streamtape.com/get_video?id=" + goodCode + "&expires=1796054217&ip=FOSOF0xJREWCFxf&token=" + realToken + "&stream=1"

func TestGetVideoLinkRealPage(t *testing.T) {
	page := fmt.Sprintf(realPage, goodCode, decoyToken, realToken)
	got, err := GetVideoLink(page)
	if err != nil || got != wantLink {
		t.Fatalf("GetVideoLink = %q, %v\nwant %q", got, err, wantLink)
	}
	if strings.Contains(got, decoyToken) {
		t.Error("the decoy token was taken")
	}
}

func TestGetVideoLinkVariants(t *testing.T) {
	q := "id=" + goodCode + "&expires=1796054217&ip=FOSOF0xJREWCFxf&token="
	for name, page := range map[string]string{
		// The /v/ page's ids and pieces (2026-11-30).
		"v page": `<div id="norobotlink" style="display:none;">/streamtape.com/get_video?` + q + decoyToken + `</div>
<script>document.getElementById('ideoooolink').innerHTML = "/streamtape.com/get_video?id=Pk" + ''+ ('xcddwaejoAp6U028M&expires=1796054217&ip=FOSOF0xJREWCFxf&token=` + realToken + `').substring(1).substring(2);
document.getElementById('captchalink').innerHTML = '//streamtape.com/get_video?id=P'+ ('defgkwaejoAp6U028M&expires=1796054217&ip=FOSOF0xJREWCFxf&token=` + realToken + `').substring(4);
document.getElementById('norobotlink').innerHTML = '//streamtape.com/get_video?id=P' + ('xcdkwaejoAp6U028M&expires=1796054217&ip=FOSOF0xJREWCFxf&token=` + realToken + `').substring(1).substring(2)</script>`,
		// robotlink's last assignment wins over earlier ones and over
		// other ids; double quotes and odd spaces.
		"last robotlink": `<script>
document.getElementById("robotlink").innerHTML = '//streamtape.com/get_video?` + q + decoyToken + `';
document.getElementById('botlink').innerHTML = '//streamtape.com/get_video?` + q + decoyToken + `';
document . getElementById( "robotlink" ) . innerHTML  =  "//str" +''+ ("xcdeamtape.com/get_video?` + q + realToken + `").substring(2).substring(1)
</script>`,
		// Only botlink: the fallback.
		"botlink": `<script>document.getElementById('botlink').innerHTML = '//streamtape.com'+ ('xyza/get_video?` + q + realToken + `').substring(4);</script>`,
		// Only an unknown id, with slice.
		"other id": `<script>document.getElementById('xlink').innerHTML = '/streamtape.com/'+ ('abget_video?` + q + realToken + `').slice(2);</script>`,
		// An assignment that is not an expression Eval knows is skipped.
		"skips unknown": `<script>document.getElementById('robotlink').innerHTML = '//streamtape.com/get_video?` + q + realToken + `';
document.getElementById('robotlink').innerHTML = atob('Zm9v') + x;</script>`,
		// stream= already there is kept.
		"has stream": `<script>document.getElementById('robotlink').innerHTML = 'https://streamtape.com/get_video?` + q + realToken + `&stream=1';</script>`,
	} {
		got, err := GetVideoLink(page)
		if err != nil || got != wantLink {
			t.Errorf("%s: GetVideoLink = %q, %v", name, got, err)
		}
	}
}

func TestGetVideoLinkNone(t *testing.T) {
	q := "id=" + goodCode + "&expires=1796054217&ip=x&token="
	for name, page := range map[string]string{
		"divs only":    `<div id="robotlink" style="display:none;">/streamtape.com/get_video?` + q + decoyToken + `</div>`,
		"not found":    notFoundPage,
		"no get_video": `<script>document.getElementById('robotlink').innerHTML = 'hello';</script>`,
		"no token":     `<script>document.getElementById('robotlink').innerHTML = '//streamtape.com/get_video?id=x';</script>`,
		"not a link":   `<script>document.getElementById('robotlink').innerHTML = 'get_video?` + q + realToken + `';</script>`,
		// The real page's ideoolink scripts alone: both build broken links.
		"ideoolink only": `<script>document.getElementById('ideoolink').innerHTML = "/streamtape.com/" + ''+ ('xcdbget_video?` + q + realToken + `').substring(1).substring(2);
document.getElementById('ideoolink').innerHTML = "//streamtape.com" + ''+ ('xnftbget_video?` + q + realToken + `').substring(3).substring(1);</script>`,
	} {
		if got, err := GetVideoLink(page); !errors.Is(err, ErrNoVideo) {
			t.Errorf("%s: GetVideoLink = %q, %v; want ErrNoVideo", name, got, err)
		}
	}
}
