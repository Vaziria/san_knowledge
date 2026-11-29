package san_vidara

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

var ctx = context.Background()

// streamText is the stream's fields in one line, for comparing.
func streamText(m *Metadata) string {
	return fmt.Sprintf("%v %dx%d %v %d %d %s", m.Duration, m.Width, m.Height, m.FrameRate, m.Bitrate, m.AverageBitrate, m.Codecs)
}

const sampleStream = "224.84 1920x792 30 3000000 2900000 avc1.640028,mp4a.40.2"

// The sample's /v/ page read as a browser, the player's host from its
// <iframe>, its /api/stream asked as the player does, the master playlist
// and the best stream's playlist with the token; then the picture with the
// page as its Referer.
func TestMetadataSample(t *testing.T) {
	f, v := newFake(t)
	pic := f.sample(t)
	m, err := v.Metadata(ctx, "https://vidara.to/v/"+sampleCode)
	if err != nil {
		t.Fatal(err)
	}
	if m.Code != sampleCode || m.EmbedURL != "https://vidara.to/e/"+sampleCode || m.Link != "https://vidara.to/v/"+sampleCode || m.Title != "test" ||
		m.ThumbnailURL != sampleImage || m.ThumbnailReferer != "https://vidara.to/v/"+sampleCode || m.ThumbnailWhy != "" || m.Player != samplePlayer ||
		m.StreamErr != nil || m.PlaylistErr != nil || len(m.Notes) != 0 || len(m.Subtitles) != 0 || m.DefaultSubtitle != "" {
		t.Errorf("%+v", m)
	}
	if got := streamText(m); got != sampleStream {
		t.Errorf("stream %s", got)
	}
	var got []string
	for _, r := range f.requests() {
		got = append(got, strings.TrimSuffix(r.method+" "+r.key+"?"+r.query, "?"))
		if r.ua != UserAgent {
			t.Errorf("%s: User-Agent %q", r.key, r.ua)
		}
	}
	if want := []string{"GET vidara.to/v/" + sampleCode, "POST as9u7bgh9.com/api/stream",
		"GET s8sg150.u9gbsaiobg.com/hls/y0vSuaDi27/master.m3u8?" + sampleToken,
		"GET s8sg150.u9gbsaiobg.com/hls/y0vSuaDi27/index_1920x792.m3u8?" + sampleToken}; !slices.Equal(got, want) {
		t.Errorf("asked\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	reqs := f.requests()
	if api := reqs[1]; api.body != `{"codecs":[],"device":"web","filecode":"8SdwOuKAAk92t"}` || api.typ != "application/json" ||
		api.origin != samplePlayer || api.referer != samplePlayer+"/e/"+sampleCode {
		t.Errorf("api/stream: %+v", api)
	}
	for _, r := range reqs[2:4] {
		if r.origin != samplePlayer || r.referer != samplePlayer+"/" {
			t.Errorf("%s: Origin %q Referer %q", r.key, r.origin, r.referer)
		}
	}

	f.reset()
	p, err := v.Thumbnail(ctx, m.ThumbnailURL, m.ThumbnailReferer)
	if err != nil || !slices.Equal(p.Data, pic) || p.Width != 320 || p.Height != 132 {
		t.Fatalf("Thumbnail: %v %v", p, err)
	}
	if r := f.requests(); len(r) != 1 || r[0].referer != "https://vidara.to/v/"+sampleCode || r[0].ua != UserAgent {
		t.Errorf("picture asked as %+v", r)
	}
}

// Subtitles come as the API gives them, with the default language; the
// API's title wins over the page's.
func TestMetadataSubtitles(t *testing.T) {
	f, v := newFake(t)
	f.sample(t)
	f.api(samplePlayer, map[string]any{"default_sub_lang": "Indonesian", "streaming_url": sampleMaster + "?" + sampleToken,
		"subtitles": []any{map[string]any{"label": "Indonesian", "file": "https://sub.example/id.vtt", "kind": "captions"}, "odd"}, "title": "Night Train"})
	m, err := v.Metadata(ctx, sampleCode)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Subtitles) != 2 || m.Subtitles[0].Label != "Indonesian" || m.Subtitles[0].File != "https://sub.example/id.vtt" ||
		m.Subtitles[0].Raw.(map[string]any)["kind"] != "captions" || m.Subtitles[1].Raw != "odd" || m.DefaultSubtitle != "Indonesian" || m.Title != "Night Train" {
		t.Errorf("%+v", m)
	}
}

// Another of Vidara's domains is read as given (a relative og:image is on
// its site; its MIRROR names the player); a player that does not answer
// gives way to the next, vidara.to's /v/ page and API last, with notes.
func TestMetadataHosts(t *testing.T) {
	f, v := newFake(t)
	f.sample(t)
	f.page("https://vidara.so/e/"+sampleCode, "on so", "/thumbs/so.jpg", `<script>var MIRROR = 'https://pl4y.example/e/`+sampleCode+`';</script>`)
	f.api("https://pl4y.example", map[string]any{"streaming_url": sampleMaster + "?" + sampleToken, "title": "test"})
	m, err := v.Metadata(ctx, "https://vidara.so/e/"+sampleCode)
	if err != nil || m.ThumbnailURL != "https://vidara.so/thumbs/so.jpg" || m.Player != "https://pl4y.example" || m.Duration != 224.84 {
		t.Fatalf("%+v %v", m, err)
	}

	f.setDown("as9u7bgh9.com")
	f.api("https://vidara.to", map[string]any{"streaming_url": sampleMaster + "?" + sampleToken})
	f.reset()
	m, err = v.Metadata(ctx, "https://as9u7bgh9.com/e/"+sampleCode)
	if err != nil || m.ThumbnailURL != sampleImage || m.Duration != 224.84 || m.Player != "https://vidara.to" {
		t.Fatalf("%+v %v", m, err)
	}
	if len(m.Notes) != 2 || !strings.HasPrefix(m.Notes[0], "read https://vidara.to/v/"+sampleCode+" instead: Get \"https://as9u7bgh9.com/e/") ||
		m.Notes[1] != `asked https://vidara.to/api/stream instead: Post "https://as9u7bgh9.com/api/stream": dial tcp: lookup as9u7bgh9.com: no such host` {
		t.Errorf("notes %q", m.Notes)
	}
}

// The front proxy: the player's API refusing leaves vidara.to's, whose
// playlist is not there; no API at all is StreamErr; the playlists failing
// is PlaylistErr; the rest is still given.
func TestMetadataStreamFails(t *testing.T) {
	base := strings.TrimSuffix(sampleMaster, "master.m3u8")
	for _, c := range []struct {
		name              string
		change            func(f *fake)
		stream, streamErr string
		playlistErr       string
	}{
		{"proxy", func(f *fake) { f.at(samplePlayer+"/api/stream", 403, "text/html", nil) },
			"0 0x0 0 0 0 ", "", "the stream's playlist https://s8-s251765.97bf1.com/hls/y0vSuaDi27/master.m3u8 is not there (404)"},
		{"no API", func(f *fake) {
			f.at(samplePlayer+"/api/stream", 404, "application/json", []byte(`{"error":"Video not found"}`))
			f.at("https://vidara.to/api/stream", 200, "application/json", []byte(`{"error":"Video not found"}`))
		}, "0 0x0 0 0 0 ", "https://as9u7bgh9.com/api/stream answered 404 Not Found; https://vidara.to/api/stream gave no stream link (Video not found)", ""},
		{"master is a page", func(f *fake) { f.at(sampleMaster, 200, "text/html", []byte("<html>blocked</html>")) },
			"0 0x0 0 0 0 ", "", "the stream's playlist " + sampleMaster + " is not an HLS playlist"},
		{"stream's playlist gone", func(f *fake) {
			f.mu.Lock()
			delete(f.files, key(base+"index_1920x792.m3u8"))
			f.mu.Unlock()
		}, "0 1920x792 30 3000000 2900000 avc1.640028,mp4a.40.2", "", "the stream's playlist " + base + "index_1920x792.m3u8 is not there (404)"},
		{"live", func(f *fake) {
			f.playlist(base+"index_1920x792.m3u8", sampleToken, mediaLines(sampleSegments, true)...)
		},
			"0 1920x792 30 3000000 2900000 avc1.640028,mp4a.40.2", "", "the stream's playlist " + base + "index_1920x792.m3u8 is not a whole video (no #EXT-X-ENDLIST)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, v := newFake(t)
			f.sample(t)
			c.change(f)
			m, err := v.Metadata(ctx, "https://vidara.to/v/"+sampleCode)
			if err != nil {
				t.Fatal(err)
			}
			if got := streamText(m); got != c.stream {
				t.Errorf("stream %q, want %q", got, c.stream)
			}
			if fmt.Sprint(m.StreamErr) != cmpOr(c.streamErr) || fmt.Sprint(m.PlaylistErr) != cmpOr(c.playlistErr) {
				t.Errorf("StreamErr %v, PlaylistErr %v", m.StreamErr, m.PlaylistErr)
			}
			if m.ThumbnailURL != sampleImage || m.Title != "test" {
				t.Errorf("%+v", m)
			}
		})
	}
}

func cmpOr(s string) string {
	if s == "" {
		return "<nil>"
	}
	return s
}

// A page without og:image: the API's thumbnail, with the player as its
// Referer.
func TestMetadataAPIThumbnail(t *testing.T) {
	f, v := newFake(t)
	f.sample(t)
	f.page("https://vidara.to/v/"+sampleCode, "test", "", `<iframe src="`+samplePlayer+`/e/`+sampleCode+`"></iframe>`)
	m, err := v.Metadata(ctx, sampleCode)
	if err != nil || m.ThumbnailURL != sampleImage || m.ThumbnailReferer != samplePlayer+"/" {
		t.Errorf("%+v %v", m, err)
	}
}

// No video: another player's link (nothing asked), a video gone, a page
// without og:image and no stream (its title still given); Vidara not
// answering; a thumbnail not there, or too large.
func TestMetadataErrors(t *testing.T) {
	f, v := newFake(t)
	f.page("https://vidara.to/v/NoImage1234", "processing", "")
	f.at("https://vidara.to/api/stream", 404, "application/json", []byte(`{"error":"Video not found"}`))
	f.at("https://vidara.to/v/Busy12345678", 503, "text/html", nil)
	f.setDown("as9u7bgh9.com")
	for _, c := range []struct {
		link, title, err, asked string
		is                      error
	}{
		{"https://www.youtube.com/watch?v=dQw4w9WgXcQ", "", "Link https://www.youtube.com/watch?v=dQw4w9WgXcQ is not a Vidara video's link (/v/<code> or /e/<code>)", "", ErrNotVidara},
		{"hello world", "", `Link "hello world": give a Vidara video's link (https://vidara.to/v/8SdwOuKAAk92t), its <iframe> code or its code`, "", ErrBadLink},
		{"https://vidara.so/e/Gone12345678", "", "https://vidara.so/e/Gone12345678 is not there (404); https://vidara.to/v/Gone12345678 is not there (404)",
			"vidara.so/e/Gone12345678 vidara.to/v/Gone12345678", ErrNotFound},
		{"https://vidara.to/v/NoImage1234", "processing", "no thumbnail (https://vidara.to/v/NoImage1234 has no og:image) and no stream (https://vidara.to/api/stream answered 404 Not Found)",
			"vidara.to/v/NoImage1234 vidara.to/api/stream", ErrNotFound},
		{"https://as9u7bgh9.com/e/Busy12345678", "", "Vidara's page of Busy12345678 did not load: Get \"https://as9u7bgh9.com/e/Busy12345678\": dial tcp: lookup as9u7bgh9.com: no such host; https://vidara.to/v/Busy12345678 answered 503 Service Unavailable",
			"vidara.to/v/Busy12345678", ErrUnreachable},
	} {
		f.reset()
		m, err := v.Metadata(ctx, c.link)
		if err == nil || err.Error() != c.err || !errors.Is(err, c.is) || m == nil || m.Title != c.title {
			t.Errorf("%s: %+v %v", c.link, m, err)
		}
		if got := strings.Join(f.asked(), " "); got != c.asked {
			t.Errorf("%s: asked %s", c.link, got)
		}
	}

	f.at("https://img.example/big.jpg", 200, "image/jpeg", make([]byte, 101))
	small := New(WithHTTPClient(v.http), WithThumbnailMax(100))
	for link, want := range map[string]error{"https://img.example/gone.jpg": ErrNotFound, "https://img.example/big.jpg": ErrTooLarge} {
		if _, err := small.Thumbnail(ctx, link, ""); !errors.Is(err, want) {
			t.Errorf("%s: %v", link, err)
		}
	}
	if _, err := small.Thumbnail(ctx, "https://img.example/gone.jpg", ""); err.Error() != "Vidara names the thumbnail https://img.example/gone.jpg, which is not there (404)" {
		t.Errorf("%v", err)
	}
	f.at("https://img.example/busy.jpg", 503, "text/html", nil)
	if _, err := small.Thumbnail(ctx, "https://img.example/busy.jpg", ""); err == nil || err.Error() != "the thumbnail https://img.example/busy.jpg: Vidara's image server answered 503 Service Unavailable" {
		t.Errorf("%v", err)
	}
}
