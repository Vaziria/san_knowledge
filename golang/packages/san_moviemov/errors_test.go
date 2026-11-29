package san_moviemov_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wargasipil/san_moviemov"
)

// A movie with a thumbnail goes as a form: lists as name[], a bool as 1,
// an int as text, an empty list as an empty value, and the file with its
// name and type; an update with a file is a POST.
func TestMultipart(t *testing.T) {
	s := newSite(t)
	c := san_moviemov.New(s.api(), "1|abc")
	jpeg := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, make([]byte, 100)...)
	m := san_moviemov.Movie{Fields: map[string]any{"title": "Night Train", "tags": []string{}, "categories": []string{"Drama, Noir", "Thriller"},
		"remove_thumbnail": true, "release_year": 2024, "synopsis": nil}, Thumbnail: &san_moviemov.File{Name: "D:/x/clip_thumb.jpg", Data: jpeg}}
	s.reply(201, `{"data":{"slug":"night-train"}}`)
	if raw, err := c.CreateMovie(ctx, m); err != nil || string(raw) != `{"slug":"night-train"}` {
		t.Fatalf("CreateMovie = %s, %v", raw, err)
	}
	q := s.last(t)
	if q.Method != "POST" || q.Path != "/api/movies" || !strings.HasPrefix(q.ContentType, "multipart/form-data; boundary=") || q.Auth != "Bearer 1|abc" {
		t.Errorf("request = %+v", q)
	}
	f := q.Form
	if f.Get("title") != "Night Train" || strings.Join(f["categories[]"], "|") != "Drama, Noir|Thriller" || len(f["tags"]) != 1 || f.Get("tags") != "" ||
		f.Get("remove_thumbnail") != "1" || f.Get("release_year") != "2024" || len(f["synopsis"]) != 1 || f.Get("synopsis") != "" {
		t.Errorf("form = %v", f)
	}
	if q.File != "clip_thumb.jpg" || q.FileType != "image/jpeg" || len(q.FileData) != 104 {
		t.Errorf("file = %q %q %d bytes", q.File, q.FileType, len(q.FileData))
	}

	s.reply(200, `{"data":{"slug":"night-train"}}`)
	if _, err := c.UpdateMovie(ctx, "night-train", m); err != nil {
		t.Fatal(err)
	}
	if q := s.last(t); q.Method != "POST" || q.Path != "/api/movies/night-train" || q.File != "clip_thumb.jpg" {
		t.Errorf("update = %+v", q)
	}

	// A field a form cannot hold is refused before anything is sent.
	m.Fields = map[string]any{"rating": 7.5}
	if _, err := c.CreateMovie(ctx, m); err == nil || !strings.Contains(err.Error(), "field rating: float64 cannot go in a form") {
		t.Errorf("float: %v", err)
	}
	if len(s.got) != 0 {
		t.Error("a bad form was sent")
	}
}

// Errors: a 422 names each field in the site's order, a 401 is one call
// with no new login, a page that is not the API says so, and a client
// without a token sends no Authorization.
func TestErrors(t *testing.T) {
	s := newSite(t)
	c := san_moviemov.New(s.api(), "1|abc")

	s.reply(422, `{"message":"The title field is required. (and 1 more error)","errors":{"title":["The title field is required."],"embed_url":["The embed url field is required.","The embed url field must be a valid URL."]}}`)
	_, err := c.CreateMovie(ctx, san_moviemov.Movie{Fields: map[string]any{"synopsis": "x"}})
	if err == nil || err.Error() != "MovieMov: title: The title field is required.; embed_url: The embed url field is required. The embed url field must be a valid URL. (422)" {
		t.Errorf("422 = %v", err)
	}
	var e *san_moviemov.Error
	if !errors.As(err, &e) || e.Status != 422 || len(e.Fields) != 2 || e.Fields[0].Field != "title" || e.Fields[1].Field != "embed_url" || len(e.Fields[1].Messages) != 2 {
		t.Errorf("fields = %+v", e)
	}
	s.last(t)

	s.reply(401, `{"message":"Unauthenticated."}`)
	if _, err := c.Me(ctx); !san_moviemov.IsStatus(err, 401) || err.Error() != "MovieMov: Unauthenticated. (401)" {
		t.Errorf("401 = %v", err)
	}
	s.last(t) // one call: no login again

	s.reply(403, `{"message":"Only admins can list drafts and scheduled movies."}`)
	if _, err := c.Movies(ctx, nil); !san_moviemov.IsStatus(err, 403) || san_moviemov.IsStatus(err, 401) {
		t.Errorf("403 = %v", err)
	}
	s.last(t)

	s.reply(404, `<!DOCTYPE html><html><body>Not Found</body></html>`)
	if err := c.DeleteMovie(ctx, "gone"); !san_moviemov.IsStatus(err, 404) || err.Error() != "MovieMov: 404 Not Found, not JSON (<!DOCTYPE html><html><body>Not Found</body></html>) (404)" {
		t.Errorf("404 = %v", err)
	}
	s.last(t)

	s.reply(500, ``)
	if _, err := c.Stats(ctx); !san_moviemov.IsStatus(err, 500) || !strings.Contains(err.Error(), "not JSON (empty)") {
		t.Errorf("500 = %v", err)
	}
	s.last(t)

	s.reply(200, `<html>a shop</html>`)
	if _, err := c.Reports(ctx); err == nil || err.Error() != "MovieMov answered /api/reports with something else than JSON (<html>a shop</html>): is the Base URI the site's API, such as https://moviemov.id/api?" {
		t.Errorf("not JSON = %v", err)
	}
	s.last(t)

	// No token: no Authorization header.
	s.reply(200, `{"data":[]}`)
	if _, err := san_moviemov.New(s.api(), "").Categories(ctx); err != nil {
		t.Fatal(err)
	}
	if q := s.last(t); q.Auth != "" {
		t.Errorf("auth = %q", q.Auth)
	}

	// No site: says where, without the token.
	dead := httptest.NewServer(http.NotFoundHandler())
	base := dead.URL + "/api"
	dead.Close()
	_, err = san_moviemov.New(base, "1|abc").Me(ctx)
	if err == nil || !strings.HasPrefix(err.Error(), "MovieMov does not answer at "+base+": ") || strings.Contains(err.Error(), "abc") {
		t.Errorf("no site: %v", err)
	}
}

func TestBase(t *testing.T) {
	for in, want := range map[string]string{"": san_moviemov.DefaultBase, " https://x.test/api/ ": "https://x.test/api"} {
		if got := san_moviemov.New(in, "").Base(); got != want {
			t.Errorf("New(%q).Base() = %q, want %q", in, got, want)
		}
	}
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{
		"night-train":                            "night-train",
		" night_train_2 ":                        "night_train_2",
		"https://moviemov.id/movies/night-train": "night-train",
		"https://moviemov.id/en/movies/night-train?server=2#player": "night-train",
		"/movies/night-train/":                        "night-train",
		"http://localhost:8000/movies/kereta%20malam": "",
		"":                                    "",
		"night train":                         "",
		"https://moviemov.id/category/sci-fi": "",
	} {
		got, err := san_moviemov.Slug(in)
		if (err != nil) != (want == "") || got != want {
			t.Errorf("Slug(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestImageType(t *testing.T) {
	for want, data := range map[string][]byte{
		"image/jpeg": {0xFF, 0xD8, 0xFF, 0xDB},
		"image/png":  []byte("\x89PNG\r\n\x1a\n...."),
		"image/webp": []byte("RIFF\x10\x00\x00\x00WEBPVP8 "),
		"":           []byte("GIF89a......"),
	} {
		if got := san_moviemov.ImageType(data); got != want {
			t.Errorf("ImageType(%q) = %q, want %q", data[:6], got, want)
		}
	}
}
