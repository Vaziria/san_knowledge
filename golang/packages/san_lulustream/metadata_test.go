package san_lulustream

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMetadata(t *testing.T) {
	f, c := newFake(t, 5, 3000)
	m, err := c.Metadata(context.Background(), "https://lplaygo.com/e/z7luhgdsweq7")
	if err != nil {
		t.Fatal(err)
	}
	master := "https://" + sampleCDN + "/hls2/02/04835/z7luhgdsweq7_h/master.m3u8?" + sampleToken
	want := Metadata{Code: sampleCode, EmbedURL: "https://lulustream.com/e/z7luhgdsweq7", FileURL: "https://lulustream.com/z7luhgdsweq7",
		Player: "https://lplaygo.com/e/z7luhgdsweq7", Title: sampleTitle, ThumbnailURL: "https://img.lulustream.co/z7luhgdsweq7_xt.jpg",
		PlaylistURL: master, StreamURL: strings.Replace(master, "master.m3u8", "index-v1-a1.m3u8", 1), Expires: time.Unix(1700028800, 0),
		Duration: 44.5, Segments: 5, Resolution: "568x320", Width: 568, Height: 320, FrameRate: 30, Bitrate: 259263,
		Codecs: "avc1.4d401e,mp4a.40.2", Encrypted: true, Encryption: "AES-128"}
	if m.Code != want.Code || m.EmbedURL != want.EmbedURL || m.FileURL != want.FileURL || m.Player != want.Player || m.Title != want.Title ||
		m.ThumbnailURL != want.ThumbnailURL || m.PlaylistURL != want.PlaylistURL || m.StreamURL != want.StreamURL || !m.Expires.Equal(want.Expires) ||
		m.Duration != want.Duration || m.Segments != want.Segments || m.Resolution != want.Resolution || m.Width != want.Width ||
		m.Height != want.Height || m.FrameRate != want.FrameRate || m.Bitrate != want.Bitrate || m.Codecs != want.Codecs ||
		m.Encrypted != want.Encrypted || m.Encryption != want.Encryption || len(m.Subtitles) != 0 || len(m.Notes) != 0 {
		t.Errorf("Metadata =\n%+v\nwant\n%+v", *m, want)
	}
	if len(f.requests()) != 0 || f.keys != 0 || f.others() != 0 {
		t.Errorf("asked segments %v, %d keys, %d other links", f.requests(), f.keys, f.others())
	}
}

// A player page that is not packed, a title with tags and entities, a
// subtitle track.
func TestMetadataPlain(t *testing.T) {
	_, c := newFake(t, 2, 1000)
	m, err := c.Metadata(context.Background(), plainCode)
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != "Plain & simple" || m.Segments != 2 || m.Duration != 14.5 || !slices.Equal(m.Subtitles, []string{"https://lplaygo.com/srt/" + sampleCode + "_en.vtt"}) {
		t.Errorf("Metadata = %+v", m)
	}
}

func TestMetadataErrors(t *testing.T) {
	_, c := newFake(t, 2, 1000)
	for link, want := range map[string]error{
		goneCode:                              ErrNotFound,
		deletedCode:                           ErrNotFound,
		emptyCode:                             ErrNoVideo,
		"https://mixdrop.top/e/z7luhgdsweq7":  ErrNotLulustream,
		"not a link":                          ErrBadLink,
		"https://lulustream.com/e/Z7LUHGDSWE": ErrNotLulustream,
	} {
		_, err := c.Metadata(context.Background(), link)
		if !errors.Is(err, want) {
			t.Errorf("%s: err = %v, want %v", link, err, want)
		}
	}
	_, err := c.Metadata(context.Background(), deletedCode)
	if err == nil || !strings.Contains(err.Error(), "File is no longer available as it expired or has been deleted.") {
		t.Errorf("deleted: %v", err)
	}
	// Nothing answers: ErrUnreachable.
	dead := New(WithHTTPClient(&httpDead))
	if _, err := dead.Metadata(context.Background(), sampleCode); !errors.Is(err, ErrUnreachable) {
		t.Errorf("dead: %v", err)
	}
}

// A file page that says the file is not there leaves a Note and the code
// as the title.
func TestMetadataNoTitle(t *testing.T) {
	_, c := newFake(t, 2, 1000)
	m, err := c.Metadata(context.Background(), "notitle00001")
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != "notitle00001" || len(m.Notes) != 1 || !strings.Contains(m.Notes[0], "says the file is not there") {
		t.Errorf("title %q, notes %q", m.Title, m.Notes)
	}
	if got := PageTitle([]byte(fileNotFound)); got != "" {
		t.Errorf("PageTitle(not found) = %q", got)
	}
	if got := PageTitle([]byte(`<title>Loading...</title><h1 class="h5">  a &amp;  b </h1>`)); got != "a & b" {
		t.Errorf("PageTitle = %q", got)
	}
	if got := PageTitle([]byte(`<title>Loading...</title>`)); got != "" {
		t.Errorf("PageTitle(loading) = %q", got)
	}
}

// httpDead is a client whose every request fails, as with no network.
var httpDead = http.Client{Transport: deadTransport{}}

type deadTransport struct{}

func (deadTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("dial tcp: no network")
}
