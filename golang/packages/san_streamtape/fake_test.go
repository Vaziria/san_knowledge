package san_streamtape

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

// The fake Streamtape's codes: good has the video; gone is 404 with the
// "Video not found!" page (as the real one); missing is that page with
// 200; noscript has only the hidden <div>s (decoy tokens); decoyjs has
// scripts that build a link with the decoy token.
const (
	goodCode     = "PkwaejoAp6U028M"
	goneCode     = "zzzzzzzzzzzzzzz"
	missingCode  = "missing0000000"
	noscriptCode = "noscript000000"
	decoyjsCode  = "decoyjs0000000"
	realToken    = "g4xeREALuu3S"
	decoyToken   = "g4xeDECOYcde"
	fakeFile     = "vidssave.com _눈, 코, 입_ - 태양 (cover) 360P.mp4"
	fakeTitle    = "vidssave.com _눈, 코, 입_ - 태양 (cover) 360P"
	fakeExpires  = 1796054217
	cdnHost      = "908510015.tapecontent.net"
	// blockedHost's connections never open (a network that blocks it);
	// refusedHost's are refused (a closed port).
	blockedHost = "blocked.tapecontent.net"
	refusedHost = "refused.tapecontent.net"
)

// realPage is the /e/ page's structure as Streamtape served it on
// 2026-11-30 (tokens replaced): hidden <div>s with the decoy token, then
// scripts that build the real get_video link, then the player reading
// #botlink.
const realPage = `<!DOCTYPE html>
<html lang="en">
	<head>
		<title>Streamtape.com</title>
<meta name="og:title" content="vidssave.com _눈, 코, 입_ - 태양 (cover) 360P.mp4">
<meta name="og:sitename" content="Streamtape.com">
<meta name="og:image" content="https://thumb.tapecontent.net/thumb/%[1]s/kba6b3KzoJTOGMq.jpg">
	</head>
<body>
<video id="mainvideo" playsinline></video>
		<div id="ideoolink" style="display:none;">/streamtape.com/get_video?id=%[1]s&expires=1796054217&ip=FOSOF0xJREWCFxf&token=%[2]s</div>
<span id="botlink" style="display:none;">/streamtape.com/get_video?id=%[1]s&expires=1796054217&ip=FOSOF0xJREWCFxf&token=%[2]s</span>
<div id="robotlink" style="display:none;">/streamtape.com/get_video?id=%[1]s&expires=1796054217&ip=FOSOF0xJREWCFxf&token=%[2]s</div>
<script>document.getElementById('ideoolink').innerHTML = "/streamtape.com/" + ''+ ('xcdbget_video?id=%[1]s&expires=1796054217&ip=FOSOF0xJREWCFxf&token=%[3]s').substring(1).substring(2);
document.getElementById('ideoolink').innerHTML = "//streamtape.com" + ''+ ('xnftbget_video?id=%[1]s&expires=1796054217&ip=FOSOF0xJREWCFxf&token=%[3]s').substring(3).substring(1);
document.getElementById('botlink').innerHTML = '//streamtape.com'+ ('xyza/get_video?id=%[1]s&expires=1796054217&ip=FOSOF0xJREWCFxf&token=%[3]s').substring(4);
document.getElementById('robotlink').innerHTML = '//streamtape.com'+ ('xcd/get_video?id=%[1]s&expires=1796054217&ip=FOSOF0xJREWCFxf&token=%[3]s').substring(2).substring(1);
</script>
<script>var pcl=0;$(document).ready(function(){var srclink =  $('#botlink').text() + '&stream=1';});</script>
</body>
</html>`

// notFoundPage is Streamtape's page for a video it does not have.
const notFoundPage = `<!DOCTYPE html><html><head><title>Streamtape.com</title></head><body>
<div class="row"><div class="col-12 text-center">
	<h1 class="white">Video not found!</h1>
	<p class="subheading white">Maybe it got deleted by the creator!</p>
	<a href="https://streamtape.com/" target="_blank" class="subheading white">Go to Streamtape.com</a>
</div></div></body></html>`

// fake is a Streamtape on 127.0.0.1 (TLS): every host name is dialled to
// it, and it answers by Host. streamtape.com serves the pages and
// get_video; streamtape.to sends /e/ on to streamtape.com; streamtape.net
// drops every connection; cdnHost serves the MP4 (with Range).
type fake struct {
	srv   *httptest.Server
	video []byte
	// refused is a closed port on 127.0.0.1, where refusedHost dials.
	refused string

	mu sync.Mutex
	// server is the host get_video sends to (default cdnHost).
	server string
	// pages and gets count /e/ pages and get_video answers; decoys the
	// get_video calls with the decoy token; ranges are the CDN's Range
	// headers (excluding the 0-0 probes).
	pages, gets, decoys int
	ranges              []string
	// cuts is how many CDN answers still drop the connection after
	// cutAfter bytes; hangs how many hang after cutAfter bytes until the
	// client goes.
	cuts, hangs int
	cutAfter    int64
	// thenBlock makes get_video send to blockedHost after the first cut.
	thenBlock bool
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
	// hung is told when a hanging answer has sent its bytes.
	hung chan struct{}
}

func newFake(t *testing.T, size int) *fake {
	t.Helper()
	f := &fake{video: make([]byte, size), hung: make(chan struct{}, 16), server: cdnHost}
	for i := range f.video {
		f.video[i] = byte(i*7 + i/251)
	}
	f.srv = httptest.NewUnstartedServer(http.HandlerFunc(f.serve))
	f.srv.StartTLS()
	t.Cleanup(f.srv.Close)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f.refused = l.Addr().String()
	l.Close()
	return f
}

// blackholeWait is how long a blockedHost connection waits before it
// times out, as a dialer's connect timeout would.
const blackholeWait = 300 * time.Millisecond

// dialer dials every host to the fake, but blockedHost to nothing (a
// timeout after blackholeWait) and refusedHost to a closed port.
func (f *fake) dialer() func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, _ := net.SplitHostPort(addr)
		switch host {
		case blockedHost:
			d := &net.Dialer{Timeout: blackholeWait}
			// Nothing listens and nothing answers: wait as a dropped SYN
			// would, then fail as the dialer does.
			select {
			case <-ctx.Done():
				return nil, &net.OpError{Op: "dial", Net: network, Err: ctx.Err()}
			case <-time.After(d.Timeout):
				return nil, &net.OpError{Op: "dial", Net: network, Err: timeoutError{}}
			}
		case refusedHost:
			return (&net.Dialer{}).DialContext(ctx, network, f.refused)
		}
		return (&net.Dialer{}).DialContext(ctx, network, f.srv.Listener.Addr().String())
	}
}

// timeoutError is the error of a connect timeout.
type timeoutError struct{}

func (timeoutError) Error() string   { return "i/o timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

// client is a Client whose every connection goes to the fake, with no
// waits between progress values and short retry waits.
func (f *fake) client(opts ...Option) *Client {
	tr := &http.Transport{DialContext: f.dialer(), TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	c := New(append([]Option{WithHTTPClient(&http.Client{Transport: tr}), WithRetries(3, 5*time.Millisecond)}, opts...)...)
	c.every = 0
	return c
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	switch host := r.Host; {
	case host == "streamtape.net":
		panic(http.ErrAbortHandler)
	case host == "streamtape.to":
		http.Redirect(w, r, "https://streamtape.com"+r.URL.Path, http.StatusMovedPermanently)
	case host == "streamtape.com":
		f.site(w, r)
	case host == cdnHost:
		f.cdn(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (f *fake) site(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	switch {
	case p == "/e/"+goodCode+"/":
		f.mu.Lock()
		f.pages++
		f.mu.Unlock()
		fmt.Fprintf(w, realPage, goodCode, decoyToken, realToken)
	case p == "/e/"+decoyjsCode+"/":
		fmt.Fprintf(w, realPage, goodCode, decoyToken, decoyToken)
	case p == "/e/"+noscriptCode+"/":
		page := fmt.Sprintf(realPage, goodCode, decoyToken, realToken)
		page = page[:strings.Index(page, "<script>document")] + "</body></html>"
		fmt.Fprint(w, page)
	case p == "/e/"+missingCode+"/":
		fmt.Fprint(w, notFoundPage)
	case p == "/get_video":
		f.getVideo(w, r)
	default:
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, notFoundPage)
	}
}

// getVideo sends the real token to the video server (302); the decoy
// gets a 302 with no Location, as Streamtape answers it.
func (f *fake) getVideo(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("id") != goodCode || q.Get("expires") != strconv.Itoa(fakeExpires) || q.Get("ip") == "" || q.Get("stream") != "1" {
		http.Error(w, "bad link", http.StatusForbidden)
		return
	}
	f.mu.Lock()
	server := f.server
	if q.Get("token") == realToken {
		f.gets++
	} else {
		f.decoys++
		server = ""
	}
	f.mu.Unlock()
	w.Header().Set("Content-Type", "video/mp4")
	if server != "" {
		w.Header().Set("Location", "https://"+server+"/radosgw/"+goodCode+"/ZsJdl7pWNcAwtjpE5g5F/vidssave.com+_%EB%88%88.mp4?stream=1")
	}
	w.WriteHeader(http.StatusFound)
}

func (f *fake) cdn(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.URL.Path, "/radosgw/"+goodCode+"/") || r.URL.Query().Get("stream") != "1" {
		http.Error(w, "bad link", http.StatusForbidden)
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
		if f.thenBlock {
			f.server = blockedHost
		}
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

func (f *fake) setServer(host string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.server = host
}

func (f *fake) state() (pages, gets, decoys int, ranges []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pages, f.gets, f.decoys, append([]string(nil), f.ranges...)
}
