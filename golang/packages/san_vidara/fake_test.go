package san_vidara

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// The user's sample (2026-11-08): https://vidara.to/v/8SdwOuKAAk92t, as
// Vidara served it that day: its pages name this picture, a 320x132 JPEG;
// its player is on as9u7bgh9.com, whose /api/stream names the master
// playlist on another host, with a token; the best stream is 1920x792 and
// its 46 segments add up to 224.84 seconds.
const (
	sampleImage  = "https://m996yefd.s1q2105.com/thumbnail/H9zWiPbE01/8SdwOuKAAk92t.jpg"
	samplePlayer = "https://as9u7bgh9.com"
	sampleMaster = "https://s8sg150.u9gbsaiobg.com/hls/y0vSuaDi27/master.m3u8"
	sampleToken  = "token=234dc3e5-1794141599-127.0.0.1-e48c2d98"
	// sampleProxyMaster is what vidara.to's own /api/stream names: its
	// token is the front proxy's, so the playlist is not there for us.
	sampleProxyMaster = "https://s8-s251765.97bf1.com/hls/y0vSuaDi27/master.m3u8?token=0f1e-1794141599-186.2.168.5-77aa"
)

var sampleSegments = append([]float64{7.24, 4.92, 3.0, 3.84, 2.84, 3.0}, slices.Repeat([]float64{5.0}, 40)...)

// fake is Vidara served on 127.0.0.1: a page, API answer, playlist or
// picture by host and path. Its client reaches it for any host, as the
// link names it; a host in down does not answer at all.
type fake struct {
	addr  string
	mu    sync.Mutex
	files map[string]file // "host/path"
	down  map[string]bool
	reqs  []req
}

// file is an answer; one with a query answers only a request with that
// query (a stream's token), and 403 to another.
type file struct {
	status int
	typ    string
	body   []byte
	query  string
}

type req struct{ method, key, query, ua, origin, referer, typ, body string }

func newFake(t *testing.T) (*fake, *Client) {
	t.Helper()
	f := &fake{files: map[string]file{}, down: map[string]bool{}}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	f.addr = srv.Listener.Addr().String()
	return f, New(WithHTTPClient(&http.Client{Timeout: 5 * time.Second, Transport: f}))
}

func (f *fake) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	down := f.down[r.URL.Host]
	f.mu.Unlock()
	if down {
		return nil, errors.New("dial tcp: lookup " + r.URL.Host + ": no such host")
	}
	out := r.Clone(r.Context())
	out.Host = r.URL.Host
	out.URL.Scheme, out.URL.Host = "http", f.addr
	res, err := http.DefaultTransport.RoundTrip(out)
	if res != nil {
		res.Request = r
	}
	return res, err
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	key := r.Host + r.URL.Path
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.reqs = append(f.reqs, req{r.Method, key, r.URL.RawQuery, r.UserAgent(), r.Header.Get("Origin"), r.Header.Get("Referer"), r.Header.Get("Content-Type"), string(body)})
	fl, ok := f.files[key]
	f.mu.Unlock()
	switch {
	case !ok:
		http.Error(w, "<title>404</title>", http.StatusNotFound)
		return
	case fl.query != "" && r.URL.RawQuery != fl.query:
		http.Error(w, "<html>403 Forbidden</html>", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", fl.typ)
	w.WriteHeader(fl.status)
	w.Write(fl.body)
}

func key(link string) string {
	return strings.TrimPrefix(strings.TrimPrefix(link, "https://"), "http://")
}

func (f *fake) at(link string, status int, typ string, body []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[key(link)] = file{status: status, typ: typ, body: body}
}

// page serves a video's page: /v/ titled "Watch <title>", /e/ the title
// alone, image as og:image ("" for none), and body.
func (f *fake) page(link, title, image string, body ...string) {
	head := "<title>" + title + "</title>"
	if strings.Contains(link, "/v/") {
		head = "<title>Watch " + title + "</title>"
	}
	if image != "" {
		head += `<meta property="og:image" content="` + image + `">`
	}
	f.at(link, 200, "text/html; charset=utf-8", []byte(`<!DOCTYPE html><html><head>`+head+`</head><body>`+strings.Join(body, "")+`</body></html>`))
}

func (f *fake) playlist(link, query string, lines ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[key(link)] = file{status: 200, typ: "application/vnd.apple.mpegurl", body: []byte(strings.Join(lines, "\n") + "\n"), query: query}
}

func (f *fake) api(player string, answer map[string]any) {
	b, _ := json.Marshal(answer)
	f.at(player+"/api/stream", 200, "application/json", b)
}

func (f *fake) setDown(host string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.down[host] = true
}

func (f *fake) requests() []req {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.reqs)
}

func (f *fake) asked() []string {
	var out []string
	for _, r := range f.requests() {
		out = append(out, r.key)
	}
	return out
}

func (f *fake) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = nil
}

func mediaLines(secs []float64, open bool) []string {
	l := []string{"#EXTM3U", "#EXT-X-VERSION:6", "#EXT-X-TARGETDURATION:8", "#EXT-X-PLAYLIST-TYPE:VOD"}
	for i, s := range secs {
		l = append(l, fmt.Sprintf("#EXTINF:%f,", s), fmt.Sprintf("seg_%03d.woff", i))
	}
	if !open {
		l = append(l, "#EXT-X-ENDLIST")
	}
	return l
}

func testJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{200, 30, 30, 255})
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// sample serves the user's sample: its pages on vidara.to, the player's
// page and /api/stream, vidara.to's /api/stream (whose playlist is not
// there), the master playlist with two streams (the lesser first) and
// their playlists, all needing the token, and the picture.
func (f *fake) sample(t *testing.T) []byte {
	pic := testJPEG(t, 320, 132)
	player := samplePlayer + "/e/" + sampleCode
	f.page("https://vidara.to/v/"+sampleCode, "test", sampleImage, `<iframe src="`+player+`" width="640"></iframe>`)
	f.page("https://vidara.to/e/"+sampleCode, "test", sampleImage, `<script>var MIRROR = '`+player+`';</script>`, `<script>apiURL="/api/stream"</script>`)
	f.page(player, "test", sampleImage, `<script>let apiURL="/api/stream";</script>`)
	f.api(samplePlayer, map[string]any{"default_sub_lang": "English", "filecode": sampleCode, "streaming_url": sampleMaster + "?" + sampleToken,
		"subtitles": nil, "thumbnail": sampleImage, "title": "test"})
	f.api("https://vidara.to", map[string]any{"streaming_url": sampleProxyMaster, "thumbnail": sampleImage, "title": "test"})
	f.playlist(sampleMaster, sampleToken, "#EXTM3U",
		`#EXT-X-STREAM-INF:BANDWIDTH=1500000,AVERAGE-BANDWIDTH=1400000,CODECS="avc1.64001f,mp4a.40.2",RESOLUTION=1280x528,FRAME-RATE=30.000`, "index_1280x528.m3u8",
		`#EXT-X-STREAM-INF:BANDWIDTH=3000000,AVERAGE-BANDWIDTH=2900000,CODECS="avc1.640028,mp4a.40.2",RESOLUTION=1920x792,FRAME-RATE=30.000`, "index_1920x792.m3u8")
	base := strings.TrimSuffix(sampleMaster, "master.m3u8")
	f.playlist(base+"index_1920x792.m3u8", sampleToken, mediaLines(sampleSegments, false)...)
	f.playlist(base+"index_1280x528.m3u8", sampleToken, mediaLines(sampleSegments, false)...)
	f.at(sampleImage, 200, "image/jpeg", pic)
	return pic
}
