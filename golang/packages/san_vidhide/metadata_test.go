package san_vidhide

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// The sample through hls4 (the player's first choice): the page's data,
// the urlset master's best stream (608x1080, listed second) and its media
// playlist, the file page's title and size; nothing else asked.
func TestMetadata(t *testing.T) {
	f, c := newFake(t, 5, 3000)
	m, err := c.Metadata(context.Background(), "https://vstream.id/embed/dwaulnr37425")
	if err != nil {
		t.Fatal(err)
	}
	want := Metadata{Code: sampleCode, EmbedURL: "https://vstream.id/embed/dwaulnr37425", FileURL: "https://vstream.id/f/dwaulnr37425",
		Page: "https://vstream.id/embed/dwaulnr37425", Title: sampleTitle, Description: sampleDesc,
		ThumbnailURL: "https://pixibay.cc/dwaulnr37425_xt.jpg", FileID: "44093149",
		Source: "hls4", PlaylistURL: hls4Master, StreamURL: strings.Replace(hls4Master, "master.m3u8", "index-f3-v1-a1.m3u8", 1),
		Duration: 44.5, Segments: 5, Resolution: "608x1080", Width: 608, Height: 1080, FrameRate: 30, Bitrate: 1339000,
		Codecs: "avc1.640028,mp4a.40.2", SizeText: "355.3 MB", Size: 372559052}
	if m.Code != want.Code || m.EmbedURL != want.EmbedURL || m.FileURL != want.FileURL || m.Page != want.Page || m.Title != want.Title ||
		m.Description != want.Description || m.ThumbnailURL != want.ThumbnailURL || m.FileID != want.FileID || m.Source != want.Source ||
		m.PlaylistURL != want.PlaylistURL || m.StreamURL != want.StreamURL || !m.Expires.IsZero() || m.Duration != want.Duration ||
		m.Segments != want.Segments || m.Resolution != want.Resolution || m.Width != want.Width || m.Height != want.Height ||
		m.FrameRate != want.FrameRate || m.Bitrate != want.Bitrate || m.Codecs != want.Codecs || m.Encrypted || m.Encryption != "" ||
		m.SizeText != want.SizeText || m.Size != want.Size || m.StreamErr != nil || len(m.Notes) != 0 {
		t.Errorf("Metadata =\n%+v\nwant\n%+v", *m, want)
	}
	names := []string{}
	for _, s := range m.Sources {
		names = append(names, s.Name+" "+s.URL)
		if s.Err != nil {
			t.Errorf("source %s: Err %v", s.Name, s.Err)
		}
	}
	if !slices.Equal(names, []string{"hls4 " + hls4Master, "hls3 " + hls3Master, "hls2 " + hls2Master}) {
		t.Errorf("Sources = %v", names)
	}
	if len(f.requests()) != 0 || f.keys != 0 || !slices.Equal(f.medias, []string{"hls4 index-f3-v1-a1.m3u8"}) {
		t.Errorf("asked segments %v, %d keys, media playlists %v", f.requests(), f.keys, f.medias)
	}
	f.checks(t)
}

// hls4 failing (a slow 504 cut by the source timeout, or a 504, 404, a
// page) falls back to hls3; hls3 failing (403, refused, a connect that
// times out) to hls2, whose token every link carries.
func TestMetadataFallback(t *testing.T) {
	for _, tc := range []struct {
		hls4, hls3, dial3, want string
	}{
		{modeSlow504, mode403, "", "hls2"},
		{mode504, "", dialRefused, "hls2"},
		{mode404, "", dialBlackhole, "hls2"},
		{modeHTML, modeOK, "", "hls3"},
	} {
		f, c := newFake(t, 3, 1000)
		c.source = 300 * time.Millisecond
		f.setMode("hls4", tc.hls4)
		f.setMode("hls3", tc.hls3)
		f.setDial(hls3Host, tc.dial3)
		start := time.Now()
		m, err := c.Metadata(context.Background(), sampleCode)
		if err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took > 3*time.Second {
			t.Errorf("%+v: took %s", tc, took)
		}
		if m.Source != tc.want || m.StreamErr != nil || m.Segments != 3 || m.Height != 1080 {
			t.Errorf("%+v: Source %q, StreamErr %v, Metadata %+v", tc, m.Source, m.StreamErr, m)
		}
		for i, s := range m.Sources {
			tried := i < slices.IndexFunc(m.Sources, func(s Source) bool { return s.Name == tc.want })
			if (s.Err != nil) != tried {
				t.Errorf("%+v: source %s Err %v", tc, s.Name, s.Err)
			}
		}
		if tc.want == "hls2" && (m.PlaylistURL != hls2Master || !m.Expires.Equal(time.Unix(1700000000+129600, 0))) {
			t.Errorf("hls2: %s, expires %s", m.PlaylistURL, m.Expires)
		}
		f.checks(t)
	}
}

// No source answering (Cloudflare's 504 after a long wait, the 403 of a
// blocked zone, a CDN whose connections never open, as on 2026-12-02):
// the page's data with StreamErr ErrUnreachable naming each source's
// reason, in bounded time.
func TestMetadataNoSource(t *testing.T) {
	f, c := newFake(t, 3, 1000)
	c.source = 300 * time.Millisecond
	f.setMode("hls4", modeSlow504)
	f.setMode("hls3", mode403)
	f.setDial(hls2Host, dialBlackhole)
	start := time.Now()
	m, err := c.Metadata(context.Background(), "https://vstream.id/embed/dwaulnr37425")
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("took %s", took)
	}
	if !errors.Is(m.StreamErr, ErrUnreachable) {
		t.Fatalf("StreamErr = %v", m.StreamErr)
	}
	for _, want := range []string{"hls4: https://vstream.id/stream/", "gave no playlist in 300ms", "hls3: https://" + hls3Host,
		"answered 403 Forbidden", "hls2: https://" + hls2Host + "/hls2/01/08818/dwaulnr37425_,l,n,h,.urlset/master.m3u8 did not load",
		"i/o timeout", "proxy or VPN"} {
		if !strings.Contains(m.StreamErr.Error(), want) {
			t.Errorf("StreamErr %q lacks %q", m.StreamErr, want)
		}
	}
	if strings.Contains(m.StreamErr.Error(), "TESTTOKEN") {
		t.Errorf("StreamErr shows the token: %v", m.StreamErr)
	}
	if m.Title != sampleTitle || m.ThumbnailURL == "" || m.FileID != "44093149" || m.Duration != 2208.78 || m.SizeText != "355.3 MB" ||
		m.Source != "" || m.StreamURL != "" || m.Segments != 0 || len(m.Sources) != 3 {
		t.Errorf("Metadata = %+v", m)
	}
	for _, s := range m.Sources {
		if !errors.Is(s.Err, ErrUnreachable) {
			t.Errorf("source %s: Err %v", s.Name, s.Err)
		}
	}

	// Every source 404: ErrNotFound; 404 and a page that is no playlist:
	// ErrNoVideo.
	for want, modes := range map[error][3]string{ErrNotFound: {mode404, mode404, mode404}, ErrNoVideo: {mode404, modeHTML, mode404}} {
		f, c := newFake(t, 3, 1000)
		f.setMode("hls4", modes[0])
		f.setMode("hls3", modes[1])
		f.setMode("hls2", modes[2])
		m, err := c.Metadata(context.Background(), sampleCode)
		if err != nil || !errors.Is(m.StreamErr, want) || errors.Is(m.StreamErr, ErrUnreachable) {
			t.Errorf("%v: err %v, StreamErr %v", modes, err, m.StreamErr)
		}
	}
}

// A page that is not packed (its source a string), and links as a JS
// object that is no JSON.
func TestMetadataOtherPages(t *testing.T) {
	f, c := newFake(t, 2, 1000)
	m, err := c.Metadata(context.Background(), "https://vidhidepro.com/v/"+plainCode)
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != "Plain & simple" || m.Description != "Plainsimple" || m.Source != "file" || m.Segments != 2 || m.Duration != 14.5 ||
		m.Page != "https://vidhidepro.com/embed/"+plainCode || m.FileURL != "https://vidhidepro.com/f/"+plainCode {
		t.Errorf("plain: %+v", m)
	}
	m, err = c.Metadata(context.Background(), onlyCode)
	if err != nil {
		t.Fatal(err)
	}
	if m.Source != "hls2" || len(m.Sources) != 1 || m.Title != sampleTitle || m.StreamErr != nil {
		t.Errorf("only hls2: %+v", m)
	}
	f.checks(t)
}

func TestMetadataErrors(t *testing.T) {
	_, c := newFake(t, 2, 1000)
	for link, want := range map[string]error{
		goneCode:                              ErrNotFound,
		missingCode:                           ErrNotFound,
		emptyCode:                             ErrNoVideo,
		"https://filelions.to/v/dwaulnr37425": ErrNotVidHide,
		"not a link":                          ErrBadLink,
	} {
		m, err := c.Metadata(context.Background(), link)
		if !errors.Is(err, want) || m != nil {
			t.Errorf("%s: err = %v, want %v", link, err, want)
		}
	}
	_, err := c.Metadata(context.Background(), "https://vstream.id/embed/"+goneCode)
	if err == nil || !strings.Contains(err.Error(), "File is no longer available as it expired or has been deleted.") {
		t.Errorf("gone: %v", err)
	}
	// Nothing answers: ErrUnreachable.
	dead := New(WithHTTPClient(&http.Client{Transport: deadTransport{}}))
	if _, err := dead.Metadata(context.Background(), sampleCode); !errors.Is(err, ErrUnreachable) {
		t.Errorf("dead: %v", err)
	}
	// A cancelled ctx: ctx's error, not a StreamErr.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Metadata(ctx, sampleCode); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

// A file page that does not load leaves a Note and the description as
// the title.
func TestMetadataNoFilePage(t *testing.T) {
	_, c := newFake(t, 2, 1000)
	m, err := c.Metadata(context.Background(), notitleCode)
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != sampleDesc || m.SizeText != "" || len(m.Notes) != 1 || !strings.Contains(m.Notes[0], "answered 404") {
		t.Errorf("title %q, size %q, notes %q", m.Title, m.SizeText, m.Notes)
	}
}

// The default client bounds a connection's opening and an answer's start.
func TestNewDefaultClient(t *testing.T) {
	c := New()
	tr, ok := c.http.Transport.(*http.Transport)
	if !ok || tr.DialContext == nil || tr.ResponseHeaderTimeout != DefaultTimeout || tr.Proxy == nil || c.source != DefaultSourceTimeout {
		t.Errorf("transport %+v, source %s", c.http.Transport, c.source)
	}
}

type deadTransport struct{}

func (deadTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("dial tcp: no network")
}
