// Package san_dood reads and downloads DoodStream (playmogo.com, dood.la
// and the other mirrors) videos from Go code over plain HTTP, without a
// browser (the user, 2026-11-30: "create another one, lets name san_dood",
// done as san_mixdrop: plain HTTP only, download only, resume a cut-off
// download with a Range request). It uses the standard library only.
//
//   - Metadata: the title, thumbnail, size and type, and the video's own
//     MP4 link, read the way DoodStream's player does: its /e/ page asks
//     /pass_md5/... for the link's base, and its makePlay adds ten random
//     characters and "?token=<token>&expiry=<now in ms>".
//   - Download and DownloadWithProgress: save the MP4 to a folder or a
//     file, through <file>.part, resuming a cut-off download with a Range
//     request on a fresh link.
//
// Errors match the Err values here with errors.Is.
//
//	d := san_dood.New()
//	md, err := d.Metadata(ctx, "https://playmogo.com/e/3t0o9cjemndd")
//	switch {
//	case errors.Is(err, san_dood.ErrNotDood), errors.Is(err, san_dood.ErrNotFound):
//		// no such DoodStream video
//	case err != nil:
//		return err
//	}
//	fmt.Println(md.Title, md.Size, md.VideoURL)
package san_dood

import (
	"errors"
	"net/http"
	"time"
)

// Home is DoodStream's site whose /e/<code> is read for a bare code and
// when the link's own mirror does not answer: every mirror sends a
// browser on to it (playmogo.com on 2026-11-30).
const Home = "https://playmogo.com"

// UserAgent is a browser's User-Agent, sent with every request (the
// default; WithUserAgent sets another): the pages and the video are a
// browser's.
const UserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36"

// PageMax is the most read of a page (the /e/ page is some 50 KB) or of
// the /pass_md5/ answer.
const PageMax = 4 << 20

// DefaultTimeout bounds each page request and the wait for the video's
// answer to start; DefaultStallTimeout how long a download may get no
// bytes before its connection is given up and resumed.
const (
	DefaultTimeout      = 30 * time.Second
	DefaultStallTimeout = 60 * time.Second
)

// DefaultRetries is how many times in a row a download is tried again
// (resumed on a fresh link) after a dropped connection or a passing
// server error, waiting DefaultRetryWait, then twice as long each time, at
// most a minute.
const (
	DefaultRetries   = 5
	DefaultRetryWait = time.Second
)

var (
	// ErrNotDood is a link that is no DoodStream video's, such as another
	// site's: nothing is asked.
	ErrNotDood = errors.New("is not a DoodStream video's link (/e/<code> or /d/<code>)")
	// ErrBadLink is text that is no link, <iframe> code or code at all.
	ErrBadLink = errors.New("not a DoodStream video's link, <iframe> code or code")
	// ErrNotFound is a video DoodStream does not have: its page is 404,
	// or is its "Video not found" page (deleted), or the video's own link
	// is 404. The error's text says which.
	ErrNotFound = errors.New("no DoodStream video")
	// ErrUnreachable is DoodStream's page not answering (it failed to
	// load, or answered another error than 404).
	ErrUnreachable = errors.New("DoodStream's page did not load")
	// ErrNoVideo is a player page without the video's link: no
	// /pass_md5/ call or token, or a /pass_md5/ answer that is no link,
	// or a video link that does not answer with a video.
	ErrNoVideo = errors.New("DoodStream's player page has no video link")
	// ErrBadPath is a Download out that is not an absolute path.
	ErrBadPath = errors.New("out must be an absolute path")
	// ErrExists is a Download whose file is there already: it is never
	// overwritten.
	ErrExists = errors.New("the file is there already")
	// ErrWrongSize is a download whose bytes do not add up to the size
	// DoodStream gave (Content-Range or Content-Length), or whose size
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

// Client reads and downloads DoodStream videos. The zero value is not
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
// DefaultTimeout for an answer to start, with no limit on reading a body,
// so a long download is not cut). Tests point its transport at a fake.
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
		tr.ResponseHeaderTimeout = DefaultTimeout
		c.http = &http.Client{Transport: tr}
	}
	return c
}
