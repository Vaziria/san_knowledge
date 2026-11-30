package san_dood

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

func TestMetadata(t *testing.T) {
	f := newFake(t, 300_000)
	c := f.client()
	for _, link := range []string{
		goodCode,
		"https://playmogo.com/e/" + goodCode,
		"https://playmogo.com/d/" + goodCode,
		"https://dood.la/e/" + goodCode, // sent on to playmogo.com
		"https://dood.re/e/" + goodCode, // drops: Home is read instead
		`<iframe src="https://dood.la/e/` + goodCode + `"></iframe>`,
	} {
		m, err := c.Metadata(context.Background(), link)
		if err != nil {
			t.Fatalf("%s: %v", link, err)
		}
		if m.Code != goodCode || m.EmbedURL != "https://playmogo.com/e/"+goodCode || m.Host != "playmogo.com" ||
			m.Title != fakeTitle || m.ThumbnailURL != "https://imgds.net/splash/0nfcfjipcjmf1nn3.jpg" ||
			m.Referer != "https://playmogo.com/" || m.Size != 300_000 || m.ContentType != "video/mp4" {
			t.Errorf("%s: %+v", link, m)
		}
		re := regexp.MustCompile(`^https://` + regexp.QuoteMeta(cdnHost) + `/u5kj6ffmpdp3sdgge6oyozicd/0zmyt7i8uk~[A-Za-z0-9]{10}\?token=` + fakeToken + `&expiry=\d{13}$`)
		if !re.MatchString(m.VideoURL) {
			t.Errorf("%s: VideoURL %q", link, m.VideoURL)
		}
	}
	if _, _, bad := f.state(); bad != 0 {
		t.Errorf("%d requests without the right Referer", bad)
	}
}

// Two reads make two different video links (makePlay's random part).
func TestMetadataFreshLink(t *testing.T) {
	f := newFake(t, 1000)
	c := f.client()
	a, err := c.Metadata(context.Background(), goodCode)
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.Metadata(context.Background(), goodCode)
	if err != nil {
		t.Fatal(err)
	}
	if a.VideoURL == b.VideoURL {
		t.Errorf("the same link twice: %s", a.VideoURL)
	}
	if passes, _, _ := f.state(); passes != 2 {
		t.Errorf("passes = %d, want 2", passes)
	}
}

func TestMetadataErrors(t *testing.T) {
	f := newFake(t, 1000)
	c := f.client()
	for _, tc := range []struct {
		link string
		err  error
		says string
	}{
		{missingCode, ErrNotFound, "Video not found"},
		{"https://dood.la/e/" + missingCode, ErrNotFound, "Video not found"},
		{goneCode, ErrNotFound, "404"},
		{nopassCode, ErrNoVideo, "/pass_md5/"},
		{"https://mixdrop.top/e/7kk6jnjvfd4dkzm", ErrNotDood, ""},
		{"nonsense link", ErrBadLink, ""},
	} {
		m, err := c.Metadata(context.Background(), tc.link)
		if m != nil || !errors.Is(err, tc.err) || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %+v, %v; want %v saying %q", tc.link, m, err, tc.err, tc.says)
		}
	}
}

// A page that does not load at all is ErrUnreachable.
func TestMetadataUnreachable(t *testing.T) {
	f := newFake(t, 1000)
	f.srv.Close()
	_, err := f.client().Metadata(context.Background(), goodCode)
	if !errors.Is(err, ErrUnreachable) {
		t.Errorf("err = %v", err)
	}
}

// /pass_md5/ wants the /e/ page as Referer; a video link without
// playmogo.com's Referer is sent away (302), so the probe fails.
func TestReferers(t *testing.T) {
	f := newFake(t, 1000)
	c := f.client()
	p, err := c.player(context.Background(), goodCode, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := c.get(context.Background(), "https://playmogo.com"+p.passPath, "*/*", ""); err != nil {
		t.Fatal(err)
	}
	p.referer = ""
	if err := c.probe(context.Background(), p); !errors.Is(err, ErrNoVideo) || !strings.Contains(err.Error(), "302") {
		t.Errorf("probe without Referer: %v", err)
	}
	if _, _, bad := f.state(); bad != 2 {
		t.Errorf("badReferer = %d, want 2", bad)
	}
	if u, _ := url.Parse(p.videoURL); u.Host != cdnHost {
		t.Errorf("video link %s", p.videoURL)
	}
}
