package san_byse

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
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
// https://bysekoze.com/e/pi7r7r29w7e2 for testing"), as its API answered
// that day: the title has two spaces in places, the stream is an HLS
// master playlist on a SprintCDN edge.
const (
	sampleCode  = "pi7r7r29w7e2"
	sampleTitle = "vidssave com  눈, 코, 입  - 태양 (cover) 360P"
	foldedTitle = "vidssave com 눈, 코, 입 - 태양 (cover) 360P"
	mediaCode   = "mediaonly001"
	mp4Code     = "mp4source001"
	procCode    = "encoding0001"
	premCode    = "premium00001"
	noPbCode    = "noplayback01"
	badKeyCode  = "badkey000001"
	cryptCode   = "encrypted001"
	goneCode    = "gonevideo001"
	originCode  = "originonly01"
	fallbackCod = "fallback0001" // Home says 404, the link's own host has it
	cdn         = "edge2-waw-sprintcdn.r66nv9ed.com"
)

// fake is Byse: bysekoze.com's API, filemoon.sx's (answering when Home is
// down for originCode), and the CDN's playlists, segments and MP4.
type fake struct {
	mu sync.Mutex
	// segs are the stream's segments; gen is part of their links, so a new
	// gen is a changed playlist.
	segs [][]byte
	gen  int
	// mp4 is mp4Code's file.
	mp4 []byte
	// cut: segment i (-1: the MP4) sends only that many bytes, once, then
	// the connection ends; ignoreRange answers 200 to a Range; status
	// answers segment i (-1: the MP4) with that status, always.
	cut         map[int]int
	ignoreRange bool
	status      map[int]int
	// block holds segment i's (-1: the MP4's) answer until the request is
	// cancelled; started is told when it is reached.
	block   int
	started chan struct{}
	// reqs are the segment and MP4 requests: "<i>" or "<i>@<range>" ("mp4"
	// for the MP4); apis the API requests ("<host> <code>").
	reqs, apis []string
	// other counts the requests to links that are no API, playlist,
	// segment or MP4 (view, stats, ads ...): none must come.
	other int
}

// newFake starts the fake with n segments of size bytes each.
func newFake(t *testing.T, n, size int) (*fake, *Client) {
	t.Helper()
	f := &fake{cut: map[int]int{}, status: map[int]int{}, block: -2, started: make(chan struct{}, 1)}
	for i := range n {
		f.segs = append(f.segs, segData(i, size))
	}
	f.mp4 = segData(99, 50000)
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
	if size > 0 {
		b[0] = 0x47
	}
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
	case "bysekoze.com", "filemoon.sx":
		f.api(w, r, host)
	case cdn:
		f.cdn(w, r)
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

// token is the CDN links' query, as Byse's: t= token, s= made (Unix), e=
// seconds it holds.
const token = "?t=TOKEN-abc&s=1795985753&e=10800&f=63166506&srv=1050&asn=13335&sp=5500&p=0"

// apiAnswer is the API's answer for code, as on 2026-11-30 with the
// values replaced.
func (f *fake) apiAnswer(code string) (int, map[string]any) {
	base := map[string]any{"id": 63166506, "code": code, "title": sampleTitle, "description": "", "duration_seconds": 101,
		"views": 0, "downloads": 0, "created_at": "2026-11-29T20:51:30Z", "owner_id": 170626, "owner_login": "uploader1",
		"poster_url": "https://img-place.com/" + code + ".jpg", "allowed_countries": "All", "banned_countries": "All",
		"banned_ips": "", "embed_domain_allowed": "", "premium_only": false, "download_allowed": true, "tracks": []any{},
		"cache_status": "hit"}
	hlsSrc := func(link string) map[string]any {
		return map[string]any{"quality": "x", "label": "1080p", "mime_type": "application/vnd.apple.mpegurl", "url": link,
			"bitrate_kbps": 262, "height": 1080, "size_bytes": 3386452}
	}
	master := "https://" + cdn + "/hls2/01/12633/" + code + "_x/master.m3u8" + token
	switch code {
	case sampleCode, originCode, fallbackCod:
		base["playback"] = encrypt(sourcesPayload(hlsSrc(master)), 9)
	case mediaCode:
		base["playback"] = encrypt(sourcesPayload(hlsSrc("https://"+cdn+"/hls2/01/12633/"+code+"_x/index-v1-a1.m3u8"+token)), 3)
	case cryptCode:
		base["playback"] = encrypt(sourcesPayload(hlsSrc("https://"+cdn+"/hls2/01/12633/"+code+"_x/crypt.m3u8"+token)), 20)
	case mp4Code:
		f.mu.Lock()
		gen := f.gen
		f.mu.Unlock()
		base["playback"] = encrypt(sourcesPayload(
			map[string]any{"quality": "n", "label": "360p", "mime_type": "video/mp4", "url": fmt.Sprintf("https://%s/v/%d/%s.mp4%s", cdn, gen, code, token),
				"bitrate_kbps": 400, "height": 360, "size_bytes": 50000},
			map[string]any{"label": "240p", "mime_type": "application/vnd.apple.mpegurl", "url": "https://" + cdn + "/nope/low.m3u8", "height": 240}), 1)
		// The HLS one is lower (no height): the MP4 is picked.
	case badKeyCode:
		pb := encrypt(sourcesPayload(hlsSrc(master)), 9)
		parts := pb["key_parts"].([]string)
		parts[8], parts[21] = parts[21], parts[8] // the halves swapped
		base["playback"] = pb
	case procCode:
		base["processing"] = map[string]any{"locked": true, "encoding": map[string]any{"stage": "encoding", "state": "running",
			"message": "Encoding 360p", "progress": 42.4, "active": true, "queue_position": 0}}
	case premCode:
		base["premium_only"] = true
	case noPbCode:
	default:
		return http.StatusNotFound, map[string]any{"error": "video record missing: video not found"}
	}
	return http.StatusOK, base
}

func (f *fake) api(w http.ResponseWriter, r *http.Request, host string) {
	code, ok := strings.CutPrefix(r.URL.Path, "/api/videos/")
	if !ok || strings.Contains(code, "/") || r.Method != http.MethodGet {
		f.count()
		http.NotFound(w, r)
		return
	}
	f.mu.Lock()
	f.apis = append(f.apis, host+" "+code)
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case host == "bysekoze.com" && code == originCode:
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprint(w, `{"error":"upstream unavailable"}`)
		return
	case host == "bysekoze.com" && code == fallbackCod:
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":"resource not found"}`)
		return
	case host == "filemoon.sx" && code != originCode && code != fallbackCod:
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"error":"access blocked on this domain"}`)
		return
	}
	status, body := f.apiAnswer(code)
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

// sourcesPayload is the plain text of a playback object.
func sourcesPayload(srcs ...map[string]any) map[string]any {
	return map[string]any{"sources": srcs, "tracks": []any{}, "poster_url": "https://img-place.com/p.jpg",
		"generated_at": "2026-11-29T20:55:53.987255687Z", "expires_at": "2026-11-29T21:10:53.987255831Z"}
}

// encrypt makes a playback object as Byse's API does: 30 key parts, of
// which parts version and 31-version (from 1) are the key's halves (16
// bytes each) and the rest 24-byte decoys; AES-256-GCM with a 12-byte IV,
// the tag after the cipher text, all base64url without padding.
func encrypt(payload any, version int) map[string]any {
	plain, err := json.Marshal(payload)
	if err != nil {
		panic(err)
	}
	key := make([]byte, 32)
	rand.Read(key)
	parts := make([]string, 30)
	for i := range parts {
		var b []byte
		switch i + 1 {
		case version:
			b = key[:16]
		case 31 - version:
			b = key[16:]
		default:
			b = make([]byte, 24)
			rand.Read(b)
		}
		parts[i] = base64.RawURLEncoding.EncodeToString(b)
	}
	iv := make([]byte, 12)
	rand.Read(iv)
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	return map[string]any{"algorithm": "AES-256-GCM", "iv": base64.RawURLEncoding.EncodeToString(iv),
		"payload":   base64.RawURLEncoding.EncodeToString(gcm.Seal(nil, iv, plain, nil)),
		"key_parts": parts, "version": strconv.Itoa(version), "expires_at": "2026-11-29T21:10:53.987255831Z"}
}

// cdn serves the playlists, segments and MP4, with Range, cuts, statuses
// and blocks.
func (f *fake) cdn(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if r.URL.Query().Get("t") != "TOKEN-abc" {
		http.Error(w, "invalid or expired token", http.StatusForbidden)
		return
	}
	w.Header().Set("Access-Control-Allow-Origin", "*")
	switch {
	case strings.HasSuffix(p, "/master.m3u8"):
		dir := strings.TrimSuffix(p, "master.m3u8")
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		fmt.Fprintf(w, "#EXTM3U\n#EXT-X-STREAM-INF:PROGRAM-ID=1,BANDWIDTH=120000,RESOLUTION=284x160,FRAME-RATE=30.000,CODECS=\"avc1.4d400c,mp4a.40.2\"\nhttps://%[1]s%[2]sindex-v0-a1.m3u8%[3]s\n"+
			"#EXT-X-STREAM-INF:PROGRAM-ID=1,BANDWIDTH=259263,RESOLUTION=568x320,FRAME-RATE=30.000,CODECS=\"avc1.4d401e,mp4a.40.2\",VIDEO-RANGE=SDR\nhttps://%[1]s%[2]sindex-v1-a1.m3u8%[3]s\n\n"+
			"#EXT-X-I-FRAME-STREAM-INF:BANDWIDTH=12778,RESOLUTION=568x320,CODECS=\"avc1.4d401e\",URI=\"https://%[1]s%[2]siframes-v1-a1.m3u8%[3]s\",VIDEO-RANGE=SDR\n", cdn, dir, token)
	case strings.HasSuffix(p, "/index-v1-a1.m3u8"):
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		fmt.Fprint(w, f.media(strings.TrimSuffix(p, "index-v1-a1.m3u8")))
	case strings.HasSuffix(p, "/crypt.m3u8"):
		fmt.Fprint(w, "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"k\"\n#EXTINF:10,\nseg-1-v1-a1.ts\n#EXT-X-ENDLIST\n")
	case strings.HasSuffix(p, ".ts"):
		name := p[strings.LastIndex(p, "/")+1:]
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "seg-"), "-v1-a1.ts"))
		f.mu.Lock()
		ok := err == nil && n >= 1 && n <= len(f.segs) && strings.Contains(p, fmt.Sprintf("/g%d/", f.gen))
		var data []byte
		if ok {
			data = f.segs[n-1]
		}
		f.mu.Unlock()
		if !ok {
			f.count()
			http.NotFound(w, r)
			return
		}
		f.file(w, r, n-1, strconv.Itoa(n-1), data)
	case strings.HasPrefix(p, "/v/"):
		f.mu.Lock()
		ok := p == fmt.Sprintf("/v/%d/%s.mp4", f.gen, mp4Code)
		data := f.mp4
		f.mu.Unlock()
		if !ok {
			f.count()
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		f.file(w, r, -1, "mp4", data)
	default:
		f.count()
		http.NotFound(w, r)
	}
}

// media is the stream's media playlist (dir is its folder): 10, 10, ...
// then a 4.5 s last segment, numbered from 1 as Byse's are.
func (f *fake) media(dir string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var b strings.Builder
	b.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:16\n#EXT-X-ALLOW-CACHE:YES\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXT-X-VERSION:3\n#EXT-X-MEDIA-SEQUENCE:1\n")
	for i := range f.segs {
		d := "10.000"
		if i == len(f.segs)-1 {
			d = "4.500"
		}
		fmt.Fprintf(&b, "#EXTINF:%s,\nhttps://%s%sg%d/seg-%d-v1-a1.ts%s\n", d, cdn, dir, f.gen, i+1, token)
	}
	b.WriteString("#EXT-X-ENDLIST\n")
	return b.String()
}

// file serves data (segment i, or -1 for the MP4) with Range, cuts,
// statuses and blocks; name is how reqs records it.
func (f *fake) file(w http.ResponseWriter, r *http.Request, i int, name string, data []byte) {
	rng := r.Header.Get("Range")
	f.mu.Lock()
	if rng != "" {
		f.reqs = append(f.reqs, name+"@"+rng)
	} else {
		f.reqs = append(f.reqs, name)
	}
	cut, status, block, ignore := f.cut[i], f.status[i], f.block == i, f.ignoreRange
	delete(f.cut, i)
	f.mu.Unlock()
	if status != 0 {
		http.Error(w, "nope", status)
		return
	}
	start, total := 0, len(data)
	w.Header().Set("Accept-Ranges", "bytes")
	if from, ok := strings.CutPrefix(rng, "bytes="); ok && !ignore {
		a, b, _ := strings.Cut(from, "-")
		start, _ = strconv.Atoi(a)
		end := len(data) - 1
		if b != "" {
			end, _ = strconv.Atoi(b)
		}
		if start >= len(data) {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", len(data)))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		end = min(end, len(data)-1)
		data = data[:end+1]
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
		w.Header().Set("Content-Length", strconv.Itoa(len(data)-start))
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	}
	body := data[start:]
	if block {
		w.Write(body[:len(body)/2])
		w.(http.Flusher).Flush()
		select {
		case f.started <- struct{}{}:
		default:
		}
		<-r.Context().Done()
		return
	}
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

func (f *fake) apiCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.apis...)
}

func (f *fake) others() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.other
}

func (f *fake) reset() {
	f.mu.Lock()
	f.reqs, f.apis = nil, nil
	f.mu.Unlock()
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
		if !strings.Contains(stacks, "san_byse.progressChan") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("a WithProgress goroutine is still running 5s after its end")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
