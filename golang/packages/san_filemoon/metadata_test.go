package san_filemoon

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestMetadata(t *testing.T) {
	f, c := newFake(t, 4, 1000)
	m, err := c.Metadata(context.Background(), "https://filemoon.org/b5OzdoZW3B8L/embed")
	if err != nil {
		t.Fatal(err)
	}
	base := "https://filemoon.org/en/" + sampleCode
	want := Metadata{Code: sampleCode, EmbedURL: EmbedURL(sampleCode), Player: base + "/embed", FileName: sampleFile, Title: sampleTitle,
		PlaylistURL: base + "/stream?hls=1&x=1", StreamURL: base + "/stream?hls=1&x=1", Duration: 34.5, Segments: 4,
		PreviewVTTURL: base + "/stream?preview=vtt", ThumbnailURL: base + "/stream?preview=poster"}
	if *m != want {
		t.Errorf("Metadata =\n%+v\nwant\n%+v", *m, want)
	}
	if f.others() != 0 || len(f.requests()) != 0 {
		t.Errorf("asked %d other links and %v segments", f.others(), f.requests())
	}
}

// A master playlist: the best stream (the most pixels) is read.
func TestMetadataMaster(t *testing.T) {
	_, c := newFake(t, 3, 1000)
	m, err := c.Metadata(context.Background(), masterCode)
	if err != nil {
		t.Fatal(err)
	}
	if m.StreamURL != "https://filemoon.org/en/"+masterCode+"/hls/720.m3u8" || m.Width != 1280 || m.Height != 720 ||
		m.Bitrate != 2500000 || m.Resolution != "1280x720" || m.Codecs != "avc1.640028,mp4a.40.2" || m.Segments != 3 || m.Duration != 24.5 {
		t.Errorf("Metadata = %+v", m)
	}
}

// An older embed host's link whose code filemoon.org does not have: its
// own /e/ page's packed script names the playlist.
func TestMetadataPacked(t *testing.T) {
	_, c := newFake(t, 2, 1000)
	m, err := c.Metadata(context.Background(), "https://filemoon.sx/e/"+oldCode)
	if err != nil {
		t.Fatal(err)
	}
	if m.Player != "https://filemoon.sx/e/"+oldCode || m.FileName != "old.mp4" || m.Title != "old" ||
		m.PlaylistURL != "https://filemoon.org/en/"+sampleCode+"/stream?hls=1" || m.Segments != 2 {
		t.Errorf("Metadata = %+v", m)
	}
}

func TestMetadataErrors(t *testing.T) {
	_, c := newFake(t, 2, 1000)
	for _, tc := range []struct {
		link string
		err  error
		text string
	}{
		{goneCode, ErrNotFound, "is not there (404)"},
		{"https://filemoon.sx/e/" + goneCode, ErrNotFound, "(404)"},
		{deletedCode, ErrNotFound, `says "File was deleted"`},
		{emptyCode, ErrNoVideo, "names no HLS playlist"},
		{cryptCode, ErrNoVideo, "encrypted (AES-128)"},
		{"https://example.com/x", ErrNotFilemoon, ""},
	} {
		_, err := c.Metadata(context.Background(), tc.link)
		if !errors.Is(err, tc.err) || !strings.Contains(err.Error(), tc.text) {
			t.Errorf("%s: err = %v, want %v with %q", tc.link, err, tc.err, tc.text)
		}
	}
	down := New(WithHTTPClient(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("dial tcp: connection refused")
	})}))
	if _, err := down.Metadata(context.Background(), sampleCode); !errors.Is(err, ErrUnreachable) {
		t.Errorf("down: err = %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
