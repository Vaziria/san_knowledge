package san_vidara

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

const sampleCode = "8SdwOuKAAk92t"

// The link, the player's iframe code or the bare code; Vidara's other
// domains; another player's link is no Vidara video, other text a mistake.
func TestParseLink(t *testing.T) {
	for _, c := range []struct{ in, code, page, err string }{
		{sampleCode, sampleCode, "", ""},
		{" https://vidara.to/v/" + sampleCode + " ", sampleCode, "https://vidara.to/v/" + sampleCode, ""},
		{"https://vidara.to/e/" + sampleCode + "/?autoplay=1#t", sampleCode, "https://vidara.to/e/" + sampleCode, ""},
		{"https://vidara.so/v/" + sampleCode, sampleCode, "https://vidara.so/v/" + sampleCode, ""},
		{"http://as9u7bgh9.com/d/" + sampleCode, sampleCode, "http://as9u7bgh9.com/d/" + sampleCode, ""},
		{`<iframe src="https://vidara.to/e/` + sampleCode + `" width="640" height="360" frameborder="0" allowfullscreen></iframe>`, sampleCode, "https://vidara.to/e/" + sampleCode, ""},
		{`<IFRAME width=640 SRC='//vidara.so/e/` + sampleCode + `?a=1&amp;b=2'></IFRAME>`, sampleCode, "https://vidara.so/e/" + sampleCode, ""},
		{"https://www.youtube.com/watch?v=dQw4w9WgXcQ", "", "", "is not a Vidara video's link"},
		{`<iframe src="https://player.example/embed/1"></iframe>`, "", "", "is not a Vidara video's link"},
		{"https://vidara.to/v/", "", "", "is not a Vidara video's link"},
		{"https://vidara.to/v/abc", "", "", "is not a Vidara video's link"},
		{"hello world", "", "", `Link "hello world": give a Vidara video's link`},
		{"abc", "", "", `Link "abc": give`},
		{"<iframe width=640></iframe>", "", "", "the <iframe> code has no src link"},
	} {
		code, page, err := ParseLink(c.in)
		if code != c.code || page != c.page || (err == nil) != (c.err == "") || (err != nil && !strings.Contains(err.Error(), c.err)) {
			t.Errorf("%q: %q %q %v, want %q %q %q", c.in, code, page, err, c.code, c.page, c.err)
		}
		notVidara := strings.Contains(c.err, "not a Vidara")
		if notVidara != errors.Is(err, ErrNotVidara) || (c.err != "" && !notVidara) != errors.Is(err, ErrBadLink) {
			t.Errorf("%q: ErrNotVidara %v, ErrBadLink %v", c.in, errors.Is(err, ErrNotVidara), errors.Is(err, ErrBadLink))
		}
	}
	if got := "Link https://www.youtube.com/watch?v=dQw4w9WgXcQ is not a Vidara video's link (/v/<code> or /e/<code>)"; func() string {
		_, _, err := ParseLink("https://www.youtube.com/watch?v=dQw4w9WgXcQ")
		return err.Error()
	}() != got {
		t.Errorf("ErrNotVidara's text")
	}
	if EmbedURL(sampleCode) != "https://vidara.to/e/"+sampleCode || !IsCode(sampleCode) || IsCode("abc") {
		t.Errorf("EmbedURL / IsCode")
	}
}

func TestPageMeta(t *testing.T) {
	for _, c := range []struct{ html, image, title string }{
		{`<title>Watch test</title><meta property="og:image" content="https://i.example/a.jpg">`, "https://i.example/a.jpg", "Watch test"},
		{`<META CONTENT='/t/a.jpg?x=1&amp;y=2' PROPERTY='og:image' /><meta property="og:title" content=" Night  Train "><title>x</title>`, "/t/a.jpg?x=1&y=2", "Night Train"},
		{`<meta name="twitter:image" content="https://i.example/b.png"><meta property="og:image" content="">`, "https://i.example/b.png", ""},
		{`<title>Tom &amp; Jerry</title>`, "", "Tom & Jerry"},
	} {
		image, title := PageMeta([]byte(c.html))
		if image != c.image || title != c.title {
			t.Errorf("%s: %q %q, want %q %q", c.html, image, title, c.image, c.title)
		}
	}
}

// The player's hosts a page names: the /v/ page's <iframe> of this
// video's /e/, the /e/ page's MIRROR, the player's page itself.
func TestPagePlayers(t *testing.T) {
	for _, c := range []struct{ page, html, want string }{
		{"https://vidara.to/v/" + sampleCode, `<iframe src="https://as9u7bgh9.com/e/` + sampleCode + `" width="640"></iframe>`, "https://as9u7bgh9.com"},
		{"https://vidara.to/v/" + sampleCode, `<iframe src='//x9.example/e/` + sampleCode + `?a=1'></iframe><iframe src="https://ads.example/e/` + sampleCode + `x"></iframe>`, "https://x9.example"},
		{"https://vidara.to/v/" + sampleCode, `<iframe src="https://as9u7bgh9.com/v/` + sampleCode + `"></iframe><iframe src="https://other.example/embed/1"></iframe>`, ""},
		{"https://vidara.to/e/" + sampleCode, `<script>var MIRROR = 'https://as9u7bgh9.com/e/` + sampleCode + `';
			var MIRROR_ORIGIN = 'https://as9u7bgh9.com'; fetch("/api/stream")</script>`, "https://as9u7bgh9.com https://vidara.to"},
		{"https://as9u7bgh9.com/e/" + sampleCode, `<script>apiURL="/api/stream"</script>`, "https://as9u7bgh9.com"},
		{"https://vidara.to/v/" + sampleCode, `<h1>test</h1>`, ""},
	} {
		u, _ := url.Parse(c.page)
		if got := strings.Join(PagePlayers([]byte(c.html), u, sampleCode), " "); got != c.want {
			t.Errorf("%s: %q, want %q", c.html, got, c.want)
		}
	}
}
