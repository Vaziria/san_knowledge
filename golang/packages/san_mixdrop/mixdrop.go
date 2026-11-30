// Package san_mixdrop reads and downloads MixDrop (mixdrop.top and its
// mirrors) videos from Go code over plain HTTP, without a browser (the
// user, 2026-11-30: "can we have other video downloader like vidara, name
// it san_mixdrop"; "1a 2a 3a": plain HTTP only, download only, resume a
// cut-off download with a Range request). It uses the standard library
// only.
//
//   - Metadata: the title, thumbnail, file name, size and type, and the
//     video's own MP4 link (with when it expires), read the way MixDrop's
//     player does: its /e/ page holds a packed script (see Unpack) that
//     sets the player's MDCore values.
//   - Download and DownloadWithProgress: save the MP4 to a folder or a
//     file, through <file>.part, resuming a cut-off download with a Range
//     request.
//
// Errors match the Err values here with errors.Is.
//
//	m := san_mixdrop.New()
//	md, err := m.Metadata(ctx, "https://mixdrop.top/e/7kk6jnjvfd4dkzm")
//	switch {
//	case errors.Is(err, san_mixdrop.ErrNotMixDrop), errors.Is(err, san_mixdrop.ErrNotFound):
//		// no such MixDrop video
//	case err != nil:
//		return err
//	}
//	fmt.Println(md.Title, md.Size, md.VideoURL)
package san_mixdrop

import (
	"errors"
	"net/http"
	"time"
)

// Home is MixDrop's site whose /e/<code> and /f/<code> are read for every
// link: it sends a browser on to the mirror of the day (mxdrop.click on
// 2026-11-30), so an old link's mirror going away does not matter.
const Home = "https://mixdrop.top"

// UserAgent is a browser's User-Agent, sent with every request (the
// default; WithUserAgent sets another): the pages and the video are a
// browser's.
const UserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36"

// PageMax is the most read of a page (the /e/ page is some 80 KB).
const PageMax = 4 << 20

// DefaultTimeout bounds each page request and the wait for the video's
// answer to start; DefaultStallTimeout how long a download may get no
// bytes before its connection is given up and resumed.
const (
	DefaultTimeout      = 30 * time.Second
	DefaultStallTimeout = 60 * time.Second
)

// DefaultRetries is how many times a download is tried again (resumed)
// after a dropped connection or a passing server error, waiting
// DefaultRetryWait, then twice as long each time, at most a minute.
const (
	DefaultRetries   = 5
	DefaultRetryWait = time.Second
)

var (
	// ErrNotMixDrop is a link that is no MixDrop video's, such as another
	// site's: nothing is asked.
	ErrNotMixDrop = errors.New("is not a MixDrop video's link (/e/<code> or /f/<code>)")
	// ErrBadLink is text that is no link, <iframe> code or code at all.
	ErrBadLink = errors.New("not a MixDrop video's link, <iframe> code or code")
	// ErrNotFound is a video MixDrop does not have: its page is 404, or
	// says it cannot find the file (deleted). The error's text says which.
	ErrNotFound = errors.New("no MixDrop video")
	// ErrUnreachable is MixDrop's page not answering (it failed to load,
	// or answered another error than 404).
	ErrUnreachable = errors.New("MixDrop's page did not load")
	// ErrNoVideo is a player page without the video's link: no packed
	// script, or one that sets no MDCore.wurl.
	ErrNoVideo = errors.New("MixDrop's player page has no video link")
	// ErrBadPath is a Download out that is not an absolute path.
	ErrBadPath = errors.New("out must be an absolute path")
	// ErrExists is a Download whose file is there already: it is never
	// overwritten.
	ErrExists = errors.New("the file is there already")
	// ErrWrongSize is a download whose bytes do not add up to the size
	// MixDrop gave (Content-Range or Content-Length).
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

// Client reads and downloads MixDrop videos. The zero value is not usable:
// make one with New.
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
// DefaultTimeout for an answer to start, with no limit on reading a body,
// so a long download is not cut). Tests point its transport at a fake.
func WithHTTPClient(hc *http.Client) Option { return func(c *Client) { c.http = hc } }

// WithUserAgent sets the User-Agent sent (default UserAgent).
func WithUserAgent(ua string) Option { return func(c *Client) { c.ua = ua } }

// WithRetries sets how many times a download is tried again after a
// dropped connection (default DefaultRetries; 0 for none) and the first
// wait before it (default DefaultRetryWait), doubled each time up to a
// minute.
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
		tr.ResponseHeaderTimeout = DefaultTimeout
		c.http = &http.Client{Transport: tr}
	}
	return c
}
