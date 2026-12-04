package san_avtub

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/wargasipil/san_ascii"
	"github.com/wargasipil/san_btree"
	"github.com/wargasipil/san_remote_apps"
	xv1 "github.com/wargasipil/san_remote_apps/gen/san/remote/x/v1"
	"github.com/wargasipil/san_remote_apps/gen/san/remote/x/v1/xv1connect"
	"github.com/wargasipil/san_remote_apps/sites/x"
)

func seeded(n uint64) *rand.Rand { return rand.New(rand.NewPCG(n, n+1)) }

func TestClipWindow(t *testing.T) {
	rnd := seeded(1)
	starts := map[float64]bool{}
	for range 2000 {
		start, length := ClipWindow(100, 20, rnd)
		if length != 20 || start < 0 || start+length > 100 {
			t.Fatalf("window %v+%v out of a 100 s video", start, length)
		}
		starts[start] = true
	}
	if len(starts) < 1000 {
		t.Fatalf("only %d different starts in 2000 picks: not random", len(starts))
	}

	// Uniform over [0, 80]: about a quarter in each quarter.
	var q [4]int
	rnd = seeded(2)
	for range 4000 {
		start, _ := ClipWindow(100, 20, rnd)
		q[min(int(start/20), 3)]++
	}
	for i, n := range q {
		if n < 800 || n > 1200 {
			t.Fatalf("quarter %d got %d of 4000: %v", i, n, q)
		}
	}

	for _, c := range []struct{ dur, sec, start, length float64 }{
		{12.5, 20, 0, 12.5}, // shorter: the whole video
		{20, 20, 0, 20},     // as long: the whole video
		{0, 20, 0, 20},      // unknown
	} {
		start, length := ClipWindow(c.dur, c.sec, rnd)
		if start != c.start || length != c.length {
			t.Errorf("ClipWindow(%v, %v) = %v, %v; want %v, %v", c.dur, c.sec, start, length, c.start, c.length)
		}
	}
}

func TestPickStyle(t *testing.T) {
	styles := []san_ascii.Style{{Name: "a"}, {Name: "b"}, {Name: "c"}}
	count := map[string]int{}
	rnd := seeded(3)
	for range 3000 {
		count[PickStyle(styles, rnd).Name]++
	}
	for _, s := range styles {
		if count[s.Name] < 800 {
			t.Fatalf("style %s picked %d of 3000: %v", s.Name, count[s.Name], count)
		}
	}

	// Seeded: the same picks again.
	a, b := seeded(9), seeded(9)
	for range 50 {
		if PickStyle(styles, a) != PickStyle(styles, b) {
			t.Fatal("the same seed picked differently")
		}
	}
}

func TestXCaption(t *testing.T) {
	res := &Resource{
		Title:              "  Big Movie Night ",
		Tags:               []string{"Action", "sci-fi", "action", " ", "new release!"},
		VidaraUploadedLink: "https://vidara.to/v/abc123",
	}

	got, err := XCaption("{title} ({style})\n{vidara}\n{tags}", res, "mono-dots")
	if err != nil {
		t.Fatal(err)
	}
	want := "Big Movie Night (mono-dots)\nhttps://vidara.to/v/abc123\n#Action #sci_fi #new_release"
	if got != want {
		t.Fatalf("caption\n%q\nwant\n%q", got, want)
	}

	// Too long: the last tags go first, then the title is shortened.
	long := &Resource{Title: strings.Repeat("word ", 70), VidaraUploadedLink: res.VidaraUploadedLink}
	for i := range 60 {
		long.Tags = append(long.Tags, fmt.Sprintf("tag%d", i))
	}
	got, err = XCaption("{title} {vidara} {tags}", long, "")
	if err != nil {
		t.Fatal(err)
	}
	if w := x.Weight(got); w > x.MaxText {
		t.Fatalf("caption counts %d: %q", w, got)
	}
	if !strings.Contains(got, "https://vidara.to/v/abc123") {
		t.Fatalf("the link must stay: %q", got)
	}
	if strings.Contains(got, "#") || !strings.Contains(got, "...") {
		t.Fatalf("tags must go, then the title shortened: %q", got)
	}

	// A template too long by itself.
	if _, err := XCaption(strings.Repeat("a", 300), res, ""); err == nil {
		t.Fatal("no error for a 300-character template")
	}
}

func TestScheduleAt(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 30, 0, time.Local)
	at := ScheduleAt(now, 11*time.Minute)
	if want := time.Date(2026, 12, 3, 10, 12, 0, 0, time.Local); !at.Equal(want) {
		t.Fatalf("at %v, want %v", at, want)
	}
	// Never under X's minimum, and on a whole minute.
	at = ScheduleAt(now, time.Minute)
	if at.Sub(now) < x.MinLead || at.Second() != 0 {
		t.Fatalf("at %v from %v", at, now)
	}
}

// fakeConverter writes a small file instead of running ffmpeg, and keeps the jobs.
type fakeConverter struct {
	probe san_ascii.Probe
	err   error
	jobs  []san_ascii.Job
}

func (f *fakeConverter) Probe(ctx context.Context, path string) (san_ascii.Probe, error) {
	if _, err := os.Stat(path); err != nil {
		return san_ascii.Probe{}, err
	}
	return f.probe, nil
}

func (f *fakeConverter) Convert(ctx context.Context, job san_ascii.Job) error {
	f.jobs = append(f.jobs, job)
	if f.err != nil {
		os.WriteFile(job.Output, []byte("half"), 0o644)
		return f.err
	}
	return os.WriteFile(job.Output, []byte("clip"), 0o644)
}

func TestXClipHandler(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.mp4")
	os.WriteFile(src, []byte("video"), 0o644)

	styles := []san_ascii.Style{
		{Name: "mono-dots", Color: "mono", Charset: "dots", Cols: 200},
		{Name: "amber-blocks", Color: "amber", Charset: "blocks", Cols: 120},
	}
	conv := &fakeConverter{probe: san_ascii.Probe{Width: 1920, Height: 1080, Duration: 95}}
	clip := NewXClipHandler(XClipOptions{
		Dir: filepath.Join(dir, "x"), Seconds: 20, Styles: styles, MaxSide: 1280, CRF: 23, Preset: "fast", FPS: 30,
	}, conv, seeded(5))

	res := &Resource{ID: "00000000000000aa", LocalPath: src}
	var st XPost
	if err := clip(context.Background(), res, &st); err != nil {
		t.Fatal(err)
	}

	job := conv.jobs[0]
	if job.Input != src || job.Output != st.ClipPath || filepath.Base(st.ClipPath) != res.ID+".mp4" {
		t.Fatalf("job %+v, state %+v", job, st)
	}
	if st.ClipStart < 0 || st.ClipStart > 75 || st.ClipSeconds != 20 || job.Duration != "20.000" {
		t.Fatalf("window %v+%v (job %s+%s)", st.ClipStart, st.ClipSeconds, job.Start, job.Duration)
	}
	if job.Options.Width != 1280 || job.Options.Height != 720 || job.CRF != 23 || job.Preset != "fast" || job.FPS != 30 {
		t.Fatalf("encoding %+v", job)
	}
	var style san_ascii.Style
	for _, s := range styles {
		if s.Name == st.Style {
			style = s
		}
	}
	if style.Name == "" || job.Options.Cols != style.Cols || job.Options.Color != style.Color {
		t.Fatalf("style %q, options %+v", st.Style, job.Options)
	}
	if _, err := os.Stat(st.ClipPath); err != nil {
		t.Fatal(err)
	}

	// A failed conversion leaves no file.
	conv.err = errors.New("ffmpeg broke")
	var st2 XPost
	err := clip(context.Background(), &Resource{ID: "00000000000000bb", LocalPath: src}, &st2)
	if err == nil || !strings.Contains(err.Error(), "ffmpeg broke") || st2.ClipPath != "" {
		t.Fatalf("err %v, state %+v", err, st2)
	}
	if _, err := os.Stat(filepath.Join(dir, "x", "00000000000000bb.mp4")); !os.IsNotExist(err) {
		t.Fatalf("half clip left: %v", err)
	}
}

// fakeX is San Remote's X service on 127.0.0.1: it keeps the requests and fails the first
// fail of them.
type fakeX struct {
	xv1connect.UnimplementedXServiceHandler
	mu   sync.Mutex
	reqs []*xv1.SchedulePostRequest
	fail int
}

func (f *fakeX) SchedulePost(_ context.Context, req *connect.Request[xv1.SchedulePostRequest]) (*connect.Response[xv1.SchedulePostResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, req.Msg)
	if f.fail > 0 {
		f.fail--
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("x: X refused the post"))
	}
	return connect.NewResponse(&xv1.SchedulePostResponse{Shown: "Will send on Thu, Dec 3, 2026 at 10:12 AM", At: req.Msg.At}), nil
}

func newFakeX(t *testing.T) (*fakeX, *san_remote_apps.Client) {
	f := &fakeX{}
	mux := http.NewServeMux()
	mux.Handle(xv1connect.NewXServiceHandler(f))
	srv := httptest.NewServer(mux) // 127.0.0.1
	t.Cleanup(srv.Close)
	return f, san_remote_apps.NewClient(srv.URL, san_remote_apps.WithBrowser("Chrome"))
}

func TestXPostHandler(t *testing.T) {
	fx, remote := newFakeX(t)
	clip := filepath.Join(t.TempDir(), "c.mp4")
	os.WriteFile(clip, []byte("clip"), 0o644)

	now := time.Date(2026, 12, 3, 10, 0, 30, 0, time.Local)
	post := NewXPostHandler(remote, "{title} {vidara}", 11*time.Minute, func() time.Time { return now })

	res := &Resource{ID: "1", Title: "Hello", VidaraUploadedLink: "https://vidara.to/v/x1"}
	st := &XPost{ClipPath: clip, Style: "green"}
	if err := post(context.Background(), res, st); err != nil {
		t.Fatal(err)
	}

	req := fx.reqs[0]
	if req.Browser != "Chrome" || len(req.Posts) != 1 || req.Posts[0].Text != "Hello https://vidara.to/v/x1" ||
		len(req.Posts[0].Media) != 1 || req.Posts[0].Media[0] != clip {
		t.Fatalf("request %v", req)
	}
	if at := req.At.AsTime(); !at.Equal(now.Add(11*time.Minute + 30*time.Second)) {
		t.Fatalf("at %v", at.Local())
	}
	if st.PostedAt != now.Unix() || st.ScheduledAt != req.At.AsTime().Unix() || !strings.HasPrefix(st.Shown, "Will send") || st.Caption == "" {
		t.Fatalf("state %+v", st)
	}

	fx.fail = 1
	st = &XPost{ClipPath: clip}
	err := post(context.Background(), res, st)
	if err == nil || !strings.Contains(err.Error(), "refused") || st.Posted() {
		t.Fatalf("err %v, state %+v", err, st)
	}
}

// oldResource is Resource as San's existing index was made with (HEAD): Resource must stay so.
type oldResource struct {
	ID                      string
	Link                    string
	EmbedLink               *url.URL
	Tags                    []string
	Title                   string
	LocalPath               string
	VidaraUploadedLink      string
	VidaraUploadedThumbnail string
	MovieMovLink            string
}

func TestXIndexNextToTheMainIndex(t *testing.T) {
	base := filepath.Join(t.TempDir(), "data")

	// The main index, as it is today.
	db, err := san_btree.NewIndex[string, *Resource](base)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Put("aa", &Resource{ID: "aa", Title: "one", VidaraUploadedLink: "https://vidara.to/v/1"}); err != nil {
		t.Fatal(err)
	}
	db.Close()

	// The X index next to it.
	xdb, err := san_btree.NewIndex[string, *XPost](base + "-x")
	if err != nil {
		t.Fatal(err)
	}
	want := XPost{ID: "aa", ClipPath: "C:/clips/aa.mp4", ClipStart: 12.345, ClipSeconds: 20, Style: "mono-dots",
		ClipAt: 1, PostedAt: 2, ScheduledAt: 3, Shown: "Will send", Caption: "c", Attempts: 2, LastTryAt: 4, LastError: "e"}
	if err := xdb.Put("aa", &want); err != nil {
		t.Fatal(err)
	}
	xdb.Close()

	// The type description is what san_btree checks: a type with other fields is refused, so
	// a field added to Resource would lock San's index. This pins that the X state does not
	// share the main index's type.
	if _, err := san_btree.NewIndex[string, *XPost](base); !errors.Is(err, san_btree.ErrTypeMismatch) {
		t.Fatalf("XPost on the main index: %v, want ErrTypeMismatch", err)
	}

	// Both reopen, each with its own type, and keep their values.
	db, err = san_btree.NewIndex[string, *Resource](base)
	if err != nil {
		t.Fatalf("main index no longer opens: %v", err)
	}
	defer db.Close()
	res, found, err := db.Get("aa")
	if err != nil || !found || res.Title != "one" {
		t.Fatalf("main index: %+v %v %v", res, found, err)
	}

	xdb, err = san_btree.NewIndex[string, *XPost](base + "-x")
	if err != nil {
		t.Fatal(err)
	}
	defer xdb.Close()
	got, found, err := xdb.Get("aa")
	if err != nil || !found || *got != want {
		t.Fatalf("x index: %+v %v %v", got, found, err)
	}
}

// TestResourceTypeUnchanged pins Resource's fields: San's index at D:/tmp/avtub/data was
// made with them, and san_btree refuses to open it with another field list.
func TestResourceTypeUnchanged(t *testing.T) {
	base := filepath.Join(t.TempDir(), "data")
	old, err := san_btree.NewIndex[string, *oldResource](base)
	if err != nil {
		t.Fatal(err)
	}
	old.Put("k", &oldResource{ID: "k", Title: "t"})
	old.Close()

	db, err := san_btree.NewIndex[string, *Resource](base)
	if err != nil {
		t.Fatalf("an index made with Resource's fields as at HEAD no longer opens: %v", err)
	}
	defer db.Close()
	res, found, err := db.Get("k")
	if err != nil || !found || res.Title != "t" {
		t.Fatalf("%+v %v %v", res, found, err)
	}
}
