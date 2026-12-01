// Package san_vidhide reads and downloads VidHide videos (vidhide.com,
// vidhidepro.com, earnvids.com and white-label domains such as vstream.id:
// see Hosts) from Go code over plain HTTP, without a browser, with the same
// API as san_byse and san_filemoon: plain HTTP only, download only, resume
// a cut-off download. Its only dependency is the shared HLS parser
// github.com/wargasipil/san_remote/hls.
//
//   - Metadata: the title, thumbnail, length, file id and the player's
//     stream links, read the way VidHide's player does: its /embed/ page
//     holds a packed script (see Unpack) with var links={hls4, hls3, hls2}
//     and a JW Player setup that plays links.hls4||links.hls3||links.hls2.
//     The stream (an HLS master playlist) is read from the first source
//     that answers; when none does, Metadata still gives the page's data,
//     with StreamErr saying why.
//   - Download and DownloadWithProgress: the stream's MPEG-TS segments one
//     after another (decrypted when the playlist has an AES-128 key) to
//     <name>.ts.part, then put in an .mp4 with ffmpeg when it is on PATH
//     (else kept as .ts). A cut-off download resumes at the next segment.
//
// Errors match the Err values here with errors.Is.
//
//	v := san_vidhide.New()
//	md, err := v.Metadata(ctx, "https://vstream.id/embed/dwaulnr37425")
//	switch {
//	case errors.Is(err, san_vidhide.ErrNotVidHide), errors.Is(err, san_vidhide.ErrNotFound):
//		// no such VidHide video
//	case err != nil:
//		return err
//	case md.StreamErr != nil:
//		// the page was read, but no stream source answered
//	}
//	fmt.Println(md.Title, md.Duration, md.Segments)
package san_vidhide

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os/exec"
	"time"
)

// Home is the site a bare code is read through: vstream.id, a white-label
// VidHide domain that loaded from the user's network on 2026-12-02, when
// vidhide.com and earnvids.com answered Cloudflare 522 and vidhidepro.com
// and vidhidevip.com did not finish TLS. A link is always read through its
// own host.
const Home = "https://vstream.id"

// UserAgent is a browser's User-Agent, sent with every request (the
// default; WithUserAgent sets another).
const UserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36"

// PageMax is the most read of a page, playlist or key (the /embed/ page
// is some 17 KB, the /f/ page 28 KB); SegmentMax the most of one segment,
// which is held in memory (to be decrypted when the stream is encrypted).
const (
	PageMax    = 8 << 20
	SegmentMax = 256 << 20
)

// DefaultTimeout bounds each page or playlist request and the default
// client's wait for an answer's headers; DefaultStallTimeout how long a
// segment may get no bytes before its connection is given up and the
// segment asked again.
const (
	DefaultTimeout      = 30 * time.Second
	DefaultStallTimeout = 60 * time.Second
)

// DefaultConnectTimeout bounds how long the default client waits for a
// connection to open, so a stream server that is down or blocked (no
// answer to the connect at all, as the hls2 CDN on 2026-12-02) fails in
// that time instead of the system's minutes.
const DefaultConnectTimeout = 20 * time.Second

// DefaultSourceTimeout is the most one stream source (hls4, hls3, hls2)
// may take to give its playlists (the master and the media playlist)
// before the next source is tried.
const DefaultSourceTimeout = 45 * time.Second

// DefaultRetries is how many times in a row a segment (or key) is tried
// again after a dropped connection or a passing server error, waiting
// DefaultRetryWait, then twice as long each time, at most a minute.
const (
	DefaultRetries   = 5
	DefaultRetryWait = time.Second
)

var (
	// ErrNotVidHide is a link that is no VidHide video's, such as another
	// site's: nothing is asked.
	ErrNotVidHide = errors.New("is not a VidHide video's link (/embed/<code>, /v/<code>, /f/<code> or /download/<code>)")
	// ErrBadLink is text that is no link, <iframe> code or code at all.
	ErrBadLink = errors.New("not a VidHide video's link, <iframe> code or code")
	// ErrNotFound is a video VidHide does not have: its page is 404 or
	// says "File is no longer available as it expired or has been
	// deleted.", or every stream source, a playlist or a segment is 404.
	ErrNotFound = errors.New("no VidHide video")
	// ErrUnreachable is VidHide's page, or every one of the video's stream
	// sources, not answering (it failed to load, timed out, or answered
	// another error than 404). The error's text gives each source's reason.
	ErrUnreachable = errors.New("VidHide did not answer")
	// ErrNoVideo is a player page without a stream Download can save: no
	// packed script with links, a playlist that is no playlist or has no
	// segments, or an encryption other than AES-128.
	ErrNoVideo = errors.New("VidHide's player page has no stream to save")
	// ErrBadPath is a Download out that is not an absolute path.
	ErrBadPath = errors.New("out must be an absolute path")
	// ErrExists is a Download whose file is there already: it is never
	// overwritten.
	ErrExists = errors.New("the file is there already")
	// ErrWrongSize is a segment whose bytes do not add up to the size its
	// answer gave (Content-Length or Content-Range), or a key that is not
	// 16 bytes.
	ErrWrongSize = errors.New("the segment's size is not the one its answer gave")
	// ErrDecrypt is a segment that does not decrypt with its key (bad
	// padding), or that is no MPEG-TS.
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

// Client reads and downloads VidHide videos. The zero value is not usable:
// make one with New.
type Client struct {
	http    *http.Client
	ua      string
	retries int
	wait    time.Duration
	stall   time.Duration
	// source bounds one stream source's playlists (WithSourceTimeout).
	source time.Duration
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
// DefaultConnectTimeout for a connection to open and DefaultTimeout for an
// answer's headers, with no limit on reading a body, so a long download is
// not cut). Use it for a proxy or VPN when a stream server is blocked;
// tests point its transport at a fake.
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

// WithSourceTimeout sets the most one stream source may take to give its
// playlists before the next one is tried (default DefaultSourceTimeout).
func WithSourceTimeout(d time.Duration) Option { return func(c *Client) { c.source = d } }

// New makes a Client.
func New(opts ...Option) *Client {
	c := &Client{ua: UserAgent, retries: DefaultRetries, wait: DefaultRetryWait, stall: DefaultStallTimeout,
		source: DefaultSourceTimeout, every: 250 * time.Millisecond, lookPath: exec.LookPath, remux: runFFmpeg}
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
