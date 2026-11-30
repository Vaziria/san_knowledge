package san_mixdrop

import (
	"bytes"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The user's test video (2026-11-30: "remember use this
// https://mixdrop.top/e/7kk6jnjvfd4dkzm for test"): mixdrop.top sends a
// browser to the mirror mxdrop.click; the MP4 is on <server>.mxcontent.net.
const (
	sampleCode  = "7kk6jnjvfd4dkzm"
	sampleTitle = "vidssave.com _눈, 코, 입_ - 태양 (cover) 360P"
	sampleVFile = "760304305e7eacdb1f034ab0fa5d23ca.mp4"
	mirror      = "mxdrop.click"
	cdn         = "n1sxu2vld.mxcontent.net"
)

// packerFunc is the packer's function as MixDrop's page has it.
const packerFunc = `eval(function(p,a,c,k,e,d){e=function(c){return(c<a?'':e(parseInt(c/a)))+((c=c%a)>35?String.fromCharCode(c+29):c.toString(36))};if(!''.replace(/^/,String)){while(c--){d[e(c)]=k[c]||e(c)}k=[function(e){return d[e]}];e=function(){return'\\w+'};c=1};while(c--){if(k[c]){p=p.replace(new RegExp('\\b'+e(c)+'\\b','g'),k[c])}}return p}`

// pack packs src as Dean Edwards' packer does, in base radix: every word
// becomes the number of its keyword, and a keyword that is its own number
// is left "".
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

// playerScript is the player's script as MixDrop's /e/ page sets it,
// before packing; "" values leave that line out.
func playerScript(wurl, poster, vfile, remotesub string) string {
	var b strings.Builder
	if poster != "" {
		fmt.Fprintf(&b, "MDCore.poster=%q;", poster)
	}
	b.WriteString(`MDCore.furl=" ";`)
	if wurl != "" {
		fmt.Fprintf(&b, "MDCore.wurl=%q;", wurl)
	}
	fmt.Fprintf(&b, `MDCore.vfile=%q;MDCore.vserver="n1sxu2vld";MDCore.remotesub=%q;MDCore.chromeInject=0;MDCore.adTagUrl="";MDCore.referrer="";`, vfile, remotesub)
	return b.String()
}

// playerPage is an /e/ page around script.
func playerPage(script string) []byte {
	return []byte("<!DOCTYPE html><html><head><script>MDCore.ref = \"" + sampleCode + "\";</script></head><body><div id=\"videojs\"></div>\r\n<script>\r\n" + script + "\r\n</script>\r\n</body></html>")
}

// filePage is a /f/ page of title.
func filePage(title string) []byte {
	t := html.EscapeString("MixDrop - Watch " + title)
	return []byte(`<html><head><title>` + t + `</title><meta property="og:title" content="` + t + `" /><meta property="og:description" content="" /></head><body><iframe width="100%" src="/e/` + sampleCode + `"></iframe></body></html>`)
}

// sorryPage is how MixDrop says a file is gone.
var sorryPage = []byte(`<html><head><title>MixDrop</title></head><body><h2>WE ARE SORRY</h2><p>We can&#039;t find the file you are looking for.</p></body></html>`)

// video is one video of the fake.
type video struct {
	title string
	data  []byte
	// cuts are where successive answers of the MP4 break off (an absolute
	// offset), one per request until used up.
	cuts []int64
	// ignoreRange answers this many requests 200 with the whole file.
	ignoreRange int
	// extra bytes are sent past the end, without a Content-Length.
	extra int
	// hold: the next answer sends half the file, then waits until the
	// request is given up.
	hold bool
	// delay is waited after each chunk (4 KB) sent.
	delay time.Duration
	// status, when set, answers the MP4 with it.
	status int
	// noTitle makes the /f/ page 500.
	noTitle bool
}

// fake is MixDrop served on 127.0.0.1: Home (mixdrop.top) redirects to the
// mirror, which serves /e/ (a packed script naming the MP4 on cdn with a
// fresh token each time) and /f/; cdn serves the MP4 with Range. Its
// client reaches it for any host.
type fake struct {
	mu     sync.Mutex
	videos map[string]*video
	// tokens is the newest token of each video: the MP4 answers 403 to an
	// older one, as an expired link.
	tokens map[string]int
	embeds int
	ranges []string // the MP4's requests' Range ("" for none)
	radix  int
}

func newFake(t *testing.T) (*fake, *Client) {
	t.Helper()
	f := &fake{videos: map[string]*video{}, tokens: map[string]int{}, radix: 62}
	f.videos[sampleCode] = &video{title: sampleTitle, data: sampleData(200 << 10)}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	addr := strings.TrimPrefix(srv.URL, "http://")
	hc := &http.Client{Transport: rewrite{addr: addr, base: srv.Client().Transport}}
	c := New(WithHTTPClient(hc), WithRetries(3, time.Millisecond), WithStallTimeout(2*time.Second))
	c.every = 0
	return f, c
}

// sampleData is n bytes that differ by offset.
func sampleData(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7 + i/251)
	}
	return b
}

// rewrite sends every request to addr, keeping its Host.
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

// httpDown is a client whose every request fails, as with no network.
var httpDown = http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
	return nil, errors.New("dial tcp: connection refused")
})}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// edit changes the test video.
func (f *fake) edit(change func(*video)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f.videos[sampleCode])
}

func (f *fake) set(code string, v *video) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.videos[code] = v
}

func (f *fake) mp4Ranges() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.ranges...)
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("User-Agent") != UserAgent {
		http.Error(w, "no browser", http.StatusForbidden)
		return
	}
	host, path := r.Host, r.URL.Path
	kind, code, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	switch host {
	case "mixdrop.top":
		if kind == "e" || kind == "f" {
			http.Redirect(w, r, "https://"+mirror+path, http.StatusFound)
			return
		}
	case mirror:
		f.page(w, kind, code)
		return
	case cdn:
		f.mp4(w, r, strings.TrimSuffix(strings.TrimPrefix(path, "/v2/"), ".mp4"))
		return
	}
	http.NotFound(w, r)
}

func (f *fake) page(w http.ResponseWriter, kind, code string) {
	f.mu.Lock()
	v := f.videos[code]
	switch {
	case code == "sorrysorry":
		f.mu.Unlock()
		w.Write(sorryPage)
		return
	case code == "nopacked1":
		f.mu.Unlock()
		w.Write(playerPage("var x = 1;"))
		return
	case code == "unreach500":
		f.mu.Unlock()
		http.Error(w, "oops", http.StatusInternalServerError)
		return
	case v == nil:
		f.mu.Unlock()
		http.NotFound(w, nil)
		return
	}
	switch kind {
	case "e":
		f.embeds++
		f.tokens[code]++
		tok, radix := f.tokens[code], f.radix
		f.mu.Unlock()
		wurl := fmt.Sprintf("//%s/v2/%s.mp4?s=tok%d&e=1796004523&_t=1795986287", cdn, code, tok)
		if code == "nowurl123" {
			wurl = ""
		}
		w.Write(playerPage(pack(playerScript(wurl, "//"+cdn+"/thumbs/"+code+".jpg", sampleVFile, ""), radix)))
	case "f":
		f.mu.Unlock()
		if v.noTitle {
			http.Error(w, "oops", http.StatusInternalServerError)
			return
		}
		w.Write(filePage(v.title))
	default:
		f.mu.Unlock()
		http.NotFound(w, nil)
	}
}

func (f *fake) mp4(w http.ResponseWriter, r *http.Request, code string) {
	f.mu.Lock()
	v := f.videos[code]
	rng := r.Header.Get("Range")
	f.ranges = append(f.ranges, rng)
	if v == nil {
		f.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	if r.URL.Query().Get("s") != "tok"+strconv.Itoa(f.tokens[code]) {
		f.mu.Unlock()
		http.Error(w, "expired", http.StatusForbidden)
		return
	}
	status, data, extra, delay := v.status, v.data, v.extra, v.delay
	ignore := v.ignoreRange > 0
	if ignore {
		v.ignoreRange--
	}
	cut := int64(-1)
	if len(v.cuts) > 0 {
		cut, v.cuts = v.cuts[0], v.cuts[1:]
	}
	hold := v.hold
	v.hold = false
	f.mu.Unlock()
	if status != 0 {
		http.Error(w, http.StatusText(status), status)
		return
	}
	size := int64(len(data))
	start, end := int64(0), size-1
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Accept-Ranges", "bytes")
	code200 := http.StatusOK
	if rng != "" && !ignore {
		a, b, _ := strings.Cut(strings.TrimPrefix(rng, "bytes="), "-")
		start, _ = strconv.ParseInt(a, 10, 64)
		if b != "" {
			end, _ = strconv.ParseInt(b, 10, 64)
		}
		if start >= size {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		end = min(end, size-1)
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
		code200 = http.StatusPartialContent
	}
	body := data[start : end+1]
	if extra > 0 {
		w.WriteHeader(code200)
		w.Write(body)
		w.Write(bytes.Repeat([]byte{1}, extra))
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(code200)
	fl := w.(http.Flusher)
	for off := start; off <= end; {
		n := min(int64(4<<10), end+1-off)
		if cut >= 0 && off+n > cut {
			n = cut - off
		}
		if hold && off+n > size/2 {
			n = size/2 - off
		}
		w.Write(data[off : off+n])
		off += n
		fl.Flush()
		if cut >= 0 && off >= cut {
			panic(http.ErrAbortHandler) // the connection drops
		}
		if hold && off >= size/2 {
			<-r.Context().Done()
			return
		}
		if delay > 0 {
			time.Sleep(delay)
		}
	}
}
