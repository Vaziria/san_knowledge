package san_lulustream

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	_ "embed"
	"encoding/hex"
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
// https://lplaygo.com/e/z7luhgdsweq7 for test"): lulustream.com/e/<code>
// redirects to lplaygo.com/e/<code>, whose packed script names the master
// playlist on <sub>.tnmr.org; the title is on lulustream.com/<code>.
const (
	sampleCode  = "z7luhgdsweq7"
	sampleTitle = "vidssave com 눈, 코, 입 - 태양 (cover) 360P"
	goneCode    = "gone00000001"
	deletedCode = "deleted00001"
	emptyCode   = "noscript0001"
	plainCode   = "plainjw00001"
	sampleCDN   = "cdntest00001.tnmr.org"
	// sampleToken is the master link's query in testdata/embed_packed.js.
	sampleToken = "t=TESTTOKENaa_bbbbb_cc-TESTx-TESTTOKENdd_eeeee&s=1700000000&e=28800&f=11111111&i=0.3&sp=0"
)

// realPacked is the packed script of the user's test video's /e/ page as
// LuluStream served it on 2026-11-30, its link's token, times, hashes and
// server name replaced.
//
//go:embed testdata/embed_packed.js
var realPacked string

// testKeys are the stream's AES-128 keys.
var testKeys = [][]byte{
	[]byte("0123456789abcdef"),
	[]byte("fedcba9876543210"),
}

// layout is how segment i is encrypted: key -1 for none (METHOD=NONE),
// else testKeys[key]; iv set for an explicit IV attribute.
type layout struct {
	key int
	iv  []byte
}

// fake is LuluStream: lulustream.com's player redirect and file pages,
// lplaygo.com's player pages, and the playlists, keys and segments on
// sampleCDN.
type fake struct {
	mu sync.Mutex
	// segs are the stream's segments as plain MPEG-TS; lay how each is
	// encrypted; gen is part of their links, so a new gen is a changed
	// playlist. seq is the first media sequence number.
	segs [][]byte
	lay  []layout
	gen  int
	seq  int
	// cut: segment i sends only that many bytes, once, then the connection
	// ends; ignoreRange answers 200 to a Range; status answers segment i
	// with that status, always; badKey sends a wrong key that many times.
	cut         map[int]int
	ignoreRange bool
	status      map[int]int
	badKey      int
	// block holds segment i's answer until the request is cancelled;
	// started is told when it is reached.
	block   int
	started chan struct{}
	// reqs are the segment requests: "<i>" or "<i>@<range>"; keys the key
	// requests.
	reqs []string
	keys int
	// other counts the requests to links that are no page, playlist, key
	// or segment (the view counter /dl, captions ...): none must come.
	other int
}

// newFake starts the fake with n segments of size bytes each, all
// encrypted with testKeys[0] and the media sequence as the IV.
func newFake(t *testing.T, n, size int) (*fake, *Client) {
	t.Helper()
	f := &fake{cut: map[int]int{}, status: map[int]int{}, block: -1, started: make(chan struct{}, 1), seq: 1}
	for i := range n {
		f.segs = append(f.segs, segData(i, size))
		f.lay = append(f.lay, layout{key: 0})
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

// encrypt is HLS's AES-128: CBC with PKCS#7 padding.
func encrypt(plain, key, iv []byte) []byte {
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	in := append(append([]byte(nil), plain...), bytes.Repeat([]byte{byte(pad)}, pad)...)
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	out := make([]byte, len(in))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(out, in)
	return out
}

// seqIV is media sequence number n as an IV.
func seqIV(n int) []byte {
	iv := make([]byte, 16)
	for i := 15; i >= 8; i-- {
		iv[i] = byte(n)
		n >>= 8
	}
	return iv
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
	case "lulustream.com":
		f.home(w, r)
	case "lplaygo.com":
		f.player(w, r)
	case sampleCDN:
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

// fileNotFound is lulustream.com/<code> for a video it does not have, as
// on 2026-11-30 (shortened).
const fileNotFound = `<!DOCTYPE html><html><head><title>LuluStream</title></head><body>
<div class="container"><h3>File Not Found</h3><ul><li>The file expired</li><li>The file was deleted by its owner</li>
<li>The file was deleted by administration because it didn&#39;t comply with our Terms of Use</li></ul></div></body></html>`

// playerGone is lplaygo.com/e/<code> for a deleted video, as on 2026-11-30.
const playerGone = `<html><body style="width:100%;height:100%;padding:0;margin:0;background-color: #fff;">
<center>
<div style="position: absolute;top:50%;width:100%;text-align:center;font: 15px Verdana;">File is no longer available as it expired or has been deleted.</div>
</center>

</body></html>`

// filePage is lulustream.com/<code>, as on 2026-11-30 (shortened): the
// title is the <h1>, with doubled spaces.
func filePage(title string) string {
	return `<!DOCTYPE html><html lang="en"><head><title>Loading...</title></head><body>
<div class="video-info"><h1 class="h5">` + title + `</h1><span>1 views</span></div></body></html>`
}

func (f *fake) home(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case len(parts) == 2 && parts[0] == "e":
		http.Redirect(w, r, "https://lplaygo.com/e/"+parts[1], http.StatusFound)
	case len(parts) == 1 && parts[0] == sampleCode:
		fmt.Fprint(w, filePage("vidssave com  눈, 코, 입  - 태양 (cover) 360P"))
	case len(parts) == 1 && (parts[0] == plainCode || parts[0] == "multikey0001"):
		fmt.Fprint(w, filePage("Plain &amp; <b>simple</b>"))
	case len(parts) == 1:
		fmt.Fprint(w, fileNotFound) // 200, as LuluStream answers
	default:
		f.count()
		http.NotFound(w, r)
	}
}

// playerHTML wraps a script as LuluStream's /e/ page does.
func playerHTML(script string) string {
	return `<!DOCTYPE html><html><head><title>Loading...</title></head><body><div id="vplayer"></div>
<script type='text/javascript'>` + script + `</script>
<script>var vvplay;$.get('/dl?op=view&file_code=x')</script></body></html>`
}

// jwScript is a player setup like the real one, naming code's master.
func jwScript(code string) string {
	return `jwplayer("vplayer").setup({sources:[{file:"https://` + sampleCDN + `/hls2/02/04835/` + code + `_h/master.m3u8?` + sampleToken + `"}],` +
		`image:"https://img.lulustream.co/` + code + `_xt.jpg",width:"100%",duration:"44.50",` +
		`tracks:[{file:"/srt/empty.srt",label:"Upload captions",kind:"captions"},{file:"/srt/` + code + `_en.vtt",label:"English",kind:"captions"}],` +
		`logo:{file:"https://lulustream.com/player/jw8/player-logo.svg"}});var player=jwplayer();`
}

func (f *fake) player(w http.ResponseWriter, r *http.Request) {
	code, ok := strings.CutPrefix(r.URL.Path, "/e/")
	if !ok {
		f.count()
		http.NotFound(w, r)
		return
	}
	switch code {
	case sampleCode:
		fmt.Fprint(w, playerHTML(realPacked))
	case "multikey0001", "notitle00001":
		fmt.Fprint(w, playerHTML(pack(jwScript(code), 36)))
	case plainCode:
		fmt.Fprint(w, playerHTML(jwScript(sampleCode))) // not packed
	case deletedCode:
		fmt.Fprint(w, playerGone)
	case emptyCode:
		fmt.Fprint(w, playerHTML(`var x=1;`))
	default:
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, "<html><body>404 Not Found</body></html>")
	}
}

// media is the stream's media playlist, in the real one's form: the key
// before the media sequence, 10, 10, ... then a 4.5 s last segment. A
// layout change between segments writes a new #EXT-X-KEY.
func (f *fake) media(code string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	q := "?" + sampleToken
	base := "https://" + sampleCDN + "/hls2/02/04835/" + code + "_h/"
	keyLine := func(l layout) string {
		if l.key < 0 {
			return "#EXT-X-KEY:METHOD=NONE\n"
		}
		s := fmt.Sprintf(`#EXT-X-KEY:METHOD=AES-128,URI="%sencryption%d.key%s"`, base, l.key, q)
		if l.iv != nil {
			s += ",IV=0x" + strings.ToUpper(hex.EncodeToString(l.iv))
		}
		return s + "\n"
	}
	var b strings.Builder
	b.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:16\n#EXT-X-ALLOW-CACHE:YES\n#EXT-X-PLAYLIST-TYPE:VOD\n")
	if len(f.lay) > 0 {
		b.WriteString(keyLine(f.lay[0]))
	}
	fmt.Fprintf(&b, "#EXT-X-VERSION:3\n#EXT-X-MEDIA-SEQUENCE:%d\n", f.seq)
	for i := range f.segs {
		if i > 0 && (f.lay[i].key != f.lay[i-1].key || !bytes.Equal(f.lay[i].iv, f.lay[i-1].iv)) {
			b.WriteString(keyLine(f.lay[i]))
		}
		d := "10.000"
		if i == len(f.segs)-1 {
			d = "4.500"
		}
		fmt.Fprintf(&b, "#EXTINF:%s,\n%sg%d/seg-%d-v1-a1.ts%s\n", d, base, f.gen, i+f.seq, q)
	}
	b.WriteString("#EXT-X-ENDLIST\n")
	return b.String()
}

// encrypted is segment i as served.
func (f *fake) encrypted(i int) []byte {
	l := f.lay[i]
	if l.key < 0 {
		return f.segs[i]
	}
	iv := l.iv
	if iv == nil {
		iv = seqIV(i + f.seq)
	}
	return encrypt(f.segs[i], testKeys[l.key], iv)
}

// cdn serves the playlists, keys and segments; every link must carry the
// token.
func (f *fake) cdn(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != sampleToken {
		http.Error(w, "token", http.StatusForbidden)
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/hls2/02/04835/")
	dir, file, _ := strings.Cut(rest, "/")
	code, ok2 := strings.CutSuffix(dir, "_h")
	if !ok || !ok2 {
		f.count()
		http.NotFound(w, r)
		return
	}
	switch {
	case file == "master.m3u8":
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		fmt.Fprint(w, "#EXTM3U\n#EXT-X-STREAM-INF:PROGRAM-ID=1,BANDWIDTH=259263,RESOLUTION=568x320,FRAME-RATE=30.000,CODECS=\"avc1.4d401e,mp4a.40.2\",VIDEO-RANGE=SDR\n"+
			"https://"+sampleCDN+"/hls2/02/04835/"+code+"_h/index-v1-a1.m3u8?"+sampleToken+"\n\n")
	case file == "index-v1-a1.m3u8":
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		fmt.Fprint(w, f.media(code))
	case strings.HasPrefix(file, "encryption") && strings.HasSuffix(file, ".key"):
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(file, "encryption"), ".key"))
		if err != nil || n < 0 || n >= len(testKeys) {
			f.count()
			http.NotFound(w, r)
			return
		}
		f.mu.Lock()
		f.keys++
		bad := f.badKey > 0
		if bad {
			f.badKey--
		}
		f.mu.Unlock()
		if bad {
			w.Write([]byte("XXXXXXXXXXXXXXXX"))
			return
		}
		w.Write(testKeys[n])
	default:
		f.segment(w, r, file)
	}
}

// segment serves the segments, with Range, cuts, statuses and blocks.
func (f *fake) segment(w http.ResponseWriter, r *http.Request, file string) {
	g, name, _ := strings.Cut(file, "/")
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "seg-"), "-v1-a1.ts"))
	f.mu.Lock()
	n -= f.seq
	if err != nil || n < 0 || n >= len(f.segs) || g != fmt.Sprintf("g%d", f.gen) {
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
	data, cut, status, block, ignore := f.encrypted(n), f.cut[n], f.status[n], f.block == n, f.ignoreRange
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
	w.Header().Set("Content-Type", "video/MP2T")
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
	f.reqs, f.keys = nil, 0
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
	return fmt.Sprintf("%s('%s',%d,%d,'%s'.split('|')))", packerFunc, q(packed), radix, len(keys), strings.Join(keys, "|"))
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
		if !strings.Contains(stacks, "san_lulustream.progressChan") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("a WithProgress goroutine is still running 5s after its end")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
