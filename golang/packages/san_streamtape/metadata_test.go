package san_streamtape

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestMetadata(t *testing.T) {
	f := newFake(t, 123_456)
	for _, link := range []string{
		"https://streamtape.com/e/" + goodCode + "/",
		goodCode,
		"https://streamtape.com/v/" + goodCode + "/some-name.mp4",
		"https://streamtape.to/e/" + goodCode + "/",  // redirects to streamtape.com
		"https://streamtape.net/e/" + goodCode + "/", // drops: Home is read
		`<iframe src="https://streamtape.com/e/` + goodCode + `/" width="800"></iframe>`,
	} {
		m, err := f.client().Metadata(context.Background(), link)
		if err != nil {
			t.Fatalf("%s: %v", link, err)
		}
		want := Metadata{
			Code: goodCode, EmbedURL: "https://streamtape.com/e/" + goodCode + "/",
			Title: fakeTitle, FileName: fakeFile,
			ThumbnailURL: "https://thumb.tapecontent.net/thumb/" + goodCode + "/kba6b3KzoJTOGMq.jpg",
			GetVideoURL:  wantLink,
			VideoURL:     "https://" + cdnHost + "/radosgw/" + goodCode + "/ZsJdl7pWNcAwtjpE5g5F/vidssave.com+_%EB%88%88.mp4?stream=1",
			Expires:      time.Unix(fakeExpires, 0),
			Size:         123_456, ContentType: "video/mp4",
		}
		if m.Code != want.Code || m.EmbedURL != want.EmbedURL || m.Title != want.Title || m.FileName != want.FileName ||
			m.ThumbnailURL != want.ThumbnailURL || m.GetVideoURL != want.GetVideoURL || m.VideoURL != want.VideoURL ||
			!m.Expires.Equal(want.Expires) || m.Size != want.Size || m.ContentType != want.ContentType || len(m.Notes) != 0 {
			t.Errorf("%s:\n got %+v\nwant %+v", link, *m, want)
		}
	}
	if _, _, decoys, _ := f.state(); decoys != 0 {
		t.Errorf("the decoy token was asked %d times", decoys)
	}
}

func TestMetadataErrors(t *testing.T) {
	f := newFake(t, 1000)
	c := f.client()
	for link, want := range map[string]error{
		goneCode:                                ErrNotFound, // 404, "Video not found!"
		missingCode:                             ErrNotFound, // 200, "Video not found!"
		noscriptCode:                            ErrNoVideo,  // only the decoy <div>s
		decoyjsCode:                             ErrNoVideo,  // get_video sends nowhere
		"https://mixdrop.top/e/7kk6jnjvfd4dkzm": ErrNotStreamtape,
		"hello world":                           ErrBadLink,
	} {
		if m, err := c.Metadata(context.Background(), link); !errors.Is(err, want) || m != nil {
			t.Errorf("%s: %v, %v; want %v", link, m, err, want)
		}
	}
	if _, err := c.Metadata(context.Background(), goneCode); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("gone: %v", err)
	}
	if _, err := c.Metadata(context.Background(), decoyjsCode); err == nil || !strings.Contains(err.Error(), "no Location") {
		t.Errorf("decoy: %v", err)
	}
	if _, _, decoys, _ := f.state(); decoys != 2 {
		t.Errorf("decoys = %d, want 2", decoys)
	}

	// Nothing answers at all.
	down := New(WithHTTPClient(&http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, f.refused)
	}}}))
	if _, err := down.Metadata(context.Background(), goodCode); !errors.Is(err, ErrUnreachable) {
		t.Errorf("down: %v", err)
	}
}

// A video server the network blocks (no connection opens) or refuses is
// no error for Metadata: Size 0 and a Note naming the host and a way
// round, soon.
func TestMetadataServerUnreachable(t *testing.T) {
	for _, host := range []string{blockedHost, refusedHost} {
		f := newFake(t, 1000)
		f.setServer(host)
		start := time.Now()
		m, err := f.client().Metadata(context.Background(), goodCode)
		if err != nil {
			t.Fatalf("%s: %v", host, err)
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("%s: took %s", host, took)
		}
		if m.Size != 0 || m.ContentType != "" || !strings.HasPrefix(m.VideoURL, "https://"+host+"/") || m.Title != fakeTitle {
			t.Errorf("%s: %+v", host, m)
		}
		if len(m.Notes) != 1 || !strings.HasPrefix(m.Notes[0], "no size: Streamtape's video server "+host+" could not be reached") ||
			!strings.Contains(m.Notes[0], "proxy or VPN") {
			t.Errorf("%s: notes %q", host, m.Notes)
		}
	}
}

// pageMeta reads og:title, twitter:title, else a <title> that is not just Streamtape.com.
func TestPageMeta(t *testing.T) {
	for _, c := range []struct{ page, image, title string }{
		{`<meta name="og:title" content="a &amp; b.mp4"><meta name="og:image" content="https://x/y.jpg">`, "https://x/y.jpg", "a & b.mp4"},
		{`<meta property="twitter:title" content="  two   spaces.mkv ">`, "", "two spaces.mkv"},
		{`<title>Streamtape.com</title>`, "", ""},
		{`<title>clip.mp4 at Streamtape.com</title>`, "", "clip.mp4"},
	} {
		image, title := pageMeta([]byte(c.page))
		if image != c.image || title != c.title {
			t.Errorf("pageMeta(%s) = %q, %q", c.page, image, title)
		}
	}
}
