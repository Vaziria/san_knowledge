package san_filemoon

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The user's test video (2026-11-30: "remember use this video
// https://filemoon.org/b5OzdoZW3B8L/embed for test"): its embed page
// redirects to /en/<code>/embed; its segments are on stream2.filemoon.org.
const (
	sampleCode  = "b5OzdoZW3B8L"
	sampleFile  = "vidssave.com _, , _ - cover 360P.mp4"
	sampleTitle = "vidssave.com _, , _ - cover 360P"
	masterCode  = "MasterVideo01"
	goneCode    = "GoneVideo0001"
	deletedCode = "DeletedVid001"
	emptyCode   = "NoPlaylist001"
	cryptCode   = "Encrypted0001"
	oldCode     = "OldEmbed00001"
	cdn         = "stream2.filemoon.org"
)

// fake is Filemoon: filemoon.org's embed pages and playlists, an older
// embed on filemoon.sx and the segments on stream2.filemoon.org.
type fake struct {
	mu sync.Mutex
	// segs are the stream's segments; gen is part of their links, so a new
	// gen is a changed playlist.
	segs [][]byte
	gen  int
	// cut: segment i sends only that many bytes, once, then the connection
	// ends; ignoreRange answers 200 to a Range; status answers segment i
	// with that status, always.
	cut         map[int]int
	ignoreRange bool
	status      map[int]int
	// block holds segment i's answer until the request is cancelled;
	// started is told when it is reached.
	block   int
	started chan struct{}
	// reqs are the segment requests: "<i>" or "<i>@<range>".
	reqs []string
	// other counts the requests to links that are no page, playlist or
	// segment (session, heartbeat, view ...): none must come.
	other int
}

// newFake starts the fake with n segments of size bytes each.
func newFake(t *testing.T, n, size int) (*fake, *Client) {
	t.Helper()
	f := &fake{cut: map[int]int{}, status: map[int]int{}, block: -1, started: make(chan struct{}, 1)}
	for i := range n {
		f.segs = append(f.segs, segData(i, size))
	}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	addr := strings.TrimPrefix(srv.URL, "http://")
	hc := &http.Client{Transport: rewrite{addr: addr, base: srv.Client().Transport}}
	c := New(WithHTTPClient(hc), WithRetries(3, time.Millisecond), WithStallTimeout(2*time.Second))
	c.every = 0
	c.lookPath = noFFmpeg
	return f, c
}

func noFFmpeg(string) (string, error) { return "", fmt.Errorf("ffmpeg: not on PATH") }

// segData is segment i: MPEG-TS's sync byte, then bytes that differ by
// segment and offset.
func segData(i, size int) []byte {
	b := make([]byte, size)
	for j := range b {
		b[j] = byte(i*31 + j*7 + j/251)
	}
	b[0] = 0x47
	return b
}

// whole is every segment, in order: what the .ts must hold.
func (f *fake) whole() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []byte
	for _, s := range f.segs {
		out = append(out, s...)
	}
	return out
}

// rewrite sends every request to the fake, keeping its Host.
type rewrite struct {
	addr string
	base http.RoundTripper
}

func (r rewrite) RoundTrip(orig *http.Request) (*http.Response, error) {
	req := orig.Clone(orig.Context())
	if req.Host == "" {
		req.Host = req.URL.Host
	}
	req.URL.Scheme, req.URL.Host = "http", r.addr
	res, err := r.base.RoundTrip(req)
	if res != nil {
		res.Request = orig // as a real transport gives it
	}
	return res, err
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	if i := strings.LastIndex(host, ":"); i >= 0 {
		host = host[:i]
	}
	switch host {
	case "filemoon.org":
		f.home(w, r)
	case "filemoon.sx":
		f.old(w, r)
	case cdn:
		f.segment(w, r)
	default:
		f.count()
		http.NotFound(w, r)
	}
}

func (f *fake) count() {
	f.mu.Lock()
	f.other++
	f.mu.Unlock()
}

const notFoundPage = `<!DOCTYPE html><html><head><title>Not Found</title></head><body><div>404</div><div>Not Found</div></body></html>`

// embedPage is filemoon.org's /en/<code>/embed, as on 2026-11-30.
func embedPage(code, title string) string {
	base := "https://filemoon.org/en/" + code
	return fmt.Sprintf(`<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><title>%s</title>
<meta name="csrf-token" content="x"></head><body>
<div id="player" data-filemoon-embed-url="%[2]s/embed" data-filemoon-session-url="%[2]s/stream-session"
 data-filemoon-heartbeat-url="%[2]s/stream-heartbeat" data-filemoon-view-url="%[2]s/view" data-filemoon-view-csrf="tok"
 data-filemoon-watch-url="%[2]s/watch" data-filemoon-paid-url="%[2]s/stream-paid" data-plan-url="https://filemoon.org/api/filemoon-video-ads/plan/%[3]s">
<video data-plyr="play" poster="%[2]s/stream?preview=poster" data-src="%[2]s/stream" data-hls-url="%[2]s/stream?hls=1&amp;x=1"
 data-preview-vtt-url="%[2]s/stream?preview=vtt"></video></div></body></html>`, title, base, code)
}

func (f *fake) home(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) == 2 && parts[1] == "embed" {
		http.Redirect(w, r, "https://filemoon.org/en/"+parts[0]+"/embed", http.StatusFound)
		return
	}
	if len(parts) < 3 || parts[0] != "en" {
		f.count()
		http.NotFound(w, r)
		return
	}
	code := parts[1]
	switch {
	case parts[2] == "embed":
		switch code {
		case sampleCode, masterCode, cryptCode:
			fmt.Fprint(w, embedPage(code, sampleFile))
		case deletedCode:
			fmt.Fprint(w, `<html><head><title>Filemoon</title></head><body><h1>File was deleted</h1></body></html>`)
		case emptyCode:
			fmt.Fprint(w, `<html><head><title>x.mp4</title></head><body><video></video></body></html>`)
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, notFoundPage)
		}
	case parts[2] == "stream" && r.URL.Query().Get("hls") == "1":
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		switch code {
		case masterCode:
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360,CODECS=\"avc1.4d401e,mp4a.40.2\"\nhls/360.m3u8\n"+
				"#EXT-X-STREAM-INF:BANDWIDTH=2500000,RESOLUTION=1280x720,CODECS=\"avc1.640028,mp4a.40.2\"\nhls/720.m3u8\n")
		case cryptCode:
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"k\"\n#EXTINF:10,\nhttps://"+cdn+"/a.ts\n#EXT-X-ENDLIST\n")
		default:
			fmt.Fprint(w, f.media())
		}
	case parts[2] == "hls" && code == masterCode && len(parts) == 4:
		if parts[3] != "720.m3u8" {
			http.Error(w, "wrong stream", http.StatusTeapot)
			return
		}
		fmt.Fprint(w, f.media())
	default:
		f.count()
		http.NotFound(w, r)
	}
}

// media is the stream's media playlist: 10, 10, ... then a 4.5 s last
// segment.
func (f *fake) media() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var b strings.Builder
	b.WriteString("#EXTM3U\n#EXT-X-VERSION:6\n#EXT-X-TARGETDURATION:10\n#EXT-X-MEDIA-SEQUENCE:0\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXT-X-INDEPENDENT-SEGMENTS\n")
	for i := range f.segs {
		d := "10.000000"
		if i == len(f.segs)-1 {
			d = "4.500000"
		}
		fmt.Fprintf(&b, "#EXTINF:%s,\nhttps://%s/uploads/users/u1/hls/v_%d/segment_%05d.ts\n", d, cdn, f.gen, i)
	}
	b.WriteString("#EXT-X-ENDLIST\n")
	return b.String()
}

// old is an older embed host: /e/<code> is a page whose packed script
// names the playlist.
func (f *fake) old(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/e/"+oldCode {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, notFoundPage)
		return
	}
	script := `jwplayer("vplayer").setup({sources:[{file:"https://filemoon.org/en/` + sampleCode + `/stream?hls=1"}],image:"https://img.example/p.jpg"});`
	fmt.Fprintf(w, `<html><head><title>old.mp4</title></head><body><script>%s</script></body></html>`, pack(script, 36))
}

// segment serves the segments, with Range, cuts, statuses and blocks.
func (f *fake) segment(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "segment_"), ".ts"))
	f.mu.Lock()
	if err != nil || n < 0 || n >= len(f.segs) || !strings.Contains(r.URL.Path, fmt.Sprintf("/v_%d/", f.gen)) {
		f.mu.Unlock()
		f.count()
		http.NotFound(w, r)
		return
	}
	rng := r.Header.Get("Range")
	if rng != "" {
		f.reqs = append(f.reqs, fmt.Sprintf("%d@%s", n, rng))
	} else {
		f.reqs = append(f.reqs, strconv.Itoa(n))
	}
	data, cut, status, block, ignore := f.segs[n], f.cut[n], f.status[n], f.block == n, f.ignoreRange
	delete(f.cut, n)
	f.mu.Unlock()
	if status != 0 {
		http.Error(w, "nope", status)
		return
	}
	if block {
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.Write(data[:len(data)/2])
		w.(http.Flusher).Flush()
		select {
		case f.started <- struct{}{}:
		default:
		}
		<-r.Context().Done()
		return
	}
	start := 0
	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Accept-Ranges", "bytes")
	if from, ok := strings.CutPrefix(rng, "bytes="); ok && !ignore {
		start, _ = strconv.Atoi(strings.TrimSuffix(from, "-"))
		if start >= len(data) {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", len(data)))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(data)-1, len(data)))
		w.Header().Set("Content-Length", strconv.Itoa(len(data)-start))
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	}
	body := data[start:]
	if cut > 0 && cut < len(body) {
		// Fewer bytes than Content-Length: the connection ends mid-way.
		w.Write(body[:cut])
		return
	}
	w.Write(body)
}

func (f *fake) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.reqs...)
}

func (f *fake) others() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.other
}

func (f *fake) reset() {
	f.mu.Lock()
	f.reqs = nil
	f.mu.Unlock()
}

// packerFunc is the packer's function as the packed pages have it.
const packerFunc = `eval(function(p,a,c,k,e,d){e=function(c){return(c<a?'':e(parseInt(c/a)))+((c=c%a)>35?String.fromCharCode(c+29):c.toString(36))};if(!''.replace(/^/,String)){while(c--){d[e(c)]=k[c]||e(c)}k=[function(e){return d[e]}];e=function(){return'\\w+'};c=1};while(c--){if(k[c]){p=p.replace(new RegExp('\\b'+e(c)+'\\b','g'),k[c])}}return p}`

// pack packs src as Dean Edwards' packer does, in base radix.
func pack(src string, radix int) string {
	index := map[string]int{}
	var keys []string
	packed := wordRe.ReplaceAllStringFunc(src, func(w string) string {
		i, ok := index[w]
		if !ok {
			i = len(keys)
			index[w] = i
			if w == baseN(i, radix) {
				keys = append(keys, "")
			} else {
				keys = append(keys, w)
			}
		}
		return baseN(i, radix)
	})
	q := strings.NewReplacer(`\`, `\\`, `'`, `\'`, "\n", `\n`).Replace
	return fmt.Sprintf("%s('%s',%d,%d,'%s'.split('|'),0,{}))", packerFunc, q(packed), radix, len(keys), strings.Join(keys, "|"))
}

// all reads ch until it is closed, failing after 20 s.
func all(t *testing.T, ch <-chan *DownloadProgress) (progress []float64, final *DownloadProgress) {
	t.Helper()
	timeout := time.After(20 * time.Second)
	for {
		select {
		case p, ok := <-ch:
			if !ok {
				if final == nil {
					t.Fatal("closed without a final value")
				}
				return progress, final
			}
			if final != nil {
				t.Fatalf("a value after the final one: %+v", p)
			}
			if p.IsCompleted || p.Err != nil {
				final = p
			} else {
				if p.Downloaded != nil {
					t.Errorf("a progress value with Downloaded: %+v", p)
				}
				progress = append(progress, p.Percent)
			}
		case <-timeout:
			t.Fatal("the channel was not closed in 20s")
		}
	}
}

func rising(t *testing.T, progress []float64) {
	t.Helper()
	for i, p := range progress {
		if p < 0 || p >= 100 || (i > 0 && p <= progress[i-1]) {
			t.Errorf("progress %v is not rising below 100", progress)
			return
		}
	}
}

// waitGone fails when a WithProgress goroutine still runs 5 s on.
func waitGone(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		buf := make([]byte, 1<<20)
		stacks := string(buf[:runtime.Stack(buf, true)])
		if !strings.Contains(stacks, "san_filemoon.progressChan") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("a WithProgress goroutine is still running 5s after its end")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
