package san_vidhide

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/tls"
	_ "embed"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// The user's test video (2026-12-02: "TEST LINK:
// https://vstream.id/embed/dwaulnr37425"): vstream.id is a white-label
// VidHide domain; its /embed/ page's packed script names three sources,
// hls4 (a path on vstream.id), hls3 (on *.dynamicshopping.shop) and hls2
// (on *.acek-cdn.com, with a token); the title is on /f/<code>.
const (
	sampleCode  = "dwaulnr37425"
	sampleTitle = "Emma Suka Kaya GiniHOT51"
	sampleDesc  = "EmmaSukaKayaGiniHOT51"
	goneCode    = "zzzzzzzzzzzz"
	missingCode = "missing00001"
	emptyCode   = "noscript0001"
	plainCode   = "plainjw00001"
	onlyCode    = "onlyhls200001"
	notitleCode = "notitle00001"
	// The hosts of the sample's sources, as in testdata/embed_packed.js.
	hls3Host = "cdntest00000001.dynamicshopping.shop"
	hls2Host = "cdntest00000001.acek-cdn.com"
	// hls2Query is the hls2 master link's query in
	// testdata/embed_packed.js: every hls2 link must carry it.
	hls2Query = "t=TESx-i_TESTTOKENaaaaaaaaaaaaaaaaaaaaaaaaaaaa&s=1700000000&e=129600&f=44093149&srv=TESTSRVaaaaaaaa&i=0.4&sp=500&p1=TESTSRVaaaaaaaa&p2=TESTSRVaaaaaaaa&asn=13335"
	// The sample's three master playlists.
	hls4Master = "https://vstream.id/stream/TESTSTREAMTOKEN_aaaaaa/hjkrhuihghfvu/1700043200/44093149/master.m3u8"
	hls3Master = "https://" + hls3Host + "/TESTSRVaaaaaaaa/hls3/01/08818/dwaulnr37425_,l,n,h,.urlset/master.txt"
	hls2Master = "https://" + hls2Host + "/hls2/01/08818/dwaulnr37425_,l,n,h,.urlset/master.m3u8?" + hls2Query
)

// realPacked is the packed script of the user's test video's /embed/ page
// as vstream.id served it on 2026-12-02, its tokens, times, hash, server
// name and CDN subdomain replaced.
//
//go:embed testdata/embed_packed.js
var realPacked string

// testKeys are an encrypted stream's AES-128 keys.
var testKeys = [][]byte{
	[]byte("0123456789abcdef"),
	[]byte("fedcba9876543210"),
}

// layout is how segment i is encrypted: key -1 for none, else
// testKeys[key]; iv set for an explicit IV attribute.
type layout struct {
	key int
	iv  []byte
}

// The ways a source can fail (fake.mode, by source name).
const (
	modeOK = ""
	// mode504 answers 504 at once; modeSlow504 only after slowWait (as
	// Cloudflare's 504 after some 80 s), or when the request is given up.
	mode504     = "504"
	modeSlow504 = "slow504"
	// mode403 is Cloudflare's "Website Access Blocked" page.
	mode403 = "403"
	mode404 = "404"
	// modeHTML answers 200 with a page that is no playlist.
	modeHTML = "html"
)

// The ways a host's connections fail (fake.dial, by host).
const (
	// dialRefused connects to a closed port; dialBlackhole waits
	// blackholeWait and fails as a connect timeout does.
	dialRefused   = "refused"
	dialBlackhole = "blackhole"
)

const (
	blackholeWait = 200 * time.Millisecond
	slowWait      = 10 * time.Second
)

// fake is VidHide: the player and file pages on vstream.id (and
// vidhidepro.com), hls4 on the page's host, hls3 and hls2 on their CDN
// hosts, all serving the same stream: a master playlist of three
// qualities, the media playlists, keys and segments.
type fake struct {
	srv *httptest.Server
	// refused is a closed port's address.
	refused string

	mu sync.Mutex
	// mode is how each source ("hls4", "hls3", "hls2") answers; dial how
	// each host's connections fail.
	mode map[string]string
	dial map[string]string
	// segs are the stream's segments as plain MPEG-TS; lay how each is
	// encrypted; gen is part of their links, so a new gen is a changed
	// playlist; seq is the first media sequence number.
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
	// wrap serves each segment inside a 1x1 PNG (pngWrap), as hls4's
	// TikTok-CDN segments come.
	wrap bool
	// block holds segment i's answer until the request is given up;
	// started is told when it is reached.
	block   int
	started chan struct{}
	// reqs are the segment requests: "<i>" or "<i>@<range>"; masters the
	// master playlist requests by source; medias the media playlists
	// asked; keys the key requests.
	reqs    []string
	masters map[string]int
	medias  []string
	keys    int
	// badHeaders counts stream requests without the player page as their
	// Referer and its scheme://host as their Origin, or hls2's without its
	// token; other the requests to links that are no page, playlist, key
	// or segment (ads, /dl?op=view ...): none of either must come.
	badHeaders int
	other      int
}

// newFake starts the fake with n segments of size bytes each, not
// encrypted, every source answering.
func newFake(t *testing.T, n, size int) (*fake, *Client) {
	t.Helper()
	f := &fake{mode: map[string]string{}, dial: map[string]string{}, cut: map[int]int{}, status: map[int]int{},
		block: -1, started: make(chan struct{}, 1), seq: 1, masters: map[string]int{}}
	for i := range n {
		f.segs = append(f.segs, segData(i, size))
		f.lay = append(f.lay, layout{key: -1})
	}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f.refused = l.Addr().String()
	l.Close()
	tr := &http.Transport{DialContext: f.dialer, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	t.Cleanup(tr.CloseIdleConnections)
	c := New(WithHTTPClient(&http.Client{Transport: tr}), WithRetries(3, time.Millisecond), WithStallTimeout(2*time.Second),
		WithSourceTimeout(5*time.Second))
	c.every = 0
	c.lookPath = noFFmpeg
	return f, c
}

func noFFmpeg(string) (string, error) { return "", fmt.Errorf("ffmpeg: not on PATH") }

// dialer opens every connection to the fake, but a host set in f.dial
// to a closed port or to nothing.
func (f *fake) dialer(ctx context.Context, network, addr string) (net.Conn, error) {
	host, _, _ := net.SplitHostPort(addr)
	f.mu.Lock()
	how := f.dial[host]
	f.mu.Unlock()
	switch how {
	case dialBlackhole:
		select {
		case <-ctx.Done():
			return nil, &net.OpError{Op: "dial", Net: network, Err: ctx.Err()}
		case <-time.After(blackholeWait):
			return nil, &net.OpError{Op: "dial", Net: network, Err: timeoutError{}}
		}
	case dialRefused:
		return (&net.Dialer{}).DialContext(ctx, network, f.refused)
	}
	return (&net.Dialer{}).DialContext(ctx, network, f.srv.Listener.Addr().String())
}

// timeoutError is the error of a connect timeout.
type timeoutError struct{}

func (timeoutError) Error() string   { return "i/o timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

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

func (f *fake) count() {
	f.mu.Lock()
	f.other++
	f.mu.Unlock()
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	switch {
	case (host == "vstream.id" || host == "vidhidepro.com") && strings.HasPrefix(r.URL.Path, "/stream/"):
		f.cdn(w, r, "hls4")
	case host == "vstream.id" || host == "vidhidepro.com":
		f.site(w, r)
	case host == hls3Host:
		f.cdn(w, r, "hls3")
	case host == hls2Host:
		f.cdn(w, r, "hls2")
	default:
		f.count()
		http.NotFound(w, r)
	}
}

// gonePage is vstream.id/embed/<code> for a video it does not have, as on
// 2026-12-02 (200, 419 bytes).
const gonePage = `<html><body style="width:100%;height:100%;padding:0;margin:0;">
<center>
<div style="position: absolute;top:50%;width:100%;text-align:center;font: 15px Verdana;">File is no longer available as it expired or has been deleted.</div>
</center>

<img src="/images/player_blank.jpg" style="position:absolute;width:100%;height:100%" id="over" onclick="document.getElementById('over').style.display = 'none';">

</body></html>`

// embedPage wraps a player script as vstream.id's /embed/ page does
// (shortened; the ads and counters it loads are left in as links that
// must never be asked).
func embedPage(code, desc, script string) string {
	return `<HTML>

<HEAD>
	<meta charset="utf-8">
	<title>Embed</title>
	<META NAME="description" CONTENT="` + desc + `">
	<META NAME="keywords" CONTENT="` + desc + `">
	<link rel="icon" href="/vidhide/images/favicon/favicon.ico">
	<script src="/js/jquery.min.js"></script>
	<script async src="https://www.googletagmanager.com/gtag/js?id=G-48ZJD1VPGZ"></script>
	<script>
		$.cookie('file_id', '44093149', { expires: 10 });
    $.cookie('aff', '25486', { expires: 10 });
	</script>
	<script src="/js/xupload.js"></script>
</HEAD>

<BODY topmargin=0 leftmargin=0 style="background:transparent;">
		<div style="position:relative;">
			<script type='text/javascript' src='/player/jw8/jwplayer.js?v=6'></script>
                <script src="/js/localstorage-slim.js"></script><script src="/ad?type=375376632161"></script>
                <div id='vplayer' style="width:100%;height:100%;text-align:center;"><img src="https://pixibay.cc/` + code + `_xt.jpg" style="width:100%;height:100%;"></div>
		</div>

	<script type='text/javascript'>` + script + `
</script>
    <script src="/assets/jquery/ev-p2.js?type=adult&u=25486&v=20261201102434"></script>
</BODY>

</HTML>`
}

// filePage is vstream.id/f/<code>, as on 2026-12-02 (shortened): the
// title is "Watch " and the spaced name, the download options give a
// resolution and size each.
func filePageHTML(title, desc string) string {
	return `<!DOCTYPE html>
<html lang="en">

<head>
  <meta charset="utf-8">
  <title>
    
      Watch ` + title + `
        
  </title>
    <META NAME="description" CONTENT="` + desc + `">
    <meta name="og:image" content="https://pixibay.cc/dwaulnr37425.jpg">
</head><body>
	<h1 class="h5">
		` + desc + `
	</h1>
	<a class="btn btn-dark w-100 mb-2" href="/download/dwaulnr37425_n">
		<b class="text-white flex-grow-1 text-start">HD quality</b>
		<span class="small text-muted">
			404x720, 120.5 MB
		</span>
	</a>
	<a class="btn btn-dark w-100 mb-2" href="/download/dwaulnr37425_h">
		<b class="text-white flex-grow-1 text-start">UHD quality</b>
		<span class="small text-muted">
			608x1080, 355.3 MB
		</span>
	</a>
	<textarea class="form-control" rows="5"><a href="https://vstream.id/download/dwaulnr37425">EmmaSukaKayaGiniHOT51</a><br>[404x720, 36:48]</textarea>
</body></html>`
}

// jwScript is a player script like the real one: links (a JS object, as
// written) and the setup that plays links.hls4||links.hls3||links.hls2.
func jwScript(code, links string) string {
	return `var links=` + links + `;jwplayer("vplayer").setup({sources:[{file:links.hls4||links.hls3||links.hls2,type:"hls"}],` +
		`image:"https://pixibay.cc/` + code + `_xt.jpg",width:"100%",height:"100%",stretching:"uniform",duration:"44.50",` +
		`tracks:[{file:"/dl?op=get_slides&length=45&url=https://pixibay.cc/` + code + `0000.jpg",kind:"thumbnails"}],` +
		`'qualityLabels':{"1339":"1080p","624":"720p","331":"480p"},abouttext:"VidHide",aboutlink:"https://vidhide.com"});` +
		`var player=jwplayer();player.on('play',function(x){$.get('/dl?op=view&file_code=` + code + `&hash=x&embed=1')});`
}

func (f *fake) site(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) != 2 || (parts[0] != "embed" && parts[0] != "f") {
		f.count()
		http.NotFound(w, r)
		return
	}
	page, code := parts[0], parts[1]
	if page == "f" {
		switch code {
		case sampleCode, onlyCode:
			fmt.Fprint(w, filePageHTML("Emma Suka Kaya  GiniHOT51", sampleDesc))
		case plainCode:
			fmt.Fprint(w, filePageHTML("Plain &amp; simple.mp4", "Plainsimple"))
		case notitleCode:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, "<html><title>File Not Found</title><body>File Not Found</body></html>")
		default:
			fmt.Fprint(w, "<html><title>VidHide</title><body><h2>File Not Found</h2></body></html>")
		}
		return
	}
	switch code {
	case sampleCode:
		fmt.Fprint(w, embedPage(code, sampleDesc, realPacked))
	case onlyCode, notitleCode:
		// Single quotes and a bare name: no JSON.
		fmt.Fprint(w, embedPage(code, sampleDesc, pack(jwScript(code, `{hls2:'`+strings.Replace(hls2Master, sampleCode, code, 1)+`'}`), 36)))
	case plainCode:
		// Not packed, the source as a string.
		fmt.Fprint(w, embedPage(code, "Plainsimple", `jwplayer("vplayer").setup({sources:[{file:"`+
			strings.Replace(hls2Master, sampleCode, code, 1)+`",type:"hls"}],image:"https://pixibay.cc/`+code+`_xt.jpg",duration:"44.50"});`))
	case goneCode:
		fmt.Fprint(w, gonePage)
	case emptyCode:
		fmt.Fprint(w, embedPage(code, "x", `var x=1;`))
	default:
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, "<html><body>404 Not Found</body></html>")
	}
}

// master is the urlset's master playlist in the form of Akamai's (as
// Byse's hls2 was): the worst quality first, an I-frame playlist to skip.
func master(query string) string {
	q := ""
	if query != "" {
		q = "?" + query
	}
	return "#EXTM3U\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=331000,RESOLUTION=270x480,FRAME-RATE=30.000,CODECS=\"avc1.4d401e,mp4a.40.2\"\nindex-f1-v1-a1.m3u8" + q + "\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=1339000,RESOLUTION=608x1080,FRAME-RATE=30.000,CODECS=\"avc1.640028,mp4a.40.2\"\nindex-f3-v1-a1.m3u8" + q + "\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=624000,RESOLUTION=404x720,FRAME-RATE=30.000,CODECS=\"avc1.4d401f,mp4a.40.2\"\nindex-f2-v1-a1.m3u8" + q + "\n" +
		"#EXT-X-I-FRAME-STREAM-INF:BANDWIDTH=100000,RESOLUTION=608x1080,URI=\"iframes-f3-v1.m3u8" + q + "\"\n"
}

// media is the best stream's media playlist: 10 s segments then a 4.5 s
// last one, links relative with the query; a layout change between
// segments writes a new #EXT-X-KEY.
func (f *fake) media(query string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	q := ""
	if query != "" {
		q = "?" + query
	}
	keyLine := func(l layout) string {
		if l.key < 0 {
			return "#EXT-X-KEY:METHOD=NONE\n"
		}
		s := fmt.Sprintf(`#EXT-X-KEY:METHOD=AES-128,URI="encryption%d.key%s"`, l.key, q)
		if l.iv != nil {
			s += ",IV=0x" + strings.ToUpper(hex.EncodeToString(l.iv))
		}
		return s + "\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n#EXT-X-ALLOW-CACHE:YES\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXT-X-VERSION:3\n#EXT-X-MEDIA-SEQUENCE:%d\n", f.seq)
	for i := range f.segs {
		if (i == 0 && f.lay[0].key >= 0) || (i > 0 && (f.lay[i].key != f.lay[i-1].key || !bytes.Equal(f.lay[i].iv, f.lay[i-1].iv))) {
			b.WriteString(keyLine(f.lay[i]))
		}
		d := "10.000"
		if i == len(f.segs)-1 {
			d = "4.500"
		}
		fmt.Fprintf(&b, "#EXTINF:%s,\ng%d/seg-%d-f3-v1-a1.ts%s\n", d, f.gen, i+f.seq, q)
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
