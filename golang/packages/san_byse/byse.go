// Package san_byse reads and downloads Byse videos (bysekoze.com,
// bysejikuar.com, the old filemoon.sx/.to and the other hosts in Hosts)
// from Go code over plain HTTP, without a browser (the user, 2026-11-30:
// "add san_byse, remember use this video https://bysekoze.com/e/pi7r7r29w7e2
// for testing"), with the same picks as san_mixdrop: plain HTTP only,
// download only, resume a cut-off download. Its only dependency is the
// shared HLS parser github.com/wargasipil/san_remote/hls.
//
//   - Metadata: the title, poster, length, owner, whether downloads are
//     allowed, and the stream: Byse's API (GET /api/videos/<code>) gives a
//     playback object encrypted with AES-256-GCM, whose key is two of its
//     key_parts picked by its version; the decrypted sources name an HLS
//     master playlist (or an MP4).
//   - Download and DownloadWithProgress: an HLS stream's MPEG-TS segments
//     one after another to <name>.ts.part, then put in an .mp4 with ffmpeg
//     when it is on PATH (else kept as .ts); an MP4 source as it is, through
//     <name>.mp4.part. A cut-off download resumes (by segment, or by Range).
//
// Errors match the Err values here with errors.Is.
//
//	b := san_byse.New()
//	md, err := b.Metadata(ctx, "https://bysekoze.com/e/pi7r7r29w7e2")
//	switch {
//	case errors.Is(err, san_byse.ErrNotByse), errors.Is(err, san_byse.ErrNotFound):
//		// no such Byse video
//	case errors.Is(err, san_byse.ErrProcessing):
//		// still encoding: try again later
//	case err != nil:
//		return err
//	}
//	fmt.Println(md.Title, md.Duration, md.Segments)
package san_byse

import (
	"context"
	"errors"
	"net/http"
	"os/exec"
	"time"
)

// Home is the Byse site whose API is asked for every link (its /e/<code>
// is EmbedURL). A link on another of Byse's hosts is asked there too when
// Home does not answer.
const Home = "https://bysekoze.com"

// UserAgent is a browser's User-Agent, sent with every request (the
// default; WithUserAgent sets another).
const UserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36"

// PageMax is the most read of an API answer or playlist.
const PageMax = 8 << 20

// DefaultTimeout bounds each API or playlist request and the wait for a
// segment's answer to start; DefaultStallTimeout how long a segment (or
// an MP4) may get no bytes before its connection is given up and it is
// asked again.
const (
	DefaultTimeout      = 30 * time.Second
	DefaultStallTimeout = 60 * time.Second
)

// DefaultRetries is how many times in a row a segment (or an MP4) is tried
// again after a dropped connection or a passing server error, waiting
// DefaultRetryWait, then twice as long each time, at most a minute.
const (
	DefaultRetries   = 5
	DefaultRetryWait = time.Second
)

var (
	// ErrNotByse is a link that is no Byse video's, such as another site's:
	// nothing is asked.
	ErrNotByse = errors.New("is not a Byse video's link (/e/<code>, /d/<code> or /dwn/<code>)")
	// ErrBadLink is text that is no link, <iframe> code or code at all.
	ErrBadLink = errors.New("not a Byse video's link, <iframe> code or code")
	// ErrNotFound is a video Byse does not have: its API answers 404 ("video
	// record missing: video not found"), or a playlist or segment is gone.
	ErrNotFound = errors.New("no Byse video")
	// ErrProcessing is a video Byse is still encoding or moving: its API
	// has no playback yet. The error's text gives the stage, state and
	// percent; ask again later.
	ErrProcessing = errors.New("the Byse video is still processing")
	// ErrPremium is a video only Byse's premium viewers may play: its API
	// gives no playback to others.
	ErrPremium = errors.New("the Byse video is for premium viewers only")
	// ErrUnreachable is Byse's API or playlist not answering (it failed to
	// load, or answered another error than 404).
	ErrUnreachable = errors.New("Byse's API did not answer")
	// ErrNoVideo is an answer without a stream Download can save: no
	// playback and no reason given (the player's check, captcha or proof of
	// work, may be needed), no source, a playlist that is no playlist or
	// has no segments, or an encrypted stream.
	ErrNoVideo = errors.New("Byse's API gives no stream to save")
	// ErrDecrypt is a playback object that does not decrypt: an unknown
	// algorithm, key parts or IV of a wrong size, a payload that fails
	// AES-GCM's check, or plain text that is no JSON.
	ErrDecrypt = errors.New("Byse's playback object did not decrypt")
	// ErrBadPath is a Download out that is not an absolute path.
	ErrBadPath = errors.New("out must be an absolute path")
	// ErrExists is a Download whose file is there already: it is never
	// overwritten.
	ErrExists = errors.New("the file is there already")
	// ErrWrongSize is an MP4 download whose bytes do not add up to the
	// video's size (more came, or the answer ended short after the
	// retries).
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

// Client reads and downloads Byse videos. The zero value is not usable:
// make one with New.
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

// WithRetries sets how many times in a row a segment (or an MP4) is tried
// again after a dropped connection (default DefaultRetries; 0 for none)
// and the first wait before it (default DefaultRetryWait), doubled each
// time up to a minute.
func WithRetries(n int, wait time.Duration) Option {
	return func(c *Client) { c.retries, c.wait = max(n, 0), max(wait, 0) }
}

// WithStallTimeout sets how long a segment (or an MP4) may get no bytes
// before its connection is given up and it is asked again (default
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
