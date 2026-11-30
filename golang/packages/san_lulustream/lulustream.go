// Package san_lulustream reads and downloads LuluStream (lulustream.com,
// luluvdo.com, lulu.st, lplaygo.com ...) videos from Go code over plain
// HTTP, without a browser (the user, 2026-11-30: "add it san_lulustream
// too, remember use this video https://lplaygo.com/e/z7luhgdsweq7 for
// test"), with the same picks as san_mixdrop: plain HTTP only, download
// only, resume a cut-off download. Its only dependency is the shared HLS
// parser github.com/wargasipil/san_remote/hls.
//
//   - Metadata: the title, thumbnail, the HLS playlist's link, the
//     stream's size, frame rate, bit rate and codecs, its length and
//     segments, and whether it is encrypted, read the way LuluStream's
//     player does: its /e/ page holds a packed script (see Unpack) that
//     sets up JW Player with sources:[{file:"...master.m3u8"}].
//   - Download and DownloadWithProgress: save the stream's MPEG-TS
//     segments one after another, decrypted (AES-128, as LuluStream's
//     streams are), to <name>.ts.part, then put them in an .mp4 with
//     ffmpeg when it is on PATH (else keep the .ts). A cut-off download
//     resumes at the next segment.
//
// Errors match the Err values here with errors.Is.
//
//	l := san_lulustream.New()
//	md, err := l.Metadata(ctx, "https://lplaygo.com/e/z7luhgdsweq7")
//	switch {
//	case errors.Is(err, san_lulustream.ErrNotLulustream), errors.Is(err, san_lulustream.ErrNotFound):
//		// no such LuluStream video
//	case err != nil:
//		return err
//	}
//	fmt.Println(md.Title, md.Duration, md.Segments)
package san_lulustream

import (
	"context"
	"errors"
	"net/http"
	"os/exec"
	"time"
)

// Home is LuluStream's site whose /e/<code> (the player, which redirects to
// the player's host of the day: lplaygo.com on 2026-11-30) and /<code>
// (the file's page, with the title) are read for every link, so an old
// link's host going away does not matter.
const Home = "https://lulustream.com"

// UserAgent is a browser's User-Agent, sent with every request (the
// default; WithUserAgent sets another).
const UserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36"

// PageMax is the most read of a page, playlist or key (the /e/ page is
// some 95 KB); SegmentMax the most of one segment, which is held in memory
// to be decrypted (LuluStream's are some 400 KB).
const (
	PageMax    = 8 << 20
	SegmentMax = 256 << 20
)

// DefaultTimeout bounds each page request and the wait for a segment's
// answer to start; DefaultStallTimeout how long a segment may get no bytes
// before its connection is given up and the segment asked again.
const (
	DefaultTimeout      = 30 * time.Second
	DefaultStallTimeout = 60 * time.Second
)

// DefaultRetries is how many times in a row a segment (or key) is tried
// again after a dropped connection or a passing server error, waiting
// DefaultRetryWait, then twice as long each time, at most a minute.
const (
	DefaultRetries   = 5
	DefaultRetryWait = time.Second
)

var (
	// ErrNotLulustream is a link that is no LuluStream video's, such as
	// another site's: nothing is asked.
	ErrNotLulustream = errors.New("is not a LuluStream video's link (/e/<code>, /d/<code> or /<code>)")
	// ErrBadLink is text that is no link, <iframe> code or code at all.
	ErrBadLink = errors.New("not a LuluStream video's link, <iframe> code or code")
	// ErrNotFound is a video LuluStream does not have: its page is 404,
	// or says the file is no longer available (expired or deleted), or a
	// segment is 404. The error's text says which.
	ErrNotFound = errors.New("no LuluStream video")
	// ErrUnreachable is LuluStream's page, playlist or key not answering
	// (it failed to load, or answered another error than 404).
	ErrUnreachable = errors.New("LuluStream's page did not load")
	// ErrNoVideo is a player page without a stream Download can save: no
	// packed script with sources:[{file:...}], a playlist that is no
	// playlist or has no segments, or an encryption other than AES-128.
	ErrNoVideo = errors.New("LuluStream's player page has no stream to save")
	// ErrBadPath is a Download out that is not an absolute path.
	ErrBadPath = errors.New("out must be an absolute path")
	// ErrExists is a Download whose file is there already: it is never
	// overwritten.
	ErrExists = errors.New("the file is there already")
	// ErrWrongSize is a segment whose bytes do not add up to the size its
	// answer gave (Content-Length or Content-Range), or a key that is not
	// 16 bytes.
	ErrWrongSize = errors.New("the segment's size is not the one its answer gave")
	// ErrDecrypt is a segment that does not decrypt with its key: bad
	// padding, or what comes out is no MPEG-TS.
	ErrDecrypt = errors.New("the segment did not decrypt")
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

// Client reads and downloads LuluStream videos. The zero value is not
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
