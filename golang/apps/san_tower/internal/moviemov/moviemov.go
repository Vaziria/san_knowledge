// Package moviemov is the tower's side of the API of a site made from
// web_movie (php/apps/web_movie: MovieMov, https://moviemov.id): what the
// tower's MovieMov connection and steps use, over the bare client
// github.com/wargasipil/san_moviemov, logged in as an admin.
//
// The site gives a Sanctum token for an email and password (POST /login, 5
// tries a minute from one address), which never expires. Sessions keeps one
// per connection, in memory, so a step does not log in on every run: a
// connection whose base URI, username or password changed logs in anew,
// and a token the site refuses (401, or 403 on a public route) is replaced
// once. The token cache, the login again and the login limit stay here,
// not in the client (the user, 2026-11-27: "2b").
package moviemov

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	sdk "github.com/wargasipil/san_moviemov"
)

// DefaultBase is MovieMov's own API.
const DefaultBase = sdk.DefaultBase

// DeviceName names the tokens the tower gets, as the site lists them.
const DeviceName = "san-tower"

// LoginsPerMinute is the site's limit on POST /login from one address
// (throttle:5,1): the tower keeps under it on its own.
const LoginsPerMinute = 5

// MaxThumbnail is the largest thumbnail file the site takes: 2 MB, as
// Laravel counts it (max:2048, in kilobytes).
const MaxThumbnail = sdk.MaxThumbnail

// userAgent is the User-Agent of the tower's calls.
const userAgent = "san_tower"

// The client's types, under the names the tower's code uses.
type (
	User       = sdk.User
	Error      = sdk.Error
	FieldError = sdk.FieldError
	File       = sdk.File
	Movie      = sdk.Movie
	Page       = sdk.Page
)

// IsStatus says whether err is the site answering status.
func IsStatus(err error, status int) bool { return sdk.IsStatus(err, status) }

// ImageType is the picture's MIME type by its first bytes: image/jpeg,
// image/png or image/webp, the ones the site takes, else "".
func ImageType(data []byte) string { return sdk.ImageType(data) }

// Slug reads a movie as people give it: its slug, or its page's link.
func Slug(s string) (string, error) { return sdk.Slug(s) }

// Login is an admin's login on a site.
type Login struct {
	Base, Email, Password string
}

// key tells logins apart without keeping the password in clear: a token is
// kept for one connection and one key.
func (l Login) key() string {
	sum := sha256.Sum256([]byte(l.Base + "\x00" + l.Email + "\x00" + l.Password))
	return hex.EncodeToString(sum[:])
}

// ErrTooManyLogins is the tower holding a login back: it logged in to the
// site LoginsPerMinute times in the last minute.
var ErrTooManyLogins = errors.New("too many logins")

// Sessions keeps the tokens of the tower's MovieMov connections, by
// connection id, each with the key of the login it was got with.
type Sessions struct {
	// HTTP is the client calls go through; a 60 s timeout when nil.
	HTTP *http.Client
	// Now is the clock, for the login limit; time.Now when nil.
	Now func() time.Time

	mu      sync.Mutex
	tokens  map[uint32]token
	logins  map[string][]time.Time // when the tower logged in, by base URI
	loginMu sync.Mutex             // one login at a time
}

type token struct {
	key, value string
	user       User
}

func NewSessions() *Sessions { return &Sessions{} }

func (s *Sessions) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Sessions) client() *http.Client {
	if s.HTTP != nil {
		return s.HTTP
	}
	return defaultHTTP
}

var defaultHTTP = &http.Client{Timeout: 60 * time.Second}

// Client is the API of connection id's site, logged in with l. Log, when
// not nil, gets a line for each login, never the password or the token.
func (s *Sessions) Client(id uint32, l Login, log func(string)) *Client {
	l.Base = strings.TrimRight(strings.TrimSpace(l.Base), "/")
	if l.Base == "" {
		l.Base = DefaultBase
	}
	return &Client{s: s, id: id, login: l, log: log}
}

// Forget drops connection id's token, as when the connection is deleted.
func (s *Sessions) Forget(id uint32) {
	s.mu.Lock()
	delete(s.tokens, id)
	s.mu.Unlock()
}

// Client calls one site as one admin.
type Client struct {
	s     *Sessions
	id    uint32
	login Login
	log   func(string)
}

func (c *Client) logf(format string, args ...any) {
	if c.log != nil {
		c.log(fmt.Sprintf(format, args...))
	}
}

// Base is the site's API the client calls.
func (c *Client) Base() string { return c.login.Base }

// options are the client's options for the tower: its HTTP client, user
// agent and device name.
func (c *Client) options() []sdk.Option {
	return []sdk.Option{sdk.WithHTTPClient(c.s.client()), sdk.WithUserAgent(userAgent), sdk.WithDeviceName(DeviceName)}
}

// api is the bare client with tok ("" for the public lists).
func (c *Client) api(tok string) *sdk.Client {
	return sdk.New(c.login.Base, tok, c.options()...)
}

// token is the connection's token for the client's login: the kept one,
// unless it is stale (the one the site just refused), else a new login;
// fresh says it is a new one.
func (c *Client) token(ctx context.Context, stale string) (t token, fresh bool, err error) {
	key := c.login.key()
	kept := func() (token, bool) {
		c.s.mu.Lock()
		defer c.s.mu.Unlock()
		t, ok := c.s.tokens[c.id]
		return t, ok && t.key == key && t.value != stale
	}
	if t, ok := kept(); ok {
		return t, false, nil
	}
	c.s.loginMu.Lock()
	defer c.s.loginMu.Unlock()
	if t, ok := kept(); ok { // another run logged in meanwhile
		return t, false, nil
	}
	if t, err = c.logIn(ctx); err != nil {
		return token{}, false, err
	}
	c.s.mu.Lock()
	if c.s.tokens == nil {
		c.s.tokens = make(map[uint32]token)
	}
	c.s.tokens[c.id] = t
	c.s.mu.Unlock()
	return t, true, nil
}

// logIn asks the site for a token (POST /login), unless the tower already
// logged in to it LoginsPerMinute times in the last minute.
func (c *Client) logIn(ctx context.Context) (token, error) {
	if c.login.Email == "" || c.login.Password == "" {
		return token{}, errors.New("MovieMov: the connection needs the admin's email and password")
	}
	now := c.s.now()
	c.s.mu.Lock()
	recent := slices.DeleteFunc(slices.Clone(c.s.logins[c.login.Base]), func(at time.Time) bool { return now.Sub(at) >= time.Minute })
	if len(recent) >= LoginsPerMinute {
		c.s.mu.Unlock()
		wait := (time.Minute - now.Sub(recent[0]) + time.Second - 1) / time.Second
		return token{}, fmt.Errorf("MovieMov: %w: the tower tried to log in to %s %d times in the last minute, the most the site allows; try again in %ds", ErrTooManyLogins, c.login.Base, LoginsPerMinute, wait)
	}
	if c.s.logins == nil {
		c.s.logins = make(map[string][]time.Time)
	}
	c.s.logins[c.login.Base] = append(recent, now)
	c.s.mu.Unlock()

	res, err := sdk.Login(ctx, c.login.Base, c.login.Email, c.login.Password, c.options()...)
	var e *Error
	switch {
	case errors.As(err, &e) && e.Status == http.StatusUnprocessableEntity:
		return token{}, fmt.Errorf("MovieMov login as %s at %s: %w: check the connection's username and password (only admins can log in)", c.login.Email, c.login.Base, err)
	case errors.As(err, &e) && e.Status == http.StatusTooManyRequests:
		return token{}, fmt.Errorf("MovieMov login as %s at %s: %w: the site takes 5 logins a minute from one address; wait a minute", c.login.Email, c.login.Base, err)
	case errors.As(err, &e) && (e.Status == http.StatusNotFound || e.Status == http.StatusMethodNotAllowed):
		return token{}, fmt.Errorf("MovieMov login at %s: %w: is the Base URI the site's API, such as %s?", c.login.Base, err, DefaultBase)
	case errors.Is(err, sdk.ErrNoToken):
		return token{}, fmt.Errorf("MovieMov login at %s: the site gave no token: is the Base URI the site's API, such as %s?", c.login.Base, DefaultBase)
	case err != nil:
		return token{}, fmt.Errorf("MovieMov login at %s: %w", c.login.Base, err)
	}
	c.logf("logged in to %s as %s (a new token, %s)", c.login.Base, res.User.Email, DeviceName)
	return token{key: c.login.key(), value: res.Token, user: res.User}, nil
}

// call makes one call of the client with the connection's token. A kept
// token the site refuses is replaced by a new login, once; a new one it
// refuses is the error. Refusing is 401, or 403 on a public route such as
// GET /movies, which reads a revoked token as no token: "Only admins can
// list drafts and scheduled movies." (only admins can log in, so a new
// token is an admin's).
func (c *Client) call(ctx context.Context, do func(api *sdk.Client) error) error {
	t, fresh, err := c.token(ctx, "")
	if err != nil {
		return err
	}
	err = do(c.api(t.value))
	if !(IsStatus(err, http.StatusUnauthorized) || IsStatus(err, http.StatusForbidden)) || fresh {
		return err
	}
	var e *Error
	errors.As(err, &e)
	c.logf("the site refused the kept token (%d): logging in again", e.Status)
	if t, _, err = c.token(ctx, t.value); err != nil {
		return err
	}
	return do(c.api(t.value))
}

// Me is the admin the token is for (GET /me), logging in first when the
// connection has no token yet.
func (c *Client) Me(ctx context.Context) (u User, err error) {
	err = c.call(ctx, func(api *sdk.Client) (err error) { u, err = api.Me(ctx); return })
	return u, err
}

// CreateMovie creates a movie (POST /movies) and returns it as the site
// gives it.
func (c *Client) CreateMovie(ctx context.Context, m Movie) (raw json.RawMessage, err error) {
	err = c.call(ctx, func(api *sdk.Client) (err error) { raw, err = api.CreateMovie(ctx, m); return })
	return raw, err
}

// UpdateMovie changes the fields m has of movie slug: PATCH with JSON, or
// POST with multipart when it has a thumbnail file.
func (c *Client) UpdateMovie(ctx context.Context, slug string, m Movie) (raw json.RawMessage, err error) {
	err = c.call(ctx, func(api *sdk.Client) (err error) { raw, err = api.UpdateMovie(ctx, slug, m); return })
	return raw, err
}

// Movies lists movies (GET /movies) with query: q, category, tags, sort,
// dir, status, per_page, page.
func (c *Client) Movies(ctx context.Context, query url.Values) (p Page, err error) {
	err = c.call(ctx, func(api *sdk.Client) (err error) { p, err = api.Movies(ctx, query); return })
	return p, err
}

// DeleteMovie deletes movie slug (DELETE /movies/{slug}); one not there is
// an *Error of status 404.
func (c *Client) DeleteMovie(ctx context.Context, slug string) error {
	return c.call(ctx, func(api *sdk.Client) error { return api.DeleteMovie(ctx, slug) })
}

// Reports lists the movies with open broken-video reports, most reported
// first (GET /reports).
func (c *Client) Reports(ctx context.Context) (list []json.RawMessage, err error) {
	err = c.call(ctx, func(api *sdk.Client) (err error) { list, err = api.Reports(ctx); return })
	return list, err
}

// Categories lists the site's categories by name (GET /categories, a
// public list: no login): id, name, slug, description, movies_count (of
// published movies) and url.
func (c *Client) Categories(ctx context.Context) ([]json.RawMessage, error) {
	return c.api("").Categories(ctx)
}

// Tags lists the tags of the site's published movies, the most used first
// (GET /tags, a public list: no login): id, name, slug, movies_count and
// url.
func (c *Client) Tags(ctx context.Context) ([]json.RawMessage, error) {
	return c.api("").Tags(ctx, nil)
}

// ResolveReport marks every open report of movie slug fixed (POST
// /reports/{slug}/resolve) and says how many there were.
func (c *Client) ResolveReport(ctx context.Context, slug string) (n int, err error) {
	err = c.call(ctx, func(api *sdk.Client) (err error) { n, err = api.ResolveReport(ctx, slug); return })
	return n, err
}
