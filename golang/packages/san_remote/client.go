// Package san_remote is San Remote as a reusable Go module: the service
// that drives a real Chrome or Edge through the San Remote extension (the
// hub the extension attaches to, every site service with its injected
// scripts, and the server package an app embeds), plus a typed client SDK
// for calling a running san_remote api from other Go code (the user,
// 2026-11-29: "the responsibility San remote in packages is provide
// reusable service and SDK client that can use in other golang code").
//
// The client:
//
//	sr := san_remote.NewClient("http://127.0.0.1:7478", san_remote.WithBrowser("Chrome"))
//	res, err := sr.Threads().Post(ctx, &threadsv1.PostRequest{Text: "hi", At: at})
//	if errors.Is(err, san_remote.ErrRefused) { ... }
//
// Every request gets the client's browser in its `browser` field (unless it
// names one itself), the client's timeout, and its error mapped to an
// *Error that errors.Is matches against ErrInvalid, ErrRefused, ErrNotThere
// and the others in errors.go. Embedding the service itself (hub + site
// services, as the tower does): see the server package.
package san_remote

//go:generate go run ./internal/gensdk

import (
	"context"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// DefaultURL is where `san_remote api` (and the tower's Browser Remote
// Server) serve the site services.
const DefaultURL = "http://127.0.0.1:7478"

// Client calls a san_remote api: RemoteService and every site service,
// each through its accessor (Threads(), Medium(), Remote(), ...). It is
// safe for concurrent use.
type Client struct {
	url         string
	http        connect.HTTPClient
	browser     string
	timeout     time.Duration
	connectOpts []connect.ClientOption
	raw         clients
}

// Option sets up a Client.
type Option func(*Client)

// WithBrowser names the attached browser (its id or name, as `san_remote
// browsers` lists it) that every request goes to. Empty, san_remote takes
// the only browser attached.
func WithBrowser(browser string) Option {
	return func(c *Client) { c.browser = browser }
}

// WithTimeout bounds every call: the one place for timeouts. Zero (the
// default) adds none, since a post or an answer can take minutes; the
// caller's context still ends a call.
func WithTimeout(d time.Duration) Option {
	return func(c *Client) { c.timeout = d }
}

// WithHTTPClient sends the calls through hc instead of http.DefaultClient.
func WithHTTPClient(hc connect.HTTPClient) Option {
	return func(c *Client) { c.http = hc }
}

// WithConnectOptions adds options to every generated Connect client (an
// interceptor of the caller's, connect.WithGRPC, ...).
func WithConnectOptions(opts ...connect.ClientOption) Option {
	return func(c *Client) { c.connectOpts = append(c.connectOpts, opts...) }
}

// NewClient is a client of the san_remote api at url (DefaultURL when
// empty), such as http://127.0.0.1:7478.
func NewClient(url string, opts ...Option) *Client {
	if url == "" {
		url = DefaultURL
	}
	c := &Client{url: url, http: http.DefaultClient}
	for _, o := range opts {
		o(c)
	}
	// The browser interceptor goes first so a caller's own interceptors see
	// the request as it is sent.
	c.connectOpts = append([]connect.ClientOption{connect.WithInterceptors(pickBrowser(c.browser))}, c.connectOpts...)
	c.newClients()
	return c
}

// URL is the api the client calls.
func (c *Client) URL() string { return c.url }

// Browser is the browser the client's requests go to ("" for the only one).
func (c *Client) Browser() string { return c.browser }

// call runs one unary RPC with the client's timeout and maps its error.
func call[Req, Res any](ctx context.Context, c *Client, fn func(context.Context, *connect.Request[Req]) (*connect.Response[Res], error), req *Req) (*Res, error) {
	if c.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}
	if req == nil {
		req = new(Req)
	}
	res, err := fn(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, wrap(err)
	}
	return res.Msg, nil
}

// ServerStream is the messages of a server-streaming call, from a wrapper
// such as Vidara().DownloadVideoProgress:
//
//	st, err := sr.Vidara().DownloadVideoProgress(ctx, req)
//	if err != nil { ... }
//	defer st.Close()
//	for st.Receive() {
//		ev := st.Msg()
//	}
//	if err := st.Err(); err != nil { ... } // an *Error, as a call's
//
// The client's timeout bounds the whole stream. Close it when done (it ends
// the call when the stream is left early).
type ServerStream[Res any] struct {
	s      *connect.ServerStreamForClient[Res]
	cancel context.CancelFunc
}

// Receive waits for the next message: false once the stream has ended or
// failed (see Err).
func (s *ServerStream[Res]) Receive() bool { return s.s.Receive() }

// Msg is the message Receive got.
func (s *ServerStream[Res]) Msg() *Res { return s.s.Msg() }

// Err is why the stream ended: nil when the service ended it, else its
// error mapped as a call's (an *Error matching ErrRefused, ...).
func (s *ServerStream[Res]) Err() error {
	if err := s.s.Err(); err != nil {
		return wrap(err)
	}
	return nil
}

// Close ends the call and frees it.
func (s *ServerStream[Res]) Close() error {
	defer s.cancel()
	return s.s.Close()
}

// serverStream starts one server-streaming RPC with the client's timeout.
func serverStream[Req, Res any](ctx context.Context, c *Client, fn func(context.Context, *connect.Request[Req]) (*connect.ServerStreamForClient[Res], error), req *Req) (*ServerStream[Res], error) {
	cancel := context.CancelFunc(func() {})
	if c.timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
	}
	if req == nil {
		req = new(Req)
	}
	s, err := fn(ctx, connect.NewRequest(req))
	if err != nil {
		cancel()
		return nil, wrap(err)
	}
	return &ServerStream[Res]{s: s, cancel: cancel}, nil
}

// pickBrowser fills every request's `browser` field (each san_remote
// request has one: the attached browser's id or name) with the client's
// browser, unless the request names one itself; the same interceptor the
// tower puts on its San Remote connections.
type pickBrowser string

func (b pickBrowser) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		setBrowser(req.Any(), string(b))
		return next(ctx, req)
	}
}

func (b pickBrowser) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return func(ctx context.Context, spec connect.Spec) connect.StreamingClientConn {
		return browserConn{next(ctx, spec), string(b)}
	}
}

func (pickBrowser) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return next
}

// browserConn names the browser on each message a client stream sends.
type browserConn struct {
	connect.StreamingClientConn
	browser string
}

func (c browserConn) Send(msg any) error {
	setBrowser(msg, c.browser)
	return c.StreamingClientConn.Send(msg)
}

// setBrowser sets msg's string field `browser` to browser, when msg is a
// message with that field and it is empty.
func setBrowser(msg any, browser string) {
	m, ok := msg.(proto.Message)
	if !ok || browser == "" {
		return
	}
	r := m.ProtoReflect()
	f := r.Descriptor().Fields().ByName("browser")
	if f == nil || f.Kind() != protoreflect.StringKind || f.IsList() || r.Get(f).String() != "" {
		return
	}
	r.Set(f, protoreflect.ValueOfString(browser))
}
