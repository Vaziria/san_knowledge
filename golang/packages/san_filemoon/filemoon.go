// Package san_filemoon reads and downloads Filemoon (filemoon.org, and the
// older filemoon.sx/.to/.in/... embeds) videos from Go code over plain
// HTTP, without a browser (the user, 2026-11-30: "add it san_filemoon too,
// remember use this video https://filemoon.org/b5OzdoZW3B8L/embed for
// test"), with the same picks as san_mixdrop: plain HTTP only, download
// only, resume a cut-off download. Its only dependency is the shared HLS
// parser github.com/wargasipil/san_remote/hls.
//
//   - Metadata: the file's name and title, the HLS playlist's link, the
//     length and segments, the stream's size and bit rate when a master
//     playlist gives them, the thumbnail and the preview VTT, read the way
//     Filemoon's player does: its embed page names the playlist in
//     data-hls-url (older embeds: a packed script's sources:[{file:...}]).
//   - Download and DownloadWithProgress: save the stream's MPEG-TS segments
//     one after another to <name>.ts.part, then put them in an .mp4 with
//     ffmpeg when it is on PATH (else keep the .ts). A cut-off download
//     resumes at the next segment.
//
// Errors match the Err values here with errors.Is.
//
//	f := san_filemoon.New()
//	md, err := f.Metadata(ctx, "https://filemoon.org/b5OzdoZW3B8L/embed")
//	switch {
//	case errors.Is(err, san_filemoon.ErrNotFilemoon), errors.Is(err, san_filemoon.ErrNotFound):
//		// no such Filemoon video
//	case err != nil:
//		return err
//	}
//	fmt.Println(md.Title, md.Duration, md.Segments)
package san_filemoon

import (
	"context"
	"errors"
	"net/http"
	"os/exec"
	"time"
)

// Home is Filemoon's site whose /<code>/embed is read for every link (it
// redirects to /en/<code>/embed). On 2026-11-30 the older hosts' /e/<code>
// pages on filemoon.org only sent a browser to the home page, so a link on
// another of Filemoon's hosts is read there only when Home has no such
// video.
const Home = "https://filemoon.org"

// UserAgent is a browser's User-Agent, sent with every request (the
// default; WithUserAgent sets another).
const UserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36"

// PageMax is the most read of a page or playlist (the embed page is some
// 380 KB).
const PageMax = 8 << 20

// DefaultTimeout bounds each page request and the wait for a segment's
// answer to start; DefaultStallTimeout how long a segment may get no bytes
// before its connection is given up and the segment asked again.
const (
	DefaultTimeout      = 30 * time.Second
	DefaultStallTimeout = 60 * time.Second
)

// DefaultRetries is how many times in a row a segment is tried again after
// a dropped connection or a passing server error, waiting DefaultRetryWait,
// then twice as long each time, at most a minute.
const (
	DefaultRetries   = 5
	DefaultRetryWait = time.Second
)

var (
	// ErrNotFilemoon is a link that is no Filemoon video's, such as another
	// site's: nothing is asked.
	ErrNotFilemoon = errors.New("is not a Filemoon video's link (/<code>/embed, /e/<code> or /d/<code>)")
	// ErrBadLink is text that is no link, <iframe> code or code at all.
	ErrBadLink = errors.New("not a Filemoon video's link, <iframe> code or code")
	// ErrNotFound is a video Filemoon does not have: its embed page is 404
	// ("Not Found"), or says the file was deleted. The error's text says
	// which.
	ErrNotFound = errors.New("no Filemoon video")
	// ErrUnreachable is Filemoon's page or playlist not answering (it
	// failed to load, or answered another error than 404).
	ErrUnreachable = errors.New("Filemoon's page did not load")
	// ErrNoVideo is an embed page without a stream Download can save: no
	// data-hls-url (nor a packed script's m3u8), a playlist that is no
	// playlist or has no segments, or an encrypted stream.
	ErrNoVideo = errors.New("Filemoon's embed page has no stream to save")
	// ErrBadPath is a Download out that is not an absolute path.
	ErrBadPath = errors.New("out must be an absolute path")
	// ErrExists is a Download whose file is there already: it is never
	// overwritten.
	ErrExists = errors.New("the file is there already")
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

// Client reads and downloads Filemoon videos. The zero value is not
// usable: make one with New.
type Client struct {
	http    *http.Client
	ua      string
	retries int
	wait    time.Duration
	stall   time.Duration
	// every is the least time between two progress values (tests set 0).
	every time.Duration
	// lookPath finds ffmpeg (exec.LookPath; tests say it is missing).
	lookPath func(string) (string, error)
	// remux runs ffmpeg (runFFmpeg; tests may fake it).
	remux func(ctx context.Context, ffmpeg, in, out string) error
}

// Option sets up a Client.
type Option func(*Client)

// WithHTTPClient sets the HTTP client (default: one whose transport waits
// DefaultTimeout for an answer to start, with no limit on reading a body,
// so a long download is not cut). Tests point its transport at a fake.
func WithHTTPClient(hc *http.Client) Option { return func(c *Client) { c.http = hc } }

// WithUserAgent sets the User-Agent sent (default UserAgent).
func WithUserAgent(ua string) Option { return func(c *Client) { c.ua = ua } }

// WithRetries sets how many times in a row a segment is tried again after
// a dropped connection (default DefaultRetries; 0 for none) and the first
// wait before it (default DefaultRetryWait), doubled each time up to a
// minute.
func WithRetries(n int, wait time.Duration) Option {
	return func(c *Client) { c.retries, c.wait = max(n, 0), max(wait, 0) }
}

// WithStallTimeout sets how long a segment may get no bytes before its
// connection is given up and the segment asked again (default
// DefaultStallTimeout).
func WithStallTimeout(d time.Duration) Option { return func(c *Client) { c.stall = d } }

// New makes a Client.
func New(opts ...Option) *Client {
	c := &Client{ua: UserAgent, retries: DefaultRetries, wait: DefaultRetryWait, stall: DefaultStallTimeout,
		every: 250 * time.Millisecond, lookPath: exec.LookPath, remux: runFFmpeg}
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
