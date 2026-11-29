package san_moviemov_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/wargasipil/san_moviemov"
)

// seen is a request the fake site got.
type seen struct {
	Method, Path, Query, Auth, ContentType, UserAgent, Accept string
	Body                                                      []byte
	Form                                                      url.Values // a multipart request's fields
	File, FileType                                            string     // its thumbnail's name and type
	FileData                                                  []byte
}

// site is a fake site on loopback: it records each request and answers
// with status and answer (200 and {} by default).
type site struct {
	*httptest.Server
	mu     sync.Mutex
	got    []seen
	status int
	answer string
}

func newSite(t *testing.T) *site {
	t.Helper()
	s := &site{status: 200, answer: "{}"}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve)) // 127.0.0.1
	t.Cleanup(s.Close)
	return s
}

func (s *site) serve(w http.ResponseWriter, r *http.Request) {
	q := seen{Method: r.Method, Path: r.URL.EscapedPath(), Query: r.URL.RawQuery, Auth: r.Header.Get("Authorization"),
		ContentType: r.Header.Get("Content-Type"), UserAgent: r.Header.Get("User-Agent"), Accept: r.Header.Get("Accept")}
	if strings.HasPrefix(q.ContentType, "multipart/form-data") {
		if err := r.ParseMultipartForm(8 << 20); err == nil {
			q.Form = url.Values(r.MultipartForm.Value)
			if fs := r.MultipartForm.File["thumbnail"]; len(fs) == 1 {
				q.File, q.FileType = fs[0].Filename, fs[0].Header.Get("Content-Type")
				f, _ := fs[0].Open()
				q.FileData, _ = io.ReadAll(f)
				f.Close()
			}
		}
	} else {
		q.Body, _ = io.ReadAll(r.Body)
	}
	s.mu.Lock()
	s.got = append(s.got, q)
	status, answer := s.status, s.answer
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	io.WriteString(w, answer)
}

// reply sets the next answers.
func (s *site) reply(status int, answer string) {
	s.mu.Lock()
	s.status, s.answer = status, answer
	s.mu.Unlock()
}

// last is the last request, and checks it was the only one since the
// previous call.
func (s *site) last(t *testing.T) seen {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.got) != 1 {
		t.Fatalf("%d requests, want 1: %+v", len(s.got), s.got)
	}
	q := s.got[0]
	s.got = nil
	return q
}

func (s *site) api() string { return s.URL + "/api" }

var ctx = context.Background()

// Login posts the credentials and the device name as JSON, without a
// token, and returns the token and the admin.
func TestLogin(t *testing.T) {
	s := newSite(t)
	s.reply(200, `{"token":"1|abc","token_type":"Bearer","user":{"id":1,"name":"Admin","email":"admin@moviemov.test"}}`)
	res, err := san_moviemov.Login(ctx, s.api()+"/", "admin@moviemov.test", "rahasia", san_moviemov.WithDeviceName("san-tower"), san_moviemov.WithUserAgent("san_tower"))
	if err != nil || res.Token != "1|abc" || res.User != (san_moviemov.User{ID: 1, Name: "Admin", Email: "admin@moviemov.test"}) {
		t.Fatalf("Login = %+v, %v", res, err)
	}
	q := s.last(t)
	if q.Method != "POST" || q.Path != "/api/login" || q.Auth != "" || q.ContentType != "application/json" || q.UserAgent != "san_tower" || q.Accept != "application/json" {
		t.Errorf("request = %+v", q)
	}
	if string(q.Body) != `{"device_name":"san-tower","email":"admin@moviemov.test","password":"rahasia"}` {
		t.Errorf("body = %s", q.Body)
	}

	// The default device name and user agent.
	if _, err := san_moviemov.Login(ctx, s.api(), "a@b.c", "x"); err != nil {
		t.Fatal(err)
	}
	if q := s.last(t); !strings.Contains(string(q.Body), `"device_name":"san_moviemov"`) || q.UserAgent != "san_moviemov" {
		t.Errorf("defaults = %+v %s", q, q.Body)
	}

	// No token: not the API.
	s.reply(200, `{}`)
	if _, err := san_moviemov.Login(ctx, s.api(), "a@b.c", "x"); !errors.Is(err, san_moviemov.ErrNoToken) {
		t.Errorf("no token: %v", err)
	}
	s.last(t)

	// Wrong credentials: a 422 on email; the password stays out of it.
	s.reply(422, `{"message":"Invalid credentials.","errors":{"email":["Invalid credentials."]}}`)
	_, err = san_moviemov.Login(ctx, s.api(), "a@b.c", "rahasia")
	if !san_moviemov.IsStatus(err, 422) || err.Error() != "MovieMov: email: Invalid credentials. (422)" {
		t.Errorf("422: %v", err)
	}
	s.last(t)
}

// Each method is one call: its method, path, query and body, the token as
// a bearer, and the answer's data.
func TestCalls(t *testing.T) {
	s := newSite(t)
	c := san_moviemov.New(s.api(), "1|abc", san_moviemov.WithHTTPClient(s.Client()))
	if c.Base() != s.api() {
		t.Errorf("Base = %q", c.Base())
	}
	item := `{"data":{"slug":"x"}}`
	items := `{"data":[{"slug":"x"},{"slug":"y"}],"meta":{"current_page":2,"last_page":3,"per_page":10,"total":25}}`
	fields := map[string]any{"name": "Sci-Fi", "description": nil}
	for _, tc := range []struct {
		name, answer        string
		call                func() (any, error)
		method, path, query string
		body                string
		want                string
	}{
		{"Logout", `{"message":"Logged out."}`, func() (any, error) { return nil, c.Logout(ctx) }, "POST", "/api/logout", "", "", "<nil>"},
		{"Me", `{"id":1,"name":"Admin","email":"a@b.c"}`, func() (any, error) { return c.Me(ctx) }, "GET", "/api/me", "", "", `{"id":1,"name":"Admin","email":"a@b.c"}`},
		{"Movies", items, func() (any, error) {
			p, err := c.Movies(ctx, url.Values{"status": {"draft"}, "page": {"2"}})
			return []any{len(p.Data), p.Meta.CurrentPage, p.Meta.LastPage, p.Meta.PerPage, p.Meta.Total}, err
		}, "GET", "/api/movies", "page=2&status=draft", "", "[2,2,3,10,25]"},
		{"Movie", item, func() (any, error) { return c.Movie(ctx, "kereta malam") }, "GET", "/api/movies/kereta%20malam", "", "", `{"slug":"x"}`},
		{"CreateMovie", item, func() (any, error) {
			return c.CreateMovie(ctx, san_moviemov.Movie{Fields: map[string]any{"title": "T", "categories": []string{"Drama, Noir"}}})
		}, "POST", "/api/movies", "", `{"categories":["Drama, Noir"],"title":"T"}`, `{"slug":"x"}`},
		{"UpdateMovie", item, func() (any, error) {
			return c.UpdateMovie(ctx, "x", san_moviemov.Movie{Fields: map[string]any{"thumbnail_url": nil}})
		}, "PATCH", "/api/movies/x", "", `{"thumbnail_url":null}`, `{"slug":"x"}`},
		{"DeleteMovie", "", func() (any, error) { return nil, c.DeleteMovie(ctx, "x") }, "DELETE", "/api/movies/x", "", "", "<nil>"},
		{"Categories", items, func() (any, error) { return c.Categories(ctx) }, "GET", "/api/categories", "", "", `[{"slug":"x"},{"slug":"y"}]`},
		{"Category", item, func() (any, error) { return c.Category(ctx, "sci-fi") }, "GET", "/api/categories/sci-fi", "", "", `{"slug":"x"}`},
		{"CreateCategory", item, func() (any, error) { return c.CreateCategory(ctx, fields) }, "POST", "/api/categories", "", `{"description":null,"name":"Sci-Fi"}`, `{"slug":"x"}`},
		{"UpdateCategory", item, func() (any, error) { return c.UpdateCategory(ctx, "sci-fi", fields) }, "PATCH", "/api/categories/sci-fi", "", `{"description":null,"name":"Sci-Fi"}`, `{"slug":"x"}`},
		{"DeleteCategory", "", func() (any, error) { return nil, c.DeleteCategory(ctx, "sci-fi") }, "DELETE", "/api/categories/sci-fi", "", "", "<nil>"},
		{"Tags", items, func() (any, error) { return c.Tags(ctx, url.Values{"all": {"1"}}) }, "GET", "/api/tags", "all=1", "", `[{"slug":"x"},{"slug":"y"}]`},
		{"Tag", item, func() (any, error) { return c.Tag(ctx, "korea") }, "GET", "/api/tags/korea", "", "", `{"slug":"x"}`},
		{"CreateTag", item, func() (any, error) { return c.CreateTag(ctx, map[string]any{"name": "Korea"}) }, "POST", "/api/tags", "", `{"name":"Korea"}`, `{"slug":"x"}`},
		{"UpdateTag", item, func() (any, error) { return c.UpdateTag(ctx, "korea", map[string]any{"slug": "kr"}) }, "PATCH", "/api/tags/korea", "", `{"slug":"kr"}`, `{"slug":"x"}`},
		{"DeleteTag", "", func() (any, error) { return nil, c.DeleteTag(ctx, "korea") }, "DELETE", "/api/tags/korea", "", "", "<nil>"},
		{"Users", items, func() (any, error) {
			p, err := c.Users(ctx, url.Values{"q": {"budi"}})
			return []any{len(p.Data), p.Meta.Total}, err
		}, "GET", "/api/users", "q=budi", "", "[2,25]"},
		{"Stats", `{"totals":{"users":3},"daily":[],"monthly":[]}`, func() (any, error) { return c.Stats(ctx) }, "GET", "/api/stats", "", "", `{"totals":{"users":3},"daily":[],"monthly":[]}`},
		{"Reports", items, func() (any, error) { return c.Reports(ctx) }, "GET", "/api/reports", "", "", `[{"slug":"x"},{"slug":"y"}]`},
		{"ResolveReport", `{"resolved":3}`, func() (any, error) { return c.ResolveReport(ctx, "x") }, "POST", "/api/reports/x/resolve", "", "", "3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status := 200
			if tc.answer == "" {
				status = 204
			}
			s.reply(status, tc.answer)
			got, err := tc.call()
			if err != nil {
				t.Fatal(err)
			}
			if b, _ := json.Marshal(got); string(b) != tc.want && !(got == nil && tc.want == "<nil>") {
				t.Errorf("result = %s, want %s", b, tc.want)
			}
			q := s.last(t)
			if q.Method != tc.method || q.Path != tc.path || q.Query != tc.query || q.Auth != "Bearer 1|abc" {
				t.Errorf("request = %s %s?%s auth %q", q.Method, q.Path, q.Query, q.Auth)
			}
			if string(q.Body) != tc.body {
				t.Errorf("body = %s, want %s", q.Body, tc.body)
			}
			if tc.body != "" && q.ContentType != "application/json" {
				t.Errorf("content type = %q", q.ContentType)
			}
		})
	}
}
