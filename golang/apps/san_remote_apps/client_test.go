package san_remote_apps

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	remotev1 "github.com/wargasipil/san_remote/gen/san/remote/v1"
	"github.com/wargasipil/san_remote/gen/san/remote/v1/remotev1connect"
	mediumv1 "github.com/wargasipil/san_remote_apps/gen/san/remote/medium/v1"
	"github.com/wargasipil/san_remote_apps/gen/san/remote/medium/v1/mediumv1connect"
	shopeev1 "github.com/wargasipil/san_remote_apps/gen/san/remote/shopee/v1"
	"github.com/wargasipil/san_remote_apps/gen/san/remote/shopee/v1/shopeev1connect"
	threadsv1 "github.com/wargasipil/san_remote_apps/gen/san/remote/threads/v1"
	"github.com/wargasipil/san_remote_apps/gen/san/remote/threads/v1/threadsv1connect"
	"github.com/wargasipil/san_remote_apps/sites/shopee"
	"github.com/wargasipil/san_remote_apps/sites/threads"
)

// fakeAPI is a san_remote_apps api with a few fake services: it records the
// browser of each request and answers with the error a test sets.
type fakeAPI struct {
	mu       sync.Mutex
	browsers []string
	err      error
	wait     time.Duration
}

func (f *fakeAPI) saw(browser string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.browsers = append(f.browsers, browser)
	return f.err
}

type (
	fakeThreads struct {
		threadsv1connect.UnimplementedThreadsServiceHandler
		*fakeAPI
	}
	fakeMedium struct {
		mediumv1connect.UnimplementedMediumServiceHandler
		*fakeAPI
	}
	fakeShopee struct {
		shopeev1connect.UnimplementedShopeeServiceHandler
		*fakeAPI
	}
	fakeRemote struct {
		remotev1connect.UnimplementedRemoteServiceHandler
		*fakeAPI
	}
)

func (f fakeThreads) SchedulePost(ctx context.Context, req *connect.Request[threadsv1.SchedulePostRequest]) (*connect.Response[threadsv1.SchedulePostResponse], error) {
	if f.wait > 0 {
		select {
		case <-time.After(f.wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if err := f.saw(req.Msg.GetBrowser()); err != nil {
		return nil, err
	}
	return connect.NewResponse(&threadsv1.SchedulePostResponse{}), nil
}

func (f fakeMedium) ListScheduled(ctx context.Context, req *connect.Request[mediumv1.ListScheduledRequest]) (*connect.Response[mediumv1.ListScheduledResponse], error) {
	if err := f.saw(req.Msg.GetBrowser()); err != nil {
		return nil, err
	}
	return connect.NewResponse(&mediumv1.ListScheduledResponse{}), nil
}

func (f fakeShopee) BoostProduct(ctx context.Context, req *connect.Request[shopeev1.BoostProductRequest]) (*connect.Response[shopeev1.BoostProductResponse], error) {
	if err := f.saw(req.Msg.GetBrowser()); err != nil {
		return nil, err
	}
	return connect.NewResponse(&shopeev1.BoostProductResponse{}), nil
}

func (f fakeRemote) ListBrowsers(ctx context.Context, req *connect.Request[remotev1.ListBrowsersRequest]) (*connect.Response[remotev1.ListBrowsersResponse], error) {
	return connect.NewResponse(&remotev1.ListBrowsersResponse{Browsers: []*remotev1.Browser{{Id: "b1", Name: "Chrome"}}}), nil
}

// serve starts f on loopback only (httptest listens on 127.0.0.1), so no
// Windows Firewall prompt.
func serve(t *testing.T, f *fakeAPI) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle(threadsv1connect.NewThreadsServiceHandler(fakeThreads{fakeAPI: f}))
	mux.Handle(mediumv1connect.NewMediumServiceHandler(fakeMedium{fakeAPI: f}))
	mux.Handle(shopeev1connect.NewShopeeServiceHandler(fakeShopee{fakeAPI: f}))
	mux.Handle(remotev1connect.NewRemoteServiceHandler(fakeRemote{fakeAPI: f}))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	if !strings.HasPrefix(srv.URL, "http://127.0.0.1:") {
		t.Fatalf("test server on %s, want loopback", srv.URL)
	}
	return srv.URL
}

func TestBrowserFilled(t *testing.T) {
	f := &fakeAPI{}
	sr := NewClient(serve(t, f), WithBrowser("Chrome"))
	ctx := context.Background()
	if _, err := sr.Threads().SchedulePost(ctx, &threadsv1.SchedulePostRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := sr.Medium().ListScheduled(ctx, nil); err != nil { // nil: an empty request
		t.Fatal(err)
	}
	// A request that names its own browser keeps it.
	if _, err := sr.Threads().SchedulePost(ctx, &threadsv1.SchedulePostRequest{Browser: "Edge"}); err != nil {
		t.Fatal(err)
	}
	// The raw client has the interceptor too.
	if _, err := sr.Medium().Raw().ListScheduled(ctx, connect.NewRequest(&mediumv1.ListScheduledRequest{})); err != nil {
		t.Fatal(err)
	}
	res, err := sr.Remote().ListBrowsers(ctx, &remotev1.ListBrowsersRequest{})
	if err != nil || len(res.GetBrowsers()) != 1 || res.GetBrowsers()[0].GetName() != "Chrome" {
		t.Fatalf("ListBrowsers = %v, %v", res, err)
	}
	if got, want := strings.Join(f.browsers, ","), "Chrome,Chrome,Edge,Chrome"; got != want {
		t.Errorf("browsers sent = %s, want %s", got, want)
	}

	// Without WithBrowser nothing is added: san_remote takes the only one.
	f.browsers = nil
	if _, err := NewClient(sr.URL()).Threads().SchedulePost(ctx, &threadsv1.SchedulePostRequest{}); err != nil {
		t.Fatal(err)
	}
	if len(f.browsers) != 1 || f.browsers[0] != "" {
		t.Errorf("browsers sent without WithBrowser = %q", f.browsers)
	}
}

func TestErrors(t *testing.T) {
	f := &fakeAPI{}
	sr := NewClient(serve(t, f))
	ctx := context.Background()
	for name, tc := range map[string]struct {
		err    error
		is     []error
		not    []error
		code   connect.Code
		reason string
	}{
		"refused": {
			err:    connect.NewError(connect.CodeFailedPrecondition, errors.New("several browsers are attached, pick one by id or name: a, b")),
			is:     []error{ErrRefused},
			not:    []error{ErrNotThere, ErrCooldown, ErrNotSignedIn},
			code:   connect.CodeFailedPrecondition,
			reason: "several browsers are attached, pick one by id or name: a, b",
		},
		"not signed in": {
			err:  connect.NewError(connect.CodeFailedPrecondition, threads.ErrNotSignedIn),
			is:   []error{ErrRefused, ErrNotSignedIn},
			code: connect.CodeFailedPrecondition,
		},
		"cooldown": {
			err:  connect.NewError(connect.CodeFailedPrecondition, errors.Join(shopee.ErrCooldown, errors.New("it can be bumped again at Mon 30 Nov 10:00"))),
			is:   []error{ErrRefused, ErrCooldown},
			not:  []error{ErrSlotsFull},
			code: connect.CodeFailedPrecondition,
		},
		"slots full": {
			err:  connect.NewError(connect.CodeFailedPrecondition, shopee.ErrSlotsFull),
			is:   []error{ErrRefused, ErrSlotsFull},
			code: connect.CodeFailedPrecondition,
		},
		"not live": {
			err:  connect.NewError(connect.CodeFailedPrecondition, shopee.ErrNotLive),
			is:   []error{ErrRefused, ErrNotLive},
			code: connect.CodeFailedPrecondition,
		},
		"not there": {
			err:  connect.NewError(connect.CodeNotFound, errors.New("x: the post is not there")),
			is:   []error{ErrNotThere},
			not:  []error{ErrRefused},
			code: connect.CodeNotFound,
		},
		"invalid":      {err: connect.NewError(connect.CodeInvalidArgument, threads.ErrInvalidPost), is: []error{ErrInvalid}, code: connect.CodeInvalidArgument},
		"rate limited": {err: connect.NewError(connect.CodeResourceExhausted, errors.New("trends: rate limited")), is: []error{ErrRateLimited}, code: connect.CodeResourceExhausted},
		"unavailable":  {err: connect.NewError(connect.CodeUnavailable, errors.New("no browser is attached")), is: []error{ErrUnavailable}, code: connect.CodeUnavailable},
		"aborted":      {err: connect.NewError(connect.CodeAborted, errors.New("TypeError: x is null")), is: []error{ErrAborted}, code: connect.CodeAborted},
		"internal":     {err: errors.New("boom"), not: []error{ErrRefused, ErrNotThere, ErrInvalid}, code: connect.CodeUnknown},
	} {
		f.err = tc.err
		_, err := sr.Shopee().BoostProduct(ctx, &shopeev1.BoostProductRequest{Id: 1})
		var e *Error
		if !errors.As(err, &e) {
			t.Errorf("%s: %T %v, want *Error", name, err, err)
			continue
		}
		for _, k := range tc.is {
			if !errors.Is(err, k) {
				t.Errorf("%s: %v is not %v", name, err, k)
			}
		}
		for _, k := range tc.not {
			if errors.Is(err, k) {
				t.Errorf("%s: %v is %v", name, err, k)
			}
		}
		if e.Code != tc.code || connect.CodeOf(err) != tc.code {
			t.Errorf("%s: code %v / CodeOf %v, want %v", name, e.Code, connect.CodeOf(err), tc.code)
		}
		if tc.reason != "" && Reason(err) != tc.reason {
			t.Errorf("%s: reason %q, want %q", name, Reason(err), tc.reason)
		}
		if tc.err != nil && !strings.Contains(e.Reason, strings.SplitN(tc.err.Error(), ": ", 2)[len(strings.SplitN(tc.err.Error(), ": ", 2))-1]) {
			t.Errorf("%s: reason %q lost the service's words %q", name, e.Reason, tc.err)
		}
	}
	// Unimplemented: a service this fake does not have.
	_, err := sr.X().GetStatus(ctx, nil)
	if !errors.Is(err, ErrUnimplemented) {
		t.Errorf("X on a fake without it = %v, want ErrUnimplemented", err)
	}
}

func TestTimeout(t *testing.T) {
	f := &fakeAPI{wait: 5 * time.Second}
	sr := NewClient(serve(t, f), WithTimeout(100*time.Millisecond))
	start := time.Now()
	_, err := sr.Threads().SchedulePost(context.Background(), &threadsv1.SchedulePostRequest{})
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("took %s, want about the 100ms timeout", d)
	}
}

// The finer kinds are found by the site packages' own words; a reworded
// sentinel must fail here, not silently stop matching.
func TestKindTexts(t *testing.T) {
	for text, sentinels := range map[string][]error{
		notSignedInText: {threads.ErrNotSignedIn, shopee.ErrNotSignedIn},
		cooldownText:    {shopee.ErrCooldown},
		slotsFullText:   {shopee.ErrSlotsFull},
		notLiveText:     {shopee.ErrNotLive},
	} {
		for _, s := range sentinels {
			if !strings.Contains(s.Error(), text) {
				t.Errorf("%q does not hold %q", s, text)
			}
		}
	}
}

// Every service the api serves has its accessor, with a raw client.
func TestEveryService(t *testing.T) {
	sr := NewClient("")
	if sr.URL() != DefaultURL {
		t.Errorf("URL = %s, want %s", sr.URL(), DefaultURL)
	}
	for name, pair := range map[string][2]any{
		"chatgpt": {sr.ChatGPT(), sr.ChatGPT().Raw()}, "claude": {sr.Claude(), sr.Claude().Raw()}, "facebook": {sr.Facebook(), sr.Facebook().Raw()},
		"gemini": {sr.Gemini(), sr.Gemini().Raw()}, "gmaps": {sr.GoogleMaps(), sr.GoogleMaps().Raw()}, "grok": {sr.Grok(), sr.Grok().Raw()},
		"instagram": {sr.Instagram(), sr.Instagram().Raw()}, "linkedin": {sr.LinkedIn(), sr.LinkedIn().Raw()}, "medium": {sr.Medium(), sr.Medium().Raw()},
		"shopee": {sr.Shopee(), sr.Shopee().Raw()}, "telegram": {sr.Telegram(), sr.Telegram().Raw()}, "threads": {sr.Threads(), sr.Threads().Raw()},
		"tiktok": {sr.TikTok(), sr.TikTok().Raw()}, "trends": {sr.Trends(), sr.Trends().Raw()}, "vidara": {sr.Vidara(), sr.Vidara().Raw()},
		"x": {sr.X(), sr.X().Raw()}, "youtube": {sr.YouTube(), sr.YouTube().Raw()}, "remote": {sr.Remote(), sr.Remote().Raw()},
	} {
		// Every RPC is wrapped (a server stream as a *ServerStream): a new
		// RPC without `go generate` fails here.
		raw := reflect.TypeOf(pair[1])
		w := reflect.TypeOf(pair[0])
		for i := range raw.NumMethod() {
			if _, ok := w.MethodByName(raw.Method(i).Name); !ok {
				t.Errorf("%s: %s is not wrapped: run go generate", name, raw.Method(i).Name)
			}
		}
	}
	for name, raw := range map[string]any{
		"chatgpt": sr.ChatGPT().Raw(), "claude": sr.Claude().Raw(), "facebook": sr.Facebook().Raw(),
		"gemini": sr.Gemini().Raw(), "gmaps": sr.GoogleMaps().Raw(), "grok": sr.Grok().Raw(),
		"instagram": sr.Instagram().Raw(), "linkedin": sr.LinkedIn().Raw(), "medium": sr.Medium().Raw(),
		"shopee": sr.Shopee().Raw(), "telegram": sr.Telegram().Raw(), "threads": sr.Threads().Raw(),
		"tiktok": sr.TikTok().Raw(), "trends": sr.Trends().Raw(), "vidara": sr.Vidara().Raw(),
		"x": sr.X().Raw(), "youtube": sr.YouTube().Raw(), "remote": sr.Remote().Raw(),
	} {
		if raw == nil {
			t.Errorf("%s: no raw client", name)
		}
	}
}
