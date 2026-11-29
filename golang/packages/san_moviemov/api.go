package san_moviemov

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
)

// Logout revokes the client's token (POST /logout).
func (c *Client) Logout(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/logout", nil, body{}, nil)
}

// Me is the admin the token is for (GET /me).
func (c *Client) Me(ctx context.Context) (User, error) {
	var u User
	err := c.do(ctx, http.MethodGet, "/me", nil, body{}, &u)
	return u, err
}

// Page is a page of a list (movies, users): the items as the site gives
// them, and where the page is.
type Page struct {
	Data []json.RawMessage `json:"data"`
	Meta struct {
		CurrentPage int `json:"current_page"`
		LastPage    int `json:"last_page"`
		PerPage     int `json:"per_page"` // GET /users does not give it: 50
		Total       int `json:"total"`
	} `json:"meta"`
}

// dataAnswer is the site's {"data": ...}.
type dataAnswer struct {
	Data json.RawMessage `json:"data"`
}

// listAnswer is the site's {"data": [...]}.
type listAnswer struct {
	Data []json.RawMessage `json:"data"`
}

// Movies lists one page of movies (GET /movies) with query: q, category,
// tags, sort, dir, status, per_page, page. Drafts and scheduled movies
// need an admin's token (403 without).
func (c *Client) Movies(ctx context.Context, query url.Values) (Page, error) {
	var p Page
	err := c.do(ctx, http.MethodGet, "/movies", query, body{}, &p)
	return p, err
}

// Movie is movie slug as the site gives it (GET /movies/{slug}); a draft
// or a scheduled one is a 404 without an admin's token.
func (c *Client) Movie(ctx context.Context, slug string) (json.RawMessage, error) {
	return c.one(ctx, http.MethodGet, "/movies/"+url.PathEscape(slug), body{})
}

// CreateMovie creates a movie (POST /movies) and returns it as the site
// gives it.
func (c *Client) CreateMovie(ctx context.Context, m Movie) (json.RawMessage, error) {
	return c.one(ctx, http.MethodPost, "/movies", m.body())
}

// UpdateMovie changes the fields m has of movie slug: PATCH with JSON, or
// POST with multipart when it has a thumbnail file (PHP reads uploaded
// files on POST only).
func (c *Client) UpdateMovie(ctx context.Context, slug string, m Movie) (json.RawMessage, error) {
	method := http.MethodPatch
	if m.Thumbnail != nil {
		method = http.MethodPost
	}
	return c.one(ctx, method, "/movies/"+url.PathEscape(slug), m.body())
}

// DeleteMovie deletes movie slug (DELETE /movies/{slug}); one not there is
// an *Error of status 404.
func (c *Client) DeleteMovie(ctx context.Context, slug string) error {
	return c.do(ctx, http.MethodDelete, "/movies/"+url.PathEscape(slug), nil, body{}, nil)
}

// Categories lists the site's categories by name (GET /categories, a
// public list): id, name, slug, description, movies_count (of published
// movies) and url.
func (c *Client) Categories(ctx context.Context) ([]json.RawMessage, error) {
	return c.list(ctx, "/categories", nil)
}

// Category is category slug (GET /categories/{slug}, public).
func (c *Client) Category(ctx context.Context, slug string) (json.RawMessage, error) {
	return c.one(ctx, http.MethodGet, "/categories/"+url.PathEscape(slug), body{})
}

// CreateCategory creates a category (POST /categories) from fields: name
// (required), slug (made from the name when left out) and description.
func (c *Client) CreateCategory(ctx context.Context, fields map[string]any) (json.RawMessage, error) {
	return c.one(ctx, http.MethodPost, "/categories", jsonOf(fields))
}

// UpdateCategory changes the fields given of category slug (PATCH
// /categories/{slug}): name, slug and/or description.
func (c *Client) UpdateCategory(ctx context.Context, slug string, fields map[string]any) (json.RawMessage, error) {
	return c.one(ctx, http.MethodPatch, "/categories/"+url.PathEscape(slug), jsonOf(fields))
}

// DeleteCategory deletes category slug (DELETE /categories/{slug}); its
// movies stay.
func (c *Client) DeleteCategory(ctx context.Context, slug string) error {
	return c.do(ctx, http.MethodDelete, "/categories/"+url.PathEscape(slug), nil, body{}, nil)
}

// Tags lists the tags of the site's published movies, the most used first
// (GET /tags, a public list): id, name, slug, movies_count and url. With
// an admin's token, query all=1 lists the unused ones too.
func (c *Client) Tags(ctx context.Context, query url.Values) ([]json.RawMessage, error) {
	return c.list(ctx, "/tags", query)
}

// Tag is tag slug (GET /tags/{slug}, public).
func (c *Client) Tag(ctx context.Context, slug string) (json.RawMessage, error) {
	return c.one(ctx, http.MethodGet, "/tags/"+url.PathEscape(slug), body{})
}

// CreateTag creates a tag (POST /tags) from fields: name (required) and
// slug (made from the name when left out).
func (c *Client) CreateTag(ctx context.Context, fields map[string]any) (json.RawMessage, error) {
	return c.one(ctx, http.MethodPost, "/tags", jsonOf(fields))
}

// UpdateTag changes the fields given of tag slug (PATCH /tags/{slug}):
// name and/or slug.
func (c *Client) UpdateTag(ctx context.Context, slug string, fields map[string]any) (json.RawMessage, error) {
	return c.one(ctx, http.MethodPatch, "/tags/"+url.PathEscape(slug), jsonOf(fields))
}

// DeleteTag deletes tag slug (DELETE /tags/{slug}); its movies stay.
func (c *Client) DeleteTag(ctx context.Context, slug string) error {
	return c.do(ctx, http.MethodDelete, "/tags/"+url.PathEscape(slug), nil, body{}, nil)
}

// Users lists one page of the site's users, newest first, 50 a page (GET
// /users) with query: q (in name and email), page.
func (c *Client) Users(ctx context.Context, query url.Values) (Page, error) {
	var p Page
	err := c.do(ctx, http.MethodGet, "/users", query, body{}, &p)
	return p, err
}

// Stats is the site's active users (GET /stats) as it gives them:
// {"totals": ..., "daily": [...], "monthly": [...]}.
func (c *Client) Stats(ctx context.Context) (json.RawMessage, error) {
	var raw json.RawMessage
	err := c.do(ctx, http.MethodGet, "/stats", nil, body{}, &raw)
	return raw, err
}

// Reports lists the movies with open broken-video reports, most reported
// first (GET /reports).
func (c *Client) Reports(ctx context.Context) ([]json.RawMessage, error) {
	return c.list(ctx, "/reports", nil)
}

// ResolveReport marks every open report of movie slug fixed (POST
// /reports/{slug}/resolve) and says how many there were.
func (c *Client) ResolveReport(ctx context.Context, slug string) (int, error) {
	var a struct {
		Resolved int `json:"resolved"`
	}
	err := c.do(ctx, http.MethodPost, "/reports/"+url.PathEscape(slug)+"/resolve", nil, body{}, &a)
	return a.Resolved, err
}

// one sends a call whose answer is {"data": item} and returns the item.
func (c *Client) one(ctx context.Context, method, p string, b body) (json.RawMessage, error) {
	var a dataAnswer
	err := c.do(ctx, method, p, nil, b, &a)
	return a.Data, err
}

// list reads a list's data.
func (c *Client) list(ctx context.Context, p string, query url.Values) ([]json.RawMessage, error) {
	var a listAnswer
	err := c.do(ctx, http.MethodGet, p, query, body{}, &a)
	return a.Data, err
}
