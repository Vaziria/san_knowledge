// Package san_vidara reads and handles Vidara (vidara.to) videos from Go
// code (the user, 2026-11-29: "Can we have packages/san_vidara").
//
// Two parts:
//
//   - Over plain HTTP, without a browser: a video's metadata (Metadata:
//     title, thumbnail, and from its HLS stream the duration, picture size,
//     frame rate, bitrate, codecs and subtitles) and its thumbnail
//     (Thumbnail). This reads Vidara the way its player does; see
//     Metadata.
//   - Through a browser, by San Remote (the user, 2026-11-29: "if San
//     vidara need browser it's okay use San remote as dependency"): Upload,
//     List, Download and Status call a running san_remote_apps api's
//     VidaraService through the san_remote SDK. Without WithRemote they
//     return ErrNoRemote.
//
// Results are typed (the user, 2026-11-29: "3a"), errors match the Err
// values here with errors.Is, and the browser calls' errors also match
// san_remote's (ErrRefused, ErrNotThere, ...).
//
//	v := san_vidara.New()
//	m, err := v.Metadata(ctx, "https://vidara.to/v/8SdwOuKAAk92t")
//	switch {
//	case errors.Is(err, san_vidara.ErrNotVidara), errors.Is(err, san_vidara.ErrNotFound):
//		// no such Vidara video
//	case err != nil:
//		return err
//	}
//	fmt.Println(m.Title, m.Duration, m.Width, m.Height)
package san_vidara

import (
	"errors"
	"net/http"
	"time"

	"github.com/wargasipil/san_remote_apps"
)

// Vidara's main site, whose /v/<code> is read when the link's own site
// does not answer and whose /api/stream is the last one asked; EmbedPrefix
// is the player's link EmbedURL gives (as MovieMov's Embed URL takes it).
const (
	Home        = "https://vidara.to"
	EmbedPrefix = "https://vidara.to/e/"
)

// UserAgent is a browser's User-Agent, sent with every request: the pages
// are a browser's.
const UserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36"

// PageMax is the most read of a page, an API answer or a playlist (a page
// is some 20-50 KB, a playlist 2 KB); DefaultThumbnailMax the most read of
// a thumbnail unless WithThumbnailMax says otherwise (Vidara's are some
// 4 KB; 2 MB is what MovieMov takes).
const (
	PageMax             = 2 << 20
	DefaultThumbnailMax = 2 << 20
)

// DefaultTimeout bounds each answer of the default HTTP client.
const DefaultTimeout = 20 * time.Second

var (
	// ErrNotVidara is a link that is no Vidara video's, such as another
	// player's: there is no Vidara video, rather than a mistake. Nothing
	// is asked.
	ErrNotVidara = errors.New("is not a Vidara video's link (/v/<code> or /e/<code>)")
	// ErrBadLink is text that is no link, <iframe> code or code at all.
	ErrBadLink = errors.New("not a Vidara video's link, <iframe> code or code")
	// ErrNotFound is a video Vidara does not have (its pages are 404, or
	// there is neither a thumbnail nor a stream), or a thumbnail that is
	// not there. The error's text says why.
	ErrNotFound = errors.New("no Vidara video")
	// ErrUnreachable is Vidara's pages not answering at all (each failed
	// to load, or answered another error than 404).
	ErrUnreachable = errors.New("Vidara's pages did not load")
	// ErrTooLarge is an answer over the most read (PageMax, or the
	// thumbnail's limit).
	ErrTooLarge = errors.New("too large")
	// ErrNoRemote is a browser call on a Client made without WithRemote.
	ErrNoRemote = errors.New("san_vidara: this needs San Remote (a browser): make the client with WithRemote")
)

// kindError is an error with its own text that errors.Is matches to kind.
type kindError struct {
	msg  string
	kind error
}

func (e *kindError) Error() string        { return e.msg }
func (e *kindError) Is(target error) bool { return target == e.kind }

// Client reads Vidara over HTTP and, given a San Remote client, works in a
// browser. The zero value is not usable: make one with New.
type Client struct {
	http     *http.Client
	remote   *san_remote_apps.Client
	thumbMax int64
}

// Option sets up a Client.
type Option func(*Client)

// WithHTTPClient sets the HTTP client of the plain-HTTP part (default: one
// with DefaultTimeout per answer). Tests point its transport at a fake.
func WithHTTPClient(hc *http.Client) Option { return func(c *Client) { c.http = hc } }

// WithRemote gives the browser part a running san_remote_apps api to call
// (san_remote_apps.NewClient(url, san_remote_apps.WithBrowser(...))).
func WithRemote(r *san_remote_apps.Client) Option { return func(c *Client) { c.remote = r } }

// WithThumbnailMax sets the most bytes Thumbnail reads (default
// DefaultThumbnailMax); more is ErrTooLarge.
func WithThumbnailMax(n int64) Option { return func(c *Client) { c.thumbMax = n } }

// New makes a Client.
func New(opts ...Option) *Client {
	c := &Client{thumbMax: DefaultThumbnailMax}
	for _, o := range opts {
		o(c)
	}
	if c.http == nil {
		c.http = &http.Client{Timeout: DefaultTimeout}
	}
	return c
}

// Remote is the San Remote client given with WithRemote, nil without one.
func (c *Client) Remote() *san_remote_apps.Client { return c.remote }
