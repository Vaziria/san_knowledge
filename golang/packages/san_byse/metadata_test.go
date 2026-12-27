package san_byse

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMetadata(t *testing.T) {
	f, c := newFake(t, 4, 1000)
	m, err := c.Metadata(context.Background(), "https://bysekoze.com/e/pi7r7r29w7e2")
	if err != nil {
		t.Fatal(err)
	}
	dir := "https://" + cdn + "/hls2/01/12633/" + sampleCode + "_x/"
	want := Metadata{Code: sampleCode, EmbedURL: EmbedURL(sampleCode), API: "https://bysekoze.com/api/videos/" + sampleCode,
		Title: foldedTitle, ThumbnailURL: "https://img-place.com/" + sampleCode + ".jpg", Owner: "uploader1",
		Uploaded: time.Date(2026, 11, 29, 20, 51, 30, 0, time.UTC), DownloadAllowed: true,
		SourceURL: dir + "master.m3u8" + token, SourceKind: KindHLS, Quality: "1080p", MimeType: "application/vnd.apple.mpegurl",
		Expires: time.Unix(1795985753+10800, 0), StreamURL: dir + "index-v1-a1.m3u8" + token, Duration: 34.5, Segments: 4,
		Resolution: "568x320", Width: 568, Height: 320, FrameRate: 30, Bitrate: 259263, Codecs: "avc1.4d401e,mp4a.40.2",
		Size: 3386452}
	if !m.Uploaded.Equal(want.Uploaded) || !m.Expires.Equal(want.Expires) {
		t.Errorf("times %v %v", m.Uploaded, m.Expires)
	}
	m.Uploaded, m.Expires, want.Uploaded, want.Expires = time.Time{}, time.Time{}, time.Time{}, time.Time{}
	if m.Notes != nil {
		t.Errorf("Notes = %v", m.Notes)
	}
	if !reflect.DeepEqual(*m, want) {
		t.Errorf("Metadata =\n%+v\nwant\n%+v", *m, want)
	}
	if f.others() != 0 || len(f.requests()) != 0 || !slices.Equal(f.apiCalls(), []string{"bysekoze.com " + sampleCode}) {
		t.Errorf("asked %d other links, %v segments, API %v", f.others(), f.requests(), f.apiCalls())
	}
}

// A source that is a media playlist itself, and an MP4 source (picked over
// a lower HLS one), sized by a one-byte Range.
func TestMetadataMediaAndMP4(t *testing.T) {
	f, c := newFake(t, 3, 1000)
	m, err := c.Metadata(context.Background(), mediaCode)
	if err != nil {
		t.Fatal(err)
	}
	if m.SourceKind != KindHLS || m.StreamURL != m.SourceURL || m.Segments != 3 || m.Duration != 24.5 || m.Height != 1080 || m.Bitrate != 262000 || m.Resolution != "" {
		t.Errorf("media: %+v", m)
	}
	m, err = c.Metadata(context.Background(), "https://bysekoze.com/d/"+mp4Code)
	if err != nil {
		t.Fatal(err)
	}
	if m.SourceKind != KindMP4 || m.Size != 50000 || m.ContentType != "video/mp4" || m.Quality != "360p" || m.Height != 360 ||
		m.StreamURL != m.SourceURL || !strings.HasSuffix(m.SourceURL, "/v/0/"+mp4Code+".mp4"+token) || m.Duration != 101 || m.Notes != nil {
		t.Errorf("mp4: %+v", m)
	}
	if got := f.requests(); !slices.Equal(got, []string{"mp4@bytes=0-0"}) {
		t.Errorf("requests = %v", got)
	}
	// A size that cannot be read is a Note.
	f.status[-1] = 500
	m, err = c.Metadata(context.Background(), mp4Code)
	if err != nil || len(m.Notes) != 1 || !strings.Contains(m.Notes[0], "no size: the MP4 answered 500") || m.Size != 50000 {
		t.Errorf("mp4 500: %+v, %v", m, err)
	}
}

// A link on another of Byse's hosts is asked there when Home's API does
// not answer or says 404 (Home may not know a video its mirror has).
func TestMetadataOrigin(t *testing.T) {
	f, c := newFake(t, 2, 1000)
	m, err := c.Metadata(context.Background(), "https://filemoon.sx/e/"+originCode)
	if err != nil {
		t.Fatal(err)
	}
	if m.API != "https://filemoon.sx/api/videos/"+originCode || m.EmbedURL != "https://bysekoze.com/e/"+originCode {
		t.Errorf("Metadata = %+v", m)
	}
	f.reset()
	m, err = c.Metadata(context.Background(), "https://filemoon.sx/e/"+fallbackCod)
	if err != nil {
		t.Fatalf("home 404, origin has it: %v", err)
	}
	if m.API != "https://filemoon.sx/api/videos/"+fallbackCod ||
		!slices.Equal(f.apiCalls(), []string{"bysekoze.com " + fallbackCod, "filemoon.sx " + fallbackCod}) {
		t.Errorf("fallback: API %s, calls %v", m.API, f.apiCalls())
	}
	f.reset()
	// Gone on both: Home's 404 is the error kept.
	if _, err := c.Metadata(context.Background(), "https://filemoon.sx/e/"+goneCode); !errors.Is(err, ErrNotFound) ||
		!strings.Contains(err.Error(), "bysekoze.com") ||
		!slices.Equal(f.apiCalls(), []string{"bysekoze.com " + goneCode, "filemoon.sx " + goneCode}) {
		t.Errorf("gone: %v, %v", err, f.apiCalls())
	}
	if _, err := c.Metadata(context.Background(), originCode); !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), `503 Service Unavailable "upstream unavailable"`) {
		t.Errorf("home only: %v", err)
	}
}

func TestMetadataErrors(t *testing.T) {
	_, c := newFake(t, 2, 1000)
	for _, tc := range []struct {
		link string
		err  error
		text string
	}{
		{goneCode, ErrNotFound, `answered 404 "video record missing: video not found"`},
		{procCode, ErrProcessing, "still processing: encoding running 42%: Encoding 360p"},
		{premCode, ErrPremium, "premium viewers only"},
		{noPbCode, ErrNoVideo, "gives no playback"},
		{badKeyCode, ErrDecrypt, "AES-GCM"},
		{cryptCode, ErrNoVideo, "encrypted (AES-128)"},
		{"https://example.com/x", ErrNotByse, ""},
		{"no link", ErrBadLink, ""},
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
