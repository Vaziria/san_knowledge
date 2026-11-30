package san_mixdrop

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// Home's /e/ redirects to the mirror, whose packed script names the MP4;
// the mirror's /f/ gives the title; a one-byte Range request the size.
func TestMetadata(t *testing.T) {
	f, c := newFake(t)
	for _, radix := range []int{10, 36, 62} {
		f.radix = radix
		m, err := c.Metadata(context.Background(), "https://mixdrop.co/f/"+sampleCode)
		if err != nil {
			t.Fatal(err)
		}
		want := Metadata{Code: sampleCode, EmbedURL: "https://mixdrop.top/e/" + sampleCode, FileURL: "https://mixdrop.top/f/" + sampleCode,
			Player: "https://mxdrop.click/e/" + sampleCode, Title: sampleTitle, ThumbnailURL: "https://" + cdn + "/thumbs/" + sampleCode + ".jpg",
			FileName: sampleVFile, Size: 200 << 10, ContentType: "video/mp4", Expires: time.Unix(1796004523, 0)}
		if !strings.HasPrefix(m.VideoURL, "https://"+cdn+"/v2/"+sampleCode+".mp4?s=tok") {
			t.Errorf("VideoURL = %s", m.VideoURL)
		}
		m.VideoURL = ""
		if !m.Expires.Equal(want.Expires) {
			t.Errorf("Expires = %v", m.Expires)
		}
		m.Expires = want.Expires
		if !equalMeta(*m, want) {
			t.Errorf("radix %d: metadata\n%+v\nwant\n%+v", radix, *m, want)
		}
	}
	if r := f.mp4Ranges(); len(r) != 3 || r[0] != "bytes=0-0" {
		t.Errorf("ranges = %q", r)
	}
}

func equalMeta(a, b Metadata) bool {
	return a.Code == b.Code && a.EmbedURL == b.EmbedURL && a.FileURL == b.FileURL && a.Player == b.Player && a.Title == b.Title &&
		a.ThumbnailURL == b.ThumbnailURL && a.VideoURL == b.VideoURL && a.Expires.Equal(b.Expires) && a.FileName == b.FileName &&
		a.Size == b.Size && a.ContentType == b.ContentType && slices.Equal(a.Subtitles, b.Subtitles) && slices.Equal(a.Notes, b.Notes)
}

// The title's and the size's failures are notes; the title falls back to
// MixDrop's file name.
func TestMetadataNotes(t *testing.T) {
	f, c := newFake(t)
	f.set(sampleCode, &video{noTitle: true, status: 503})
	m, err := c.Metadata(context.Background(), sampleCode)
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != sampleVFile || m.Size != 0 || len(m.Notes) != 2 || !strings.HasPrefix(m.Notes[0], "no title: https://mxdrop.click/f/"+sampleCode+" answered 500") || !strings.Contains(m.Notes[1], "no size: the video answered 503") {
		t.Errorf("metadata = %+v", m)
	}
}

// A video MixDrop does not have, a player page without the video's link,
// a page that does not load, another site's link.
func TestMetadataErrors(t *testing.T) {
	f, c := newFake(t)
	f.set("nowurl123", &video{title: "x"})
	for _, tc := range []struct {
		link, want string
		kind       error
	}{
		{"missing404", "MixDrop has no video missing404: https://mxdrop.click/e/missing404 is not there (404)", ErrNotFound},
		{"sorrysorry", `MixDrop has no video sorrysorry: https://mxdrop.click/e/sorrysorry says "WE ARE SORRY"`, ErrNotFound},
		{"nopacked1", "MixDrop's player page https://mxdrop.click/e/nopacked1 has no packed script with the video's link", ErrNoVideo},
		{"nowurl123", "MixDrop's player page https://mxdrop.click/e/nowurl123 sets no video link (MDCore.wurl)", ErrNoVideo},
		{"unreach500", "MixDrop's player page https://mxdrop.click/e/unreach500 answered 500 Internal Server Error", ErrUnreachable},
		{"https://vidara.to/e/" + sampleCode, "is not a MixDrop video's link", ErrNotMixDrop},
	} {
		_, err := c.Metadata(context.Background(), tc.link)
		if err == nil || !strings.Contains(err.Error(), tc.want) || !errors.Is(err, tc.kind) {
			t.Errorf("%s: %v, want %q (%v)", tc.link, err, tc.want, tc.kind)
		}
	}
	// Only the sorry page's text, without the packed script, says gone.
	if !notFoundRe.MatchString("We can't find the file you are looking for") || !notFoundRe.MatchString("File was deleted") || notFoundRe.MatchString("MixDrop - Watch my file") {
		t.Error("notFoundRe")
	}
}

// Nothing answering at all is ErrUnreachable.
func TestMetadataUnreachable(t *testing.T) {
	c := New(WithHTTPClient(&httpDown))
	_, err := c.Metadata(context.Background(), sampleCode)
	if !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "MixDrop's player page https://mixdrop.top/e/"+sampleCode+" did not load") {
		t.Errorf("err = %v", err)
	}
}

func TestPageTitle(t *testing.T) {
	for in, want := range map[string]string{
		string(filePage(sampleTitle)):                               sampleTitle,
		`<title>MixDrop - Watch  A &amp; B </title>`:                "A & B",
		`<meta content="MixDrop - Something" property="og:title">`:  "Something",
		`<title>MixDrop</title>`:                                    "",
		`<meta property="og:title" content=""><title>Other</title>`: "Other",
		`<html>no title</html>`:                                     "",
	} {
		if got := PageTitle([]byte(in)); got != want {
			t.Errorf("PageTitle(%.60q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseContentRange(t *testing.T) {
	for in, want := range map[string][4]int64{
		"bytes 0-1023/3331794": {0, 1023, 3331794, 1},
		"bytes 5-9/*":          {5, 9, -1, 1},
		"bytes */100":          {-1, -1, 100, 1},
		"bytes 9-5/100":        {0, 0, 0, 0},
		"bytes 0-100/100":      {0, 0, 0, 0},
		"items 0-1/2":          {0, 0, 0, 0},
		"bytes x-1/2":          {0, 0, 0, 0},
		"":                     {0, 0, 0, 0},
	} {
		s, e, tot, ok := parseContentRange(in)
		if got := [4]int64{s, e, tot, map[bool]int64{true: 1}[ok]}; got != want {
			t.Errorf("%q: %v, want %v", in, got, want)
		}
	}
}
