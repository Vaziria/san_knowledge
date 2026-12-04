// Package san_remote_apps is San Remote Apps as a Go module: the site
// services built on the San Remote browser bridge
// (github.com/wargasipil/san_remote) for Threads, X, Facebook, Vidara,
// Medium, LinkedIn, TikTok, YouTube, Instagram, Telegram, Shopee, Google
// Maps, Google Trends, ChatGPT, Gemini, Grok and Claude, each working in a
// tab of the user's own browser, plus a typed client SDK for calling a
// running `san_remote_apps api` (or the tower's Browser Remote Server)
// from other Go code. The bridge only carries tabs and JavaScript (the
// user, 2026-12-04: "handling site like X, thread and other should not be
// there"); the sites are here.
//
// The client:
//
//	sr := san_remote_apps.NewClient("", san_remote_apps.WithBrowser("Chrome"))
//	res, err := sr.Threads().SchedulePost(ctx, &threadsv1.SchedulePostRequest{Markdown: "hi", At: at})
//	if errors.Is(err, san_remote_apps.ErrNotSignedIn) { ... }
//
// It is the bridge's client (san_remote.Client: the browser in every
// request, the timeout, errors mapped to *Error) with one accessor per
// site service, and the sites' finer kinds of refusal (ErrNotSignedIn,
// ErrCooldown, ErrSlotsFull, ErrNotLive) on its errors. The bridge's
// options, kinds and Reason are here too, so one import is enough.
// Embedding the services (hub + site services, as the tower does): see the
// server package.
package san_remote_apps

//go:generate go run ./internal/gensdk

import (
	"github.com/wargasipil/san_remote"
)

// DefaultURL is where `san_remote_apps api` (and the tower's Browser
// Remote Server) serve the site services.
const DefaultURL = "http://127.0.0.1:7478"

// Client calls a san_remote_apps api: every site service through its
// accessor (Threads(), Medium(), ...), and RemoteService through Remote(),
// which the api passes through to serve. It is safe for concurrent use.
type Client struct {
	*san_remote.Client
	raw clients
}

// NewClient is a client of the san_remote_apps api at url (DefaultURL when
// empty), such as http://127.0.0.1:7478.
func NewClient(url string, opts ...Option) *Client {
	if url == "" {
		url = DefaultURL
	}
	opts = append([]Option{san_remote.WithErrorDetail(siteDetail)}, opts...)
	c := &Client{Client: san_remote.NewClient(url, opts...)}
	c.newClients()
	return c
}

// The bridge's client options and types, so a program needs only this
// package.
type (
	// Option sets up a Client (san_remote.Option).
	Option = san_remote.Option
	// Error is a call's error (san_remote.Error): its Connect code, the
	// service's reason, its kind and finer kind.
	Error = san_remote.Error
	// ServerStream is a server-streaming call's messages
	// (san_remote.ServerStream).
	ServerStream[Res any] = san_remote.ServerStream[Res]
)

var (
	// WithBrowser names the attached browser every request goes to.
	WithBrowser = san_remote.WithBrowser
	// WithTimeout bounds every call (default: none).
	WithTimeout = san_remote.WithTimeout
	// WithHTTPClient sends the calls through another HTTP client.
	WithHTTPClient = san_remote.WithHTTPClient
	// WithConnectOptions adds options to every generated Connect client.
	WithConnectOptions = san_remote.WithConnectOptions
	// Reason is the service's message of a call's error.
	Reason = san_remote.Reason
)
