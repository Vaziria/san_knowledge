package san_dood

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The fake DoodStream's codes: good has the video; missing gets the "Video
// not found" page; gone is 404; nopass has a page without /pass_md5/.
const (
	goodCode    = "3t0o9cjemndd"
	missingCode = "zzzzzzzzzzzz"
	goneCode    = "gone00000000"
	nopassCode  = "nopass000000"
	fakeToken   = "g7xfqlgbwvbz8a7p8snocvke"
	fakeTitle   = `Test: "clip" 360P`
	cdnHost     = "mx273o.cloudatacdn.com"
)

// fake is a DoodStream on 127.0.0.1 (TLS): every host name is dialled to
// it, and it answers by Host. playmogo.com is the player site; dood.la
// sends /e/ on to playmogo.com; dood.re drops every connection; the CDN
// host serves the MP4, only with playmogo.com's Referer.
type fake struct {
	srv   *httptest.Server
	video []byte

	mu sync.Mutex
	// passes counts /pass_md5/ answers; ranges are the CDN's Range headers
	// (excluding the 0-0 probes); badReferer counts refused requests.
	passes     int
	ranges     []string
	badReferer int
	// cuts is how many CDN answers still drop the connection after
	// cutAfter bytes; hangs how many hang after cutAfter bytes until the
	// client goes.
	cuts, hangs int
	cutAfter    int64
	// ignoreRange answers 200 with the whole video to every Range;
	// lieTotal is the Content-Range total given from the second answer on
	// (0: the real one); overflow sends 100 bytes more than it says.
	ignoreRange bool
	lieTotal    int64
	overflow    bool
	answers     int
	// chunk and pause slow the CDN down: chunk bytes, then pause.
	chunk int
	pause time.Duration
	// hung is closed when a hanging answer has sent its bytes.
	hung chan struct{}
}

func newFake(t *testing.T, size int) *fake {
	t.Helper()
	f := &fake{video: make([]byte, size), hung: make(chan struct{}, 16)}
	for i := range f.video {
		f.video[i] = byte(i*7 + i/251)
	}
	f.srv = httptest.NewUnstartedServer(http.HandlerFunc(f.serve))
	f.srv.StartTLS()
	t.Cleanup(f.srv.Close)
	return f
}

// client is a Client whose every connection goes to the fake, with no
// waits between progress values and short retry waits.
func (f *fake) client(opts ...Option) *Client {
	addr := f.srv.Listener.Addr().String()
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}
	c := New(append([]Option{WithHTTPClient(&http.Client{Transport: tr}), WithRetries(3, 5*time.Millisecond)}, opts...)...)
	c.every = 0
	return c
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	switch {
	case host == "dood.re":
		panic(http.ErrAbortHandler)
	case host == "dood.la":
		http.Redirect(w, r, "https://playmogo.com"+r.URL.Path, http.StatusMovedPermanently)
	case host == "playmogo.com":
		f.player(w, r)
	case host == cdnHost:
		f.cdn(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (f *fake) player(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	switch {
	case p == "/e/"+goodCode:
		fmt.Fprintf(w, `<html><head><title>Test: &quot;clip&quot; 360P - DoodStream</title>
<meta name="og:image" content="https://imgds.net/splash/0nfcfjipcjmf1nn3.jpg"></head><body>
<div class="d-none"><h1>Not Found</h1><p>video you are looking for is not found.</p></div>
<script>$.get('/pass_md5/292602473-104-28-1795983014-e15d147278c7692bcc24e185a600669a/%s', function(data) { dsplayer.src(data + makePlay()); });
function makePlay() { for (var a = "", t = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789", n = t.length, o = 0; 10 > o; o++) a += t.charAt(Math.floor(Math.random() * n)); return a + "?token=%s&expiry=" + Date.now(); }</script>
</body></html>`, fakeToken, fakeToken)
	case p == "/e/"+missingCode:
		fmt.Fprint(w, `<!doctype html><html><head><title>Video not found | DoodStream</title></head><body><h1>Not Found</h1><p>video you are looking for is not found.</p></body></html>`)
	case p == "/e/"+nopassCode:
		fmt.Fprint(w, `<html><head><title>Something - DoodStream</title></head><body>no player here</body></html>`)
	case strings.HasPrefix(p, "/pass_md5/") && strings.HasSuffix(p, "/"+fakeToken):
		if r.Header.Get("Referer") != "https://playmogo.com/e/"+goodCode {
			f.mu.Lock()
			f.badReferer++
			f.mu.Unlock()
			http.Error(w, "RELOAD", http.StatusForbidden)
			return
		}
		f.mu.Lock()
		f.passes++
		f.mu.Unlock()
		fmt.Fprintf(w, "https://%s/u5kj6ffmpdp3sdgge6oyozicd/0zmyt7i8uk~", cdnHost)
	default:
		http.NotFound(w, r)
	}
}

func (f *fake) cdn(w http.ResponseWriter, r *http.Request) {
	name, ok := strings.CutPrefix(r.URL.Path, "/u5kj6ffmpdp3sdgge6oyozicd/0zmyt7i8uk~")
	q := r.URL.Query()
	if _, err := strconv.ParseInt(q.Get("expiry"), 10, 64); !ok || len(name) != 10 || q.Get("token") != fakeToken || err != nil {
		http.Error(w, "bad link", http.StatusForbidden)
		return
	}
	if r.Header.Get("Referer") != "https://playmogo.com/" {
		f.mu.Lock()
		f.badReferer++
		f.mu.Unlock()
		http.Redirect(w, r, "https://"+cdnHost+"/blocked", http.StatusFound)
		return
	}
	size := int64(len(f.video))
	rng := r.Header.Get("Range")
	if rng == "bytes=0-0" {
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-0/%d", size))
		w.Header().Set("Content-Length", "1")
		w.WriteHeader(http.StatusPartialContent)
		w.Write(f.video[:1])
		return
	}
	f.mu.Lock()
	f.ranges = append(f.ranges, rng)
	f.answers++
	total := size
	if f.lieTotal > 0 && f.answers > 1 {
		total = f.lieTotal
	}
	cut, hang := f.cuts > 0, f.cuts == 0 && f.hangs > 0
	if cut {
		f.cuts--
	} else if hang {
		f.hangs--
	}
	cutAfter, ignore, overflow, chunk, pause := f.cutAfter, f.ignoreRange, f.overflow, f.chunk, f.pause
	f.mu.Unlock()

	start := int64(0)
	if v, ok := strings.CutPrefix(rng, "bytes="); ok && !ignore {
		a, _, _ := strings.Cut(v, "-")
		start, _ = strconv.ParseInt(a, 10, 64)
	}
	w.Header().Set("Content-Type", "video/mp4")
	if start >= size {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", total))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	body := f.video[start:]
	switch {
	case overflow:
		// Says the video's size, sends 100 bytes more (no Content-Length).
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, size-1, total))
		w.WriteHeader(http.StatusPartialContent)
		body = append(append([]byte{}, body...), make([]byte, 100)...)
	case rng == "" || ignore:
		w.Header().Set("Content-Length", strconv.FormatInt(int64(len(body)), 10))
		w.WriteHeader(http.StatusOK)
	default:
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, size-1, total))
		w.Header().Set("Content-Length", strconv.FormatInt(int64(len(body)), 10))
		w.WriteHeader(http.StatusPartialContent)
	}
	if cut || hang {
		body = body[:min(int64(len(body)), cutAfter)]
	}
	for len(body) > 0 {
		n := len(body)
		if chunk > 0 {
			n = min(n, chunk)
		}
		if _, err := w.Write(body[:n]); err != nil {
			return
		}
		body = body[n:]
		w.(http.Flusher).Flush()
		if pause > 0 {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(pause):
			}
		}
	}
	switch {
	case cut:
		panic(http.ErrAbortHandler)
	case hang:
		f.hung <- struct{}{}
		<-r.Context().Done()
	}
}

func (f *fake) state() (passes int, ranges []string, badReferer int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.passes, append([]string(nil), f.ranges...), f.badReferer
}
