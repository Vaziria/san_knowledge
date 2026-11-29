// Package san_moviemov is a client of the API of a site made from
// web_movie (php/apps/web_movie: MovieMov, https://moviemov.id; its
// docs/API.md and docs/openapi.json), over plain net/http, for an admin:
// login and logout, movies, categories, tags, users, stats and reports
// (the user, 2026-11-27: "1c": a wider SDK covering the admin parts). It
// leaves out the push endpoints (GET /push, POST /push/messages) (the
// user, 2026-11-27: "B").
//
// It is a bare client (the user, 2026-11-27: "2b"): New takes a token got
// from Login, and each method makes exactly one HTTP call. It keeps no
// token, does not log in again when the site refuses one and holds no
// rate limit: a caller that wants those (the tower's Sessions) builds them
// on top. Results are the site's JSON as json.RawMessage, with only small
// fixed shapes typed (User, Page, LoginResult, Error) (the user,
// 2026-11-27: "3a").
package san_moviemov

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultBase is MovieMov's own API.
const DefaultBase = "https://moviemov.id/api"

// DefaultDeviceName names the tokens Login gets, as the site lists them,
// when no WithDeviceName is given.
const DefaultDeviceName = "san_moviemov"

// DefaultUserAgent is the User-Agent sent when no WithUserAgent is given.
const DefaultUserAgent = "san_moviemov"

// MaxThumbnail is the largest thumbnail file the site takes: 2 MB, as
// Laravel counts it (max:2048, in kilobytes).
const MaxThumbnail = 2048 * 1024

// maxAnswer is the most of an answer that is read.
const maxAnswer = 32 << 20

var defaultHTTP = &http.Client{Timeout: 60 * time.Second}

// Option sets how a Client or Login calls the site.
type Option func(*options)

type options struct {
	http       *http.Client
	deviceName string
	userAgent  string
}

// WithHTTPClient sends the requests through hc (default: a 60 s timeout).
func WithHTTPClient(hc *http.Client) Option {
	return func(o *options) {
		if hc != nil {
			o.http = hc
		}
	}
}

// WithDeviceName names the token Login asks for (device_name, at most 100
// characters); DefaultDeviceName when not given.
func WithDeviceName(name string) Option {
	return func(o *options) {
		if name != "" {
			o.deviceName = name
		}
	}
}

// WithUserAgent sets the User-Agent header; DefaultUserAgent when not
// given.
func WithUserAgent(ua string) Option {
	return func(o *options) {
		if ua != "" {
			o.userAgent = ua
		}
	}
}

func makeOptions(opts []Option) options {
	o := options{http: defaultHTTP, deviceName: DefaultDeviceName, userAgent: DefaultUserAgent}
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

// normBase trims base and its trailing slashes; "" is DefaultBase.
func normBase(base string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return DefaultBase
	}
	return base
}

// Client calls one site's API with one token.
type Client struct {
	base  string
	token string
	o     options
}

// New is a client of the API at base (such as DefaultBase; "" is
// DefaultBase) that sends token as a bearer. An empty token calls the
// public routes only (GET /movies, /categories, /tags and one of each);
// the others answer 401.
func New(base, token string, opts ...Option) *Client {
	return &Client{base: normBase(base), token: token, o: makeOptions(opts)}
}

// Base is the site's API the client calls.
func (c *Client) Base() string { return c.base }

// User is an admin, as POST /login and GET /me give it.
type User struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// LoginResult is what POST /login gives: the token (it never expires;
// Logout revokes it) and the admin it is for.
type LoginResult struct {
	Token string `json:"token"`
	User  User   `json:"user"`
}

// ErrNoToken is a login the site answered without a token: base is not
// the site's API.
var ErrNoToken = errors.New("MovieMov: the site gave no token")

// Login asks the site at base for a token (POST /login) for an admin's
// email and password, named by WithDeviceName. Wrong credentials, or a
// user who is not an admin, are an *Error of status 422; the site takes 5
// tries a minute from one address (429).
func Login(ctx context.Context, base, email, password string, opts ...Option) (LoginResult, error) {
	c := New(base, "", opts...)
	var res LoginResult
	err := c.do(ctx, http.MethodPost, "/login", nil, jsonOf(map[string]string{"email": email, "password": password, "device_name": c.o.deviceName}), &res)
	if err == nil && res.Token == "" {
		err = ErrNoToken
	}
	return res, err
}

// body is a request's body and its type.
type body struct {
	contentType string
	data        []byte
	err         error
}

// jsonOf is v as a JSON body.
func jsonOf(v any) body {
	b, err := json.Marshal(v)
	return body{contentType: "application/json", data: b, err: err}
}

// do sends one request and decodes the answer into result when it is not
// nil. The token goes in a header, never in the URL, so it stays out of
// errors.
func (c *Client) do(ctx context.Context, method, p string, query url.Values, b body, result any) error {
	if b.err != nil {
		return b.err // a field a form cannot hold, before anything is sent
	}
	u := c.base + p
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var rd io.Reader
	if b.data != nil {
		rd = bytes.NewReader(b.data)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return fmt.Errorf("MovieMov: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.o.userAgent)
	if b.contentType != "" {
		req.Header.Set("Content-Type", b.contentType)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	res, err := c.o.http.Do(req)
	if err != nil {
		return fmt.Errorf("MovieMov does not answer at %s: %w", c.base, unwrapURL(err))
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	if err != nil {
		return fmt.Errorf("MovieMov: reading the answer: %w", err)
	}
	if res.StatusCode >= 300 {
		return siteError(res, data)
	}
	if result != nil && len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, result); err != nil {
			return fmt.Errorf("MovieMov answered %s with something else than JSON (%s): is the Base URI the site's API, such as %s?", req.URL.Path, snippet(data), DefaultBase)
		}
	}
	return nil
}

// unwrapURL drops url.Error's "Post \"https://...\":", which repeats the
// address.
func unwrapURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// snippet is the start of an answer that is not JSON, on one line.
func snippet(data []byte) string {
	s := strings.Join(strings.Fields(string(data)), " ")
	if len(s) > 80 {
		s = s[:80] + "..."
	}
	if s == "" {
		return "empty"
	}
	return s
}
