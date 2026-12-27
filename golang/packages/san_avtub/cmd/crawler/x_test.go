package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/wargasipil/san_ascii"
	"github.com/wargasipil/san_avtub"
	"github.com/wargasipil/san_btree"
	"github.com/wargasipil/san_config"
	"github.com/wargasipil/san_remote_apps"
	xv1 "github.com/wargasipil/san_remote_apps/gen/san/remote/x/v1"
	"github.com/wargasipil/san_remote_apps/gen/san/remote/x/v1/xv1connect"
)

// events is the order things happened in, across the fakes: "<step> <title>".
type events struct {
	mu  sync.Mutex
	got []string
}

func (e *events) add(step string, res *san_avtub.Resource) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.got = append(e.got, step+" "+res.Title)
}

func (e *events) take() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	got := e.got
	e.got = nil
	return got
}

// fakeSite is the old site over TLS on 127.0.0.1: a sitemap and one page per title.
func fakeSite(t *testing.T, titles ...string) SiteEnpoint {
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/sitemap.xml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><urlset>`)
		for i := range titles {
			fmt.Fprintf(w, `<url><loc>%s/%d/post-%d</loc></url>`, srv.URL, i+1, i+1)
		}
		fmt.Fprint(w, `</urlset>`)
	})
	mux.HandleFunc("/{id}/{perma}", func(w http.ResponseWriter, r *http.Request) {
		var i int
		fmt.Sscan(r.PathValue("id"), &i)
		if i < 1 || i > len(titles) {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `<html><body><h1>%s</h1><div class="tags-list"><a>Drama</a><a>New Film</a></div>
			<iframe src="https://vidara.to/e/v%d"></iframe></body></html>`, titles[i-1], i)
	})
	srv = httptest.NewTLSServer(mux) // 127.0.0.1
	t.Cleanup(srv.Close)

	// The crawler GETs with http.DefaultClient: trust the test certificate (San Remote's
	// client, plain http, goes through the same transport).
	old := http.DefaultClient.Transport
	http.DefaultClient.Transport = srv.Client().Transport
	t.Cleanup(func() { http.DefaultClient.Transport = old })

	u, _ := url.Parse(srv.URL)
	return SiteEnpoint(base64.StdEncoding.EncodeToString([]byte(u.Host)))
}

// fakeXService is San Remote's X service: it records each post (checking its clip is
// there) and fails the first fail of them.
type fakeXService struct {
	xv1connect.UnimplementedXServiceHandler
	ev    *events
	mu    sync.Mutex
	reqs  []*xv1.SchedulePostRequest
	fail  int
	media []bool // whether each post's clip existed when it was posted
}

func (f *fakeXService) SchedulePost(_ context.Context, req *connect.Request[xv1.SchedulePostRequest]) (*connect.Response[xv1.SchedulePostResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, req.Msg)
	_, err := os.Stat(req.Msg.Posts[0].Media[0])
	f.media = append(f.media, err == nil)

	title, _, _ := strings.Cut(req.Msg.Posts[0].Text, " | ")
	f.ev.add("x", &san_avtub.Resource{Title: title})

	if f.fail > 0 {
		f.fail--
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("x: X refused the post"))
	}
	return connect.NewResponse(&xv1.SchedulePostResponse{Shown: "Will send soon", At: req.Msg.At}), nil
}

func (f *fakeXService) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.reqs)
}

// fakeClipper stands in for ffprobe + ffmpeg: it checks the download is there and writes a
// small file.
type fakeClipper struct {
	ev   *events
	jobs []san_ascii.Job
}

func (f *fakeClipper) Probe(_ context.Context, path string) (san_ascii.Probe, error) {
	if _, err := os.Stat(path); err != nil {
		return san_ascii.Probe{}, fmt.Errorf("the download is gone before the clip: %w", err)
	}
	return san_ascii.Probe{Width: 1280, Height: 720, FPS: 25, Duration: 300}, nil
}

func (f *fakeClipper) Convert(_ context.Context, job san_ascii.Job) error {
	f.jobs = append(f.jobs, job)
	return os.WriteFile(job.Output, []byte("ascii clip"), 0o644)
}

// harness is one crawler with every outside party faked.
type harness struct {
	cfg     *CrawlerConfig
	db      *san_btree.Index[string, *san_avtub.Resource]
	xdb     *san_btree.Index[string, *san_avtub.XPost]
	xs      *XStep
	c       *crawler
	ev      *events
	x       *fakeXService
	clipper *fakeClipper

	uploadErr error // returned by the uploader once

	// mu guards what follows: the pending check runs in its own goroutine.
	mu          sync.Mutex
	movieErr    error // returned by the MovieMov poster once
	movieCalls  int
	movies      map[string]int // MovieMov posts per title
	thumbWait   int            // checks a video's thumbnail is not ready for
	thumbChecks map[string]int
	movieDelay  time.Duration // how long a MovieMov post takes
	busy        int           // thumbnail checks and MovieMov posts running now
	maxBusy     int           // the most seen at once
}

// enter and leave count a thumbnail check or MovieMov post running.
func (h *harness) enter() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.busy++
	h.maxBusy = max(h.maxBusy, h.busy)
}

func (h *harness) leave() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.busy--
}

// movieCount is how many times title was posted on MovieMov.
func (h *harness) movieCount(title string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.movies[title]
}

// run is one pass, then one pending check unless the pass failed: what the crawler does
// between two passes.
func (h *harness) run() error {
	ctx := context.Background()
	if err := h.c.pass(ctx); err != nil {
		return err
	}
	return h.c.checkPending(ctx)
}

func newHarness(t *testing.T, mod func(c *XConfig), titles ...string) *harness {
	dir := t.TempDir()
	h := &harness{ev: &events{}}

	cfg := &CrawlerConfig{
		SiteEnpoint: fakeSite(t, titles...),
		IndexDir:    filepath.Join(dir, "data"),
		BaseVideos:  filepath.Join(dir, "video"),
		X:           DefaultXConfig(),
	}
	cfg.X.Enabled = true
	cfg.X.Caption = "{title} | {style} {vidara} {tags}"
	if mod != nil {
		mod(&cfg.X)
	}
	if err := cfg.X.finish(cfg.IndexDir, cfg.BaseVideos); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(cfg.BaseVideos, 0o755)
	h.cfg = cfg

	db, err := san_btree.NewIndex[string, *san_avtub.Resource](cfg.IndexDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	h.db = db

	xdb, cleanup, err := NewXIndex(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	h.xdb = xdb

	h.x = &fakeXService{ev: h.ev}
	mux := http.NewServeMux()
	mux.Handle(xv1connect.NewXServiceHandler(h.x))
	remoteSrv := httptest.NewServer(mux) // 127.0.0.1
	t.Cleanup(remoteSrv.Close)
	remote := san_remote_apps.NewClient(remoteSrv.URL)

	h.clipper = &fakeClipper{ev: h.ev}
	h.xs = newXStep(cfg, xdb, remote, h.clipper, rand.New(rand.NewPCG(7, 8)), time.Now)

	download := func(ctx context.Context, res *san_avtub.Resource, savePath string) error {
		h.ev.add("download", res)
		res.LocalPath = savePath
		return os.WriteFile(savePath, []byte("video"), 0o644)
	}
	upload := func(ctx context.Context, res *san_avtub.Resource) error {
		h.ev.add("upload", res)
		if err := h.uploadErr; err != nil {
			h.uploadErr = nil
			return err
		}
		res.VidaraUploadedLink = "https://vidara.to/v/" + res.ID
		os.Remove(res.LocalPath) // as the real uploader does
		res.LocalPath = ""
		return nil
	}
	h.movies, h.thumbChecks = map[string]int{}, map[string]int{}
	thumbnail := func(ctx context.Context, res *san_avtub.Resource) (bool, error) {
		h.enter()
		defer h.leave()

		h.mu.Lock()
		n := h.thumbChecks[res.ID]
		h.thumbChecks[res.ID]++
		wait := h.thumbWait
		h.mu.Unlock()

		if n < wait {
			return false, nil
		}
		res.VidaraUploadedThumbnail = "https://img/" + res.ID
		return true, nil
	}
	poster := func(ctx context.Context, res *san_avtub.Resource) error {
		h.enter()
		defer h.leave()

		h.ev.add("moviemov", res)

		h.mu.Lock()
		h.movieCalls++
		err, delay := h.movieErr, h.movieDelay
		h.movieErr = nil
		if err == nil {
			h.movies[res.Title]++
		}
		h.mu.Unlock()

		time.Sleep(delay)
		if err != nil {
			return err
		}
		res.MovieMovLink = "https://moviemov.id/m/" + res.ID
		return nil
	}
	service := func(ctx context.Context) error { return nil }

	// No pending check of its own (every 0): the tests run it.
	h.c = newCrawler(cfg, db, download, service, upload, thumbnail, poster, h.xs, 0)

	return h
}

func (h *harness) state(t *testing.T, title string) *san_avtub.XPost {
	t.Helper()
	for _, st := range h.xdb.All() {
		res, found, _ := h.db.Get(st.ID)
		if found && res.Title == title {
			return st
		}
	}
	return nil
}

func TestRunPostsXBeforeMovieMov(t *testing.T) {
	h := newHarness(t, nil, "First", "Second")

	if err := h.run(); err != nil {
		t.Fatal(err)
	}

	want := []string{
		"download First", "upload First", "x First", "moviemov First",
		"download Second", "upload Second", "x Second", "moviemov Second",
	}
	if got := h.ev.take(); !slices.Equal(got, want) {
		t.Fatalf("order\n%q\nwant\n%q", got, want)
	}

	// The clip was made from the download (fakeClipper.Probe checks it), before the upload
	// deleted it, and it was there when posted.
	if len(h.clipper.jobs) != 2 || !slices.Equal(h.x.media, []bool{true, true}) {
		t.Fatalf("jobs %d, media there %v", len(h.clipper.jobs), h.x.media)
	}

	styles := map[string]bool{}
	for _, s := range DefaultXStyles() {
		styles[s.Name] = true
	}

	for _, title := range []string{"First", "Second"} {
		st := h.state(t, title)
		if st == nil || !st.Posted() || st.ScheduledAt == 0 || st.Shown == "" || st.Attempts != 1 || st.LastError != "" {
			t.Fatalf("%s: state %+v", title, st)
		}
		if !styles[st.Style] || st.ClipSeconds != 20 || st.ClipStart < 0 || st.ClipStart > 280 {
			t.Fatalf("%s: clip %+v", title, st)
		}
		if st.ClipPath != "" || !strings.Contains(st.Caption, title+" | "+st.Style+" https://vidara.to/v/") ||
			!strings.Contains(st.Caption, "#Drama #New_Film") {
			t.Fatalf("%s: state %+v", title, st)
		}
	}

	// Posted clips are deleted.
	left, _ := filepath.Glob(filepath.Join(h.cfg.X.ClipDir, "*.mp4"))
	if len(left) != 0 {
		t.Fatalf("clips left: %v", left)
	}

	// The next run has nothing to do.
	if err := h.run(); err != nil {
		t.Fatal(err)
	}
	if got := h.ev.take(); len(got) != 0 {
		t.Fatalf("second run did %q", got)
	}
}

func TestRunXFailureDoesNotBlockMovieMov(t *testing.T) {
	h := newHarness(t, nil, "Only")
	h.x.fail = 1

	if err := h.run(); err != nil {
		t.Fatal(err)
	}
	if got, want := h.ev.take(), []string{"download Only", "upload Only", "x Only", "moviemov Only"}; !slices.Equal(got, want) {
		t.Fatalf("order %q, want %q", got, want)
	}

	st := h.state(t, "Only")
	if st == nil || st.Posted() || st.Attempts != 1 || !strings.Contains(st.LastError, "refused") || st.ClipPath == "" {
		t.Fatalf("state after the failed post %+v", st)
	}
	if _, err := os.Stat(st.ClipPath); err != nil {
		t.Fatalf("the clip must be kept for the retry: %v", err)
	}
	res, _, _ := h.db.Get(st.ID)
	if res.MovieMovLink == "" {
		t.Fatal("not posted on MovieMov")
	}

	// The next run retries X only.
	if err := h.run(); err != nil {
		t.Fatal(err)
	}
	if got := h.ev.take(); !slices.Equal(got, []string{"x Only"}) {
		t.Fatalf("retry run did %q", got)
	}
	st = h.state(t, "Only")
	if !st.Posted() || st.Attempts != 2 || st.LastError != "" || st.ClipPath != "" {
		t.Fatalf("state after the retry %+v", st)
	}
	if h.movieCalls != 1 {
		t.Fatalf("MovieMov posted %d times", h.movieCalls)
	}
}

func TestRunXRetriedBeforeMovieMovRetry(t *testing.T) {
	h := newHarness(t, nil, "Both")
	h.x.fail = 1
	h.movieErr = errors.New("moviemov down")

	// A new video's MovieMov failure ends the run (as before the X step).
	if err := h.run(); err == nil || err.Error() != "moviemov down" {
		t.Fatalf("first run: %v", err)
	}
	if got, want := h.ev.take(), []string{"download Both", "upload Both", "x Both", "moviemov Both"}; !slices.Equal(got, want) {
		t.Fatalf("order %q, want %q", got, want)
	}

	// Both left: X is retried first, once, then MovieMov.
	if err := h.run(); err != nil {
		t.Fatal(err)
	}
	if got, want := h.ev.take(), []string{"x Both", "moviemov Both"}; !slices.Equal(got, want) {
		t.Fatalf("retry order %q, want %q", got, want)
	}
}

func TestRunXGivesUpAfterMaxAttempts(t *testing.T) {
	h := newHarness(t, func(c *XConfig) { c.MaxAttempts = 2 }, "Stuck")
	h.x.fail = 100

	for range 4 {
		if err := h.run(); err != nil {
			t.Fatal(err)
		}
	}
	if n := h.x.count(); n != 2 {
		t.Fatalf("%d X tries, want 2", n)
	}
	st := h.state(t, "Stuck")
	if st.Attempts != 2 || st.Posted() || st.LastError == "" {
		t.Fatalf("state %+v", st)
	}
	if h.movieCalls != 1 {
		t.Fatalf("MovieMov posted %d times", h.movieCalls)
	}
}

func TestRunUploadSizeDiscardsTheClip(t *testing.T) {
	h := newHarness(t, nil, "Tiny")
	h.uploadErr = fmt.Errorf("vidara upload: %w", san_avtub.UploadSizeErr)

	if err := h.run(); err != nil {
		t.Fatal(err)
	}
	if h.xdb.Len() != 0 {
		t.Fatalf("x state kept for a skipped video: %d", h.xdb.Len())
	}
	left, _ := filepath.Glob(filepath.Join(h.cfg.X.ClipDir, "*.mp4"))
	if len(left) != 0 || h.x.count() != 0 {
		t.Fatalf("clips %v, posts %d", left, h.x.count())
	}
}

func TestRunXOff(t *testing.T) {
	for name, mod := range map[string]func(c *XConfig){
		"disabled":      func(c *XConfig) { c.Enabled = false },
		"empty caption": func(c *XConfig) { c.Caption = "  " },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, mod, "Plain")
			if h.xs.On() || h.xdb != nil {
				t.Fatal("the X step is on")
			}

			if err := h.run(); err != nil {
				t.Fatal(err)
			}
			if got, want := h.ev.take(), []string{"download Plain", "upload Plain", "moviemov Plain"}; !slices.Equal(got, want) {
				t.Fatalf("order %q, want %q", got, want)
			}
			if len(h.clipper.jobs) != 0 || h.x.count() != 0 {
				t.Fatal("a clip was made or posted")
			}
			files, _ := filepath.Glob(h.cfg.X.IndexDir + "*")
			if len(files) != 0 {
				t.Fatalf("x index created: %v", files)
			}
			if _, err := os.Stat(h.cfg.X.ClipDir); !os.IsNotExist(err) {
				t.Fatalf("clip folder created: %v", err)
			}
		})
	}
}

func TestXConfig(t *testing.T) {
	for _, k := range []string{"CRAWLER_X_ENABLED", "CRAWLER_X_CAPTION", "CRAWLER_X_STYLES", "CRAWLER_X_CLIP_SECONDS",
		"CRAWLER_X_LEAD", "CRAWLER_X_INDEX_DIR", "CRAWLER_X_CLIP_DIR", "CRAWLER_X_MAX_ATTEMPTS"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}

	load := func(t *testing.T, yaml string) (*CrawlerConfig, error) {
		path := filepath.Join(t.TempDir(), "crawler.yaml")
		os.WriteFile(path, []byte(yaml), 0o644)
		cfg := CrawlerConfig{IndexDir: "D:/idx/data", BaseVideos: "D:/vid", X: DefaultXConfig()}
		err := san_config.NewConfiguration(&cfg,
			san_config.NewOptionalYamlSecretProvider(path),
			san_config.NewEnvSecretProvider("CRAWLER_"),
		)
		if err != nil {
			return nil, err
		}
		return &cfg, cfg.X.finish(cfg.IndexDir, cfg.BaseVideos)
	}

	// Defaults: off, San's six styles, folders next to the main ones.
	cfg, err := load(t, "")
	if err != nil {
		t.Fatal(err)
	}
	x := cfg.X
	if x.On() || x.ClipSeconds != 20 || len(x.Styles) != 6 || x.MaxSide != 1280 || x.CRF != 23 || x.Lead != 11*time.Minute || x.MaxAttempts != 3 {
		t.Fatalf("defaults %+v", x)
	}
	if x.IndexDir != "D:/idx/data-x" || x.ClipDir != filepath.Join("D:/vid", "x") {
		t.Fatalf("folders %q %q", x.IndexDir, x.ClipDir)
	}
	if s := x.Styles[5]; s.Name != "color-blocks" || s.Cols != 90 || s.Background == nil || *s.Background != 0.6 {
		t.Fatalf("color-blocks %+v", s)
	}

	// crawler.yaml.example reads, leaves the step off and lists the same styles.
	example, err := os.ReadFile("../../crawler.yaml.example")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err = load(t, string(example))
	if err != nil {
		t.Fatalf("crawler.yaml.example: %v", err)
	}
	if cfg.X.On() || len(cfg.X.Styles) != 6 || cfg.X.Lead != 11*time.Minute || cfg.X.IndexDir != "D:/tmp/avtub/data-x" {
		t.Fatalf("crawler.yaml.example: %+v", cfg.X)
	}
	if cfg.PendingEvery != DefaultPendingEvery {
		t.Fatalf("crawler.yaml.example: pending_every %s, want %s", cfg.PendingEvery, DefaultPendingEvery)
	}
	for i, s := range DefaultXStyles() {
		if cfg.X.Styles[i].String() != s.String() {
			t.Fatalf("crawler.yaml.example style %d: %s, default %s", i, cfg.X.Styles[i], s)
		}
	}

	// From crawler.yaml.
	cfg, err = load(t, `x:
  enabled: true
  caption: "{title} {vidara}"
  clip_seconds: 15
  lead: 30m
  styles:
    - {name: mono-dots, color: mono, charset: dots, cols: 200}
    - name=amber color=amber charset=blocks cols=120
`)
	if err != nil {
		t.Fatal(err)
	}
	x = cfg.X
	if !x.On() || x.ClipSeconds != 15 || x.Lead != 30*time.Minute || len(x.Styles) != 2 || x.Styles[1].Name != "amber" || x.CRF != 23 {
		t.Fatalf("from yaml %+v", x)
	}

	// From the environment, over the file.
	t.Setenv("CRAWLER_X_STYLES", "name=g color=green, name=b charset=binary cols=140")
	t.Setenv("CRAWLER_X_CLIP_SECONDS", "25")
	cfg, err = load(t, "x: {enabled: true, caption: hi}")
	if err != nil {
		t.Fatal(err)
	}
	if x = cfg.X; len(x.Styles) != 2 || x.Styles[1].Cols != 140 || x.ClipSeconds != 25 {
		t.Fatalf("from env %+v", x)
	}
	os.Unsetenv("CRAWLER_X_STYLES")
	os.Unsetenv("CRAWLER_X_CLIP_SECONDS")

	// Checked only when on.
	for _, bad := range []string{
		"x: {enabled: true, caption: hi, clip_seconds: 141}",
		"x: {enabled: true, caption: hi, lead: 5m}",
		"x: {enabled: true, caption: hi, max_attempts: 0}",
		"x: {enabled: true, caption: hi, styles: []}",
		"x: {enabled: true, caption: hi, styles: [{color: pink}]}",
	} {
		if _, err := load(t, bad); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
	if _, err := load(t, "x: {enabled: false, clip_seconds: 141}"); err != nil {
		t.Errorf("off: %v", err)
	}
}
