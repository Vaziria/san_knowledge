# san_moviemov

A Go client for the admin API of a site made from web_movie
(`php/apps/web_movie`: MovieMov, https://moviemov.id; its `docs/API.md` and
`docs/openapi.json`). Standard library only.

It is a bare client: `New` takes a token got from `Login`, and each method
makes exactly one HTTP call. It keeps no token, does not log in again when
the site refuses one, and holds no rate limit; the tower's
`internal/moviemov` adds those on top (a token per connection, a new login
after a 401, at most 5 logins a minute, device name `san-tower`). Results
are the site's JSON as `json.RawMessage`; only `User`, `Page`,
`LoginResult` and `Error` are typed. The push endpoints are left out.

## Use

```go
import mm "github.com/wargasipil/san_moviemov"

// Log in once: the token never expires (Logout revokes it). Only admins
// can log in; the site takes 5 tries a minute from one address.
res, err := mm.Login(ctx, mm.DefaultBase, "admin@moviemov.id", password,
	mm.WithDeviceName("uploader-bot"))
if err != nil {
	return err
}
c := mm.New(mm.DefaultBase, res.Token,
	mm.WithHTTPClient(&http.Client{Timeout: 30 * time.Second}))

me, err := c.Me(ctx) // mm.User{ID, Name, Email}

// One page of drafts, newest first.
page, err := c.Movies(ctx, url.Values{"status": {"draft"}, "sort": {"created"}, "dir": {"desc"}, "page": {"1"}})
for _, raw := range page.Data { /* each movie as the site gives it */ }
fmt.Println(page.Meta.CurrentPage, page.Meta.LastPage, page.Meta.Total)

// Create a movie: JSON, or multipart when it has a thumbnail file.
raw, err := c.CreateMovie(ctx, mm.Movie{
	Fields: map[string]any{
		"title":      "Night Train",
		"embed_url":  "https://vidara.to/e/abc",
		"categories": []string{"Drama", "Thriller"},
		"status":     "draft",
	},
	Thumbnail: &mm.File{Name: "night.jpg", Data: jpeg}, // optional, at most mm.MaxThumbnail
})

// Change some fields (PATCH, or POST with a file), then delete it.
raw, err = c.UpdateMovie(ctx, "night-train", mm.Movie{Fields: map[string]any{"status": "published"}})
err = c.DeleteMovie(ctx, "night-train")

// Categories and tags: list, one, create, update (PATCH), delete.
cats, err := c.Categories(ctx)
raw, err = c.CreateCategory(ctx, map[string]any{"name": "Sci-Fi", "description": "Space, time and robots."})
raw, err = c.UpdateTag(ctx, "korea", map[string]any{"name": "Korea Selatan"})
tags, err := c.Tags(ctx, url.Values{"all": {"1"}}) // all=1: unused tags too

// Users, stats, broken-video reports.
users, err := c.Users(ctx, url.Values{"q": {"budi"}})
stats, err := c.Stats(ctx) // {"totals":..., "daily":[...], "monthly":[...]}
reports, err := c.Reports(ctx)
n, err := c.ResolveReport(ctx, "night-train")

err = c.Logout(ctx)
```

A movie given as a link reads with `mm.Slug("https://moviemov.id/movies/night-train")`.

## Errors

The site refusing a call is an `*mm.Error` with its status, message and,
for a 422, the fields it named in its order:

```go
_, err := c.CreateMovie(ctx, mm.Movie{Fields: map[string]any{"title": ""}})
var e *mm.Error
if errors.As(err, &e) && e.Status == 422 {
	for _, f := range e.Fields {
		fmt.Println(f.Field, f.Messages) // title [The title field is required.]
	}
}
if mm.IsStatus(err, 401) { /* the token was revoked: Login again */ }
```

An answer that is not JSON (a wrong base URI) says so and names
`DefaultBase`; the token never shows in an error.

## Endpoints

| Method | Call |
| --- | --- |
| `Login(ctx, base, email, password, opts...)` | `POST /login` |
| `Logout` | `POST /logout` |
| `Me` | `GET /me` |
| `Movies(query)` | `GET /movies` (one page) |
| `Movie(slug)` | `GET /movies/{slug}` |
| `CreateMovie(m)` | `POST /movies` (JSON or multipart) |
| `UpdateMovie(slug, m)` | `PATCH /movies/{slug}`, or `POST` with a thumbnail |
| `DeleteMovie(slug)` | `DELETE /movies/{slug}` |
| `Categories`, `Category(slug)` | `GET /categories`, `GET /categories/{slug}` |
| `CreateCategory`, `UpdateCategory`, `DeleteCategory` | `POST /categories`, `PATCH`/`DELETE /categories/{slug}` |
| `Tags(query)`, `Tag(slug)` | `GET /tags`, `GET /tags/{slug}` |
| `CreateTag`, `UpdateTag`, `DeleteTag` | `POST /tags`, `PATCH`/`DELETE /tags/{slug}` |
| `Users(query)` | `GET /users` |
| `Stats` | `GET /stats` |
| `Reports` | `GET /reports` |
| `ResolveReport(slug)` | `POST /reports/{slug}/resolve` |

Options: `WithHTTPClient` (default: a 60 s timeout), `WithDeviceName`
(Login's token name, default `san_moviemov`), `WithUserAgent` (default
`san_moviemov`).

## Test

```
go vet ./... && go test -count=1 ./...
```

The tests run against an `httptest` server on 127.0.0.1; nothing calls the
real site.
