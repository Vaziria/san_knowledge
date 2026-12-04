package san_remote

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
	workertestv1 "github.com/wargasipil/san_remote/gen/san/remote/workertest/v1"
	"github.com/wargasipil/san_remote/gen/san/remote/workertest/v1/workertestv1connect"
)

// fakeRemote is a RemoteService that records the browser of each request
// and answers with the error a test sets. FocusTab is not implemented.
type fakeRemote struct {
	remotev1connect.UnimplementedRemoteServiceHandler
	mu       sync.Mutex
	browsers []string
	err      error
	wait     time.Duration
}

func (f *fakeRemote) saw(browser string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.browsers = append(f.browsers, browser)
	return f.err
}

func (f *fakeRemote) ListTabs(ctx context.Context, req *connect.Request[remotev1.ListTabsRequest]) (*connect.Response[remotev1.ListTabsResponse], error) {
	if err := f.saw(req.Msg.GetBrowser()); err != nil {
		return nil, err
	}
	return connect.NewResponse(&remotev1.ListTabsResponse{Tabs: []*remotev1.Tab{{Id: 3, Title: "Example"}}}), nil
}

func (f *fakeRemote) Exec(ctx context.Context, req *connect.Request[remotev1.ExecRequest]) (*connect.Response[remotev1.ExecResponse], error) {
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
	return connect.NewResponse(&remotev1.ExecResponse{ResultJson: `"` + req.Msg.GetCode() + `"`}), nil
}

// fakeWorker is a WorkerTestService whose Count sends 1..To, or fails after
// the first number.
type fakeWorker struct {
	workertestv1connect.UnimplementedWorkerTestServiceHandler
	fail error
}

func (f fakeWorker) Count(ctx context.Context, req *connect.Request[workertestv1.CountRequest], st *connect.ServerStream[workertestv1.CountResponse]) error {
	for i := int32(1); i <= req.Msg.GetTo(); i++ {
		if i == 2 && f.fail != nil {
			return f.fail
		}
		if err := st.Send(&workertestv1.CountResponse{Number: i}); err != nil {
			return err
		}
	}
	return nil
}

// serve starts f (and a fake worker service) on loopback only (httptest
// listens on 127.0.0.1), so no Windows Firewall prompt.
func serve(t *testing.T, f *fakeRemote, w fakeWorker) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle(remotev1connect.NewRemoteServiceHandler(f))
	mux.Handle(workertestv1connect.NewWorkerTestServiceHandler(w))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	if !strings.HasPrefix(srv.URL, "http://127.0.0.1:") {
		t.Fatalf("test server on %s, want loopback", srv.URL)
	}
	return srv.URL
}

func TestBrowserFilled(t *testing.T) {
	f := &fakeRemote{}
	sr := NewClient(serve(t, f, fakeWorker{}), WithBrowser("Chrome"))
	ctx := context.Background()
	if _, err := sr.Remote().ListTabs(ctx, &remotev1.ListTabsRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := sr.Remote().Exec(ctx, nil); err != nil { // nil: an empty request
		t.Fatal(err)
	}
	// A request that names its own browser keeps it.
	if _, err := sr.Remote().ListTabs(ctx, &remotev1.ListTabsRequest{Browser: "Edge"}); err != nil {
		t.Fatal(err)
	}
	// The raw client has the interceptor too.
	if _, err := sr.Remote().Raw().ListTabs(ctx, connect.NewRequest(&remotev1.ListTabsRequest{})); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(f.browsers, ","), "Chrome,Chrome,Edge,Chrome"; got != want {
		t.Errorf("browsers sent = %s, want %s", got, want)
	}

	// Without WithBrowser nothing is added: the hub takes the only one.
	f.browsers = nil
	if _, err := NewClient(sr.URL()).Remote().ListTabs(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if len(f.browsers) != 1 || f.browsers[0] != "" {
		t.Errorf("browsers sent without WithBrowser = %q", f.browsers)
	}
}

// Another program's generated client, built on HTTP and ConnectOptions and
// called through Call, gets the browser and the error mapping too: what San
// Remote Apps' site client does.
func TestCallOnOwnClient(t *testing.T) {
	f := &fakeRemote{}
	sr := NewClient(serve(t, f, fakeWorker{}), WithBrowser("Chrome"))
	own := remotev1connect.NewRemoteServiceClient(sr.HTTP(), sr.URL(), sr.ConnectOptions()...)
	res, err := Call(context.Background(), sr, own.Exec, &remotev1.ExecRequest{Code: "x"})
	if err != nil || res.GetResultJson() != `"x"` {
		t.Fatalf("Call = %v, %v", res, err)
	}
	if len(f.browsers) != 1 || f.browsers[0] != "Chrome" {
		t.Errorf("browsers sent = %q, want Chrome", f.browsers)
	}
	f.err = connect.NewError(connect.CodeAborted, errors.New("TypeError: x is null"))
	if _, err := Call(context.Background(), sr, own.Exec, nil); !errors.Is(err, ErrAborted) {
		t.Errorf("Call's error = %v, want ErrAborted", err)
	}
	// ConnectOptions is a copy: changing it changes nothing in the client.
	opts := sr.ConnectOptions()
	if len(opts) == 0 {
		t.Fatal("no ConnectOptions: the browser interceptor is missing")
	}
	opts[0] = nil
	if sr.ConnectOptions()[0] == nil {
		t.Error("ConnectOptions gave the client's own slice")
	}
}

func TestErrors(t *testing.T) {
	f := &fakeRemote{}
	sr := NewClient(serve(t, f, fakeWorker{}))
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
			not:    []error{ErrNotThere},
			code:   connect.CodeFailedPrecondition,
			reason: "several browsers are attached, pick one by id or name: a, b",
		},
		"not there": {
			err:  connect.NewError(connect.CodeNotFound, errors.New("no browser named Opera")),
			is:   []error{ErrNotThere},
			not:  []error{ErrRefused},
			code: connect.CodeNotFound,
		},
		"invalid":      {err: connect.NewError(connect.CodeInvalidArgument, errors.New("no code")), is: []error{ErrInvalid}, code: connect.CodeInvalidArgument},
		"rate limited": {err: connect.NewError(connect.CodeResourceExhausted, errors.New("slow down")), is: []error{ErrRateLimited}, code: connect.CodeResourceExhausted},
		"unavailable":  {err: connect.NewError(connect.CodeUnavailable, errors.New("no browser is attached")), is: []error{ErrUnavailable}, code: connect.CodeUnavailable},
		"aborted":      {err: connect.NewError(connect.CodeAborted, errors.New("TypeError: x is null")), is: []error{ErrAborted}, code: connect.CodeAborted},
		"internal":     {err: errors.New("boom"), not: []error{ErrRefused, ErrNotThere, ErrInvalid}, code: connect.CodeUnknown},
	} {
		f.err = tc.err
		_, err := sr.Remote().ListTabs(ctx, nil)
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
		if e.Detail != nil {
			t.Errorf("%s: detail %v without WithErrorDetail", name, e.Detail)
		}
	}
	// Unimplemented: a method this fake does not have.
	_, err := sr.Remote().FocusTab(ctx, nil)
	if !errors.Is(err, ErrUnimplemented) {
		t.Errorf("FocusTab on a fake without it = %v, want ErrUnimplemented", err)
	}
}

// WithErrorDetail functions see every error, in order, and the Detail one
// sets matches with errors.Is, on calls and streams alike.
func TestErrorDetail(t *testing.T) {
	errSignedOut := errors.New("test: signed out")
	var order []string
	detail := func(e *Error) {
		order = append(order, "first")
		if e.Code == connect.CodeFailedPrecondition && strings.Contains(e.Reason, "not signed in") {
			e.Detail = errSignedOut
		}
	}
	second := func(*Error) { order = append(order, "second") }
	f := &fakeRemote{err: connect.NewError(connect.CodeFailedPrecondition, errors.New("the browser is not signed in to Example"))}
	w := fakeWorker{fail: connect.NewError(connect.CodeFailedPrecondition, errors.New("the browser is not signed in to Example"))}
	sr := NewClient(serve(t, f, w), WithErrorDetail(detail), WithErrorDetail(second))

	_, err := sr.Remote().ListTabs(context.Background(), nil)
	if !errors.Is(err, ErrRefused) || !errors.Is(err, errSignedOut) {
		t.Errorf("call: %v, want ErrRefused and the detail", err)
	}
	if strings.Join(order, ",") != "first,second" {
		t.Errorf("detail functions ran %v, want first,second", order)
	}

	workers := workertestv1connect.NewWorkerTestServiceClient(sr.HTTP(), sr.URL(), sr.ConnectOptions()...)
	st, err := Stream(context.Background(), sr, workers.Count, &workertestv1.CountRequest{To: 3})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for st.Receive() {
	}
	if err := st.Err(); !errors.Is(err, ErrRefused) || !errors.Is(err, errSignedOut) {
		t.Errorf("stream: %v, want ErrRefused and the detail", err)
	}

	// A different refusal gets no detail.
	f.err = connect.NewError(connect.CodeFailedPrecondition, errors.New("several browsers are attached"))
	if _, err := sr.Remote().ListTabs(context.Background(), nil); errors.Is(err, errSignedOut) {
		t.Errorf("%v has the signed-out detail", err)
	}
}

// Stream gives each message of a server stream, then a nil Err; its error
// is mapped as a call's.
func TestStream(t *testing.T) {
	sr := NewClient(serve(t, &fakeRemote{}, fakeWorker{}))
	workers := workertestv1connect.NewWorkerTestServiceClient(sr.HTTP(), sr.URL(), sr.ConnectOptions()...)
	st, err := Stream(context.Background(), sr, workers.Count, &workertestv1.CountRequest{To: 3})
	if err != nil {
		t.Fatal(err)
	}
	var got []int32
	for st.Receive() {
		got = append(got, st.Msg().GetNumber())
	}
	if err := st.Err(); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []int32{1, 2, 3}) {
		t.Errorf("numbers = %v, want 1 2 3", got)
	}

	sr = NewClient(serve(t, &fakeRemote{}, fakeWorker{fail: connect.NewError(connect.CodeUnavailable, errors.New("the browser went away"))}))
	workers = workertestv1connect.NewWorkerTestServiceClient(sr.HTTP(), sr.URL(), sr.ConnectOptions()...)
	st, err = Stream(context.Background(), sr, workers.Count, &workertestv1.CountRequest{To: 3})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	n := 0
	for st.Receive() {
		n++
	}
	var e *Error
	if err := st.Err(); n != 1 || !errors.Is(err, ErrUnavailable) || !errors.As(err, &e) || e.Code != connect.CodeUnavailable {
		t.Errorf("%d messages, err = %v", n, err)
	}
}

func TestTimeout(t *testing.T) {
	f := &fakeRemote{wait: 5 * time.Second}
	sr := NewClient(serve(t, f, fakeWorker{}), WithTimeout(100*time.Millisecond))
	start := time.Now()
	_, err := sr.Remote().Exec(context.Background(), &remotev1.ExecRequest{Code: "1"})
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("took %s, want about the 100ms timeout", d)
	}
}

// The client defaults to the hub, and every RemoteService RPC is wrapped: a
// new RPC without `go generate` fails here.
func TestEveryRPCWrapped(t *testing.T) {
	sr := NewClient("")
	if sr.URL() != DefaultHubURL {
		t.Errorf("URL = %s, want %s", sr.URL(), DefaultHubURL)
	}
	if sr.HTTP() != http.DefaultClient {
		t.Errorf("HTTP = %v, want http.DefaultClient", sr.HTTP())
	}
	raw := reflect.TypeOf(sr.Remote().Raw())
	w := reflect.TypeOf(sr.Remote())
	for i := range raw.NumMethod() {
		if _, ok := w.MethodByName(raw.Method(i).Name); !ok {
			t.Errorf("%s is not wrapped: run go generate", raw.Method(i).Name)
		}
	}
}
