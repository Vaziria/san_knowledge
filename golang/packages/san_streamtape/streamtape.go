// Package san_streamtape reads and downloads Streamtape (streamtape.com
// and its mirrors) videos from Go code over plain HTTP, without a browser
// (the user, 2026-11-30: "add it san_streamtape too, remember use this
// video https://streamtape.com/e/PkwaejoAp6U028M/ for test", done as
// san_mixdrop and san_dood: plain HTTP only, download only, resume a
// cut-off download with a Range request). It uses the standard library
// only.
//
//   - Metadata: the title and file name, thumbnail, the page's get_video
//     link and the MP4's own link on Streamtape's video server
//     (*.tapecontent.net) it sends on to, and the MP4's size and type.
//     Streamtape's page hides its get_video link in scripts that build it
//     from pieces (see GetVideoLink); the link written in the page's
//     hidden <div>s carries a decoy token and is never used.
//   - Download and DownloadWithProgress: save the MP4 to a folder or a
//     file, through <file>.part, resuming a cut-off download with a Range
//     request on a fresh link.
//
// Some networks cannot reach the video server (San's ISP on 2026-11-30:
// every *.tapecontent.net connection timed out while streamtape.com
// answered). Metadata then still works, with Size 0 and a Note, and
// Download fails fast with ErrUnreachable naming the host; a proxy or VPN
// gets past it (WithHTTPClient with a Transport whose Proxy is set).
//
// Errors match the Err values here with errors.Is.
//
//	s := san_streamtape.New()
//	md, err := s.Metadata(ctx, "https://streamtape.com/e/PkwaejoAp6U028M/")
//	switch {
//	case errors.Is(err, san_streamtape.ErrNotStreamtape), errors.Is(err, san_streamtape.ErrNotFound):
//		// no such Streamtape video
//	case err != nil:
//		return err
//	}
//	fmt.Println(md.Title, md.Size, md.VideoURL, md.Notes)
package san_streamtape

import (
	"errors"
	"net"
	"net/http"
	"time"
)

// Home is Streamtape's site whose /e/<code>/ is read for a bare code and
// when the link's own mirror does not answer.
const Home = "https://streamtape.com"

// UserAgent is a browser's User-Agent, sent with every request (the
// default; WithUserAgent sets another): the pages and the video are a
// browser's.
const UserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36"

// PageMax is the most read of a page (the /e/ page is some 22 KB).
const PageMax = 4 << 20

// DefaultTimeout bounds each page request and the wait for the video's
// answer to start; DefaultStallTimeout how long a download may get no
// bytes before its connection is given up and resumed.
const (
	DefaultTimeout      = 30 * time.Second
	DefaultStallTimeout = 60 * time.Second
)

// DefaultConnectTimeout bounds how long the default HTTP client waits for
// a connection to a server to open, so a video server the network blocks
// fails fast (ErrUnreachable) instead of hanging.
const DefaultConnectTimeout = 20 * time.Second

// DefaultRetries is how many times in a row a download is tried again
// (resumed on a fresh link) after a dropped connection or a passing
// server error, waiting DefaultRetryWait, then twice as long each time, at
// most a minute.
const (
	DefaultRetries   = 5
	DefaultRetryWait = time.Second
)

var (
	// ErrNotStreamtape is a link that is no Streamtape video's, such as
	// another site's: nothing is asked.
	ErrNotStreamtape = errors.New("is not a Streamtape video's link (/e/<code> or /v/<code>)")
	// ErrBadLink is text that is no link, <iframe> code or code at all.
	ErrBadLink = errors.New("not a Streamtape video's link, <iframe> code or code")
	// ErrNotFound is a video Streamtape does not have: its page is 404,
	// or says "Video not found!" ("Maybe it got deleted by the creator!"),
	// or the get_video link or the MP4 is 404. The error's text says
	// which.
	ErrNotFound = errors.New("no Streamtape video")
	// ErrUnreachable is Streamtape's page, its get_video link or its video
	// server not answering (no connection, or another error than 404).
	// For the video server, the text names the host and suggests a proxy
	// or VPN: some networks block *.tapecontent.net.
	ErrUnreachable = errors.New("Streamtape did not answer")
	// ErrNoVideo is a player page without the video's link: no script
	// that builds the get_video link, or a get_video link that sends
	// nowhere (Streamtape's answer to a wrong token).
	ErrNoVideo = errors.New("Streamtape's player page has no video link")
	// ErrBadPath is a Download out that is not an absolute path.
	ErrBadPath = errors.New("out must be an absolute path")
	// ErrExists is a Download whose file is there already: it is never
	// overwritten.
	ErrExists = errors.New("the file is there already")
	// ErrWrongSize is a download whose bytes do not add up to the size
	// Streamtape gave (Content-Range or Content-Length), or whose size
	// changed between two tries.
	ErrWrongSize = errors.New("the download's size is not the video's")
)

// kindError is an error with its own text that errors.Is matches to kind
// and, when set, to the error it wraps.
type kindError struct {
	msg  string
	kind error
	err  error
}

func (e *kindError) Error() string        { return e.msg }
func (e *kindError) Is(target error) bool { return target == e.kind }
func (e *kindError) Unwrap() error        { return e.err }

// Client reads and downloads Streamtape videos. The zero value is not
// usable: make one with New.
type Client struct {
	http    *http.Client
	ua      string
	retries int
	wait    time.Duration
	stall   time.Duration
	// every is the least time between two progress values (tests set 0).
	every time.Duration
}

// Option sets up a Client.
type Option func(*Client)

// WithHTTPClient sets the HTTP client (default: one whose transport waits
// DefaultConnectTimeout for a connection and DefaultTimeout for an answer
// to start, with no limit on reading a body, so a long download is not
// cut). Give one whose Transport has a Proxy to get past a network that
// blocks Streamtape's video server. Tests point its transport at a fake.
func WithHTTPClient(hc *http.Client) Option { return func(c *Client) { c.http = hc } }

// WithUserAgent sets the User-Agent sent (default UserAgent).
func WithUserAgent(ua string) Option { return func(c *Client) { c.ua = ua } }

// WithRetries sets how many times in a row a download is tried again
// after a dropped connection (default DefaultRetries; 0 for none) and the
// first wait before it (default DefaultRetryWait), doubled each time up to
// a minute.
func WithRetries(n int, wait time.Duration) Option {
	return func(c *Client) { c.retries, c.wait = max(n, 0), max(wait, 0) }
}

// WithStallTimeout sets how long a download may get no bytes before its
// connection is given up and resumed (default DefaultStallTimeout).
func WithStallTimeout(d time.Duration) Option { return func(c *Client) { c.stall = d } }

// New makes a Client.
func New(opts ...Option) *Client {
	c := &Client{ua: UserAgent, retries: DefaultRetries, wait: DefaultRetryWait, stall: DefaultStallTimeout, every: 250 * time.Millisecond}
	for _, o := range opts {
		o(c)
	}
	if c.http == nil {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.DialContext = (&net.Dialer{Timeout: DefaultConnectTimeout, KeepAlive: 30 * time.Second}).DialContext
		tr.ResponseHeaderTimeout = DefaultTimeout
		c.http = &http.Client{Transport: tr}
	}
	return c
}
