package san_remote_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"

	"github.com/wargasipil/san_remote"
	workertestv1 "github.com/wargasipil/san_remote/gen/san/remote/workertest/v1"
	"github.com/wargasipil/san_remote/gen/san/remote/workertest/v1/workertestv1connect"
	"github.com/wargasipil/san_remote/hub"
	"github.com/wargasipil/san_remote/hubtest"
)

func TestTargetInContext(t *testing.T) {
	ctx := context.Background()
	if got := san_remote.TargetFrom(ctx); got != (san_remote.Target{}) {
		t.Errorf("no target: %+v", got)
	}
	want := san_remote.Target{Browser: "Chrome", Tab: 123}
	if got := san_remote.TargetFrom(san_remote.WithTarget(ctx, want)); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// The SDK's header names and hub URL are the hub's.
func TestTargetConstants(t *testing.T) {
	if san_remote.BrowserHeader != hub.BrowserHeader || san_remote.TabHeader != hub.TabHeader || san_remote.DefaultHubURL != hub.DefaultServer {
		t.Errorf("SDK %s %s %s, hub %s %s %s", san_remote.BrowserHeader, san_remote.TabHeader, san_remote.DefaultHubURL,
			hub.BrowserHeader, hub.TabHeader, hub.DefaultServer)
	}
}

// HTTPClient puts the context's target in the headers, keeps headers the
// caller set, and sends no tab for Tab 0.
func TestHTTPClient(t *testing.T) {
	got := make(chan http.Header, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got <- r.Header.Clone() }))
	defer srv.Close()
	hc := san_remote.HTTPClient(nil)
	do := func(ctx context.Context, set map[string]string) http.Header {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL, nil)
		for k, v := range set {
			req.Header.Set(k, v)
		}
		res, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if req.Header.Get(san_remote.BrowserHeader) != set[san_remote.BrowserHeader] {
			t.Error("the caller's request was changed")
		}
		return <-got
	}
	ctx := context.Background()
	for _, c := range []struct {
		name         string
		target       *san_remote.Target
		set          map[string]string
		browser, tab string
	}{
		{"no target", nil, nil, "", ""},
		{"browser and tab", &san_remote.Target{Browser: "Chrome", Tab: 123}, nil, "Chrome", "123"},
		{"tab 0 is none", &san_remote.Target{Browser: "b1"}, nil, "b1", ""},
		{"set by the caller", &san_remote.Target{Browser: "Chrome", Tab: 5}, map[string]string{san_remote.BrowserHeader: "Edge", san_remote.TabHeader: "9"}, "Edge", "9"},
	} {
		cctx := ctx
		if c.target != nil {
			cctx = san_remote.WithTarget(ctx, *c.target)
		}
		h := do(cctx, c.set)
		if h.Get(san_remote.BrowserHeader) != c.browser || h.Get(san_remote.TabHeader) != c.tab {
			t.Errorf("%s: browser %q tab %q, want %q %q", c.name, h.Get(san_remote.BrowserHeader), h.Get(san_remote.TabHeader), c.browser, c.tab)
		}
	}
}

// Worker and the plain constructor shape reach a worker service through a
// hub, with the target from the context.
func TestWorkerClient(t *testing.T) {
	_, url := hubtest.Start(t)
	hubtest.AttachWorker(t, url, "b1", "Chrome", hubtest.WorkerTestServices, hubtest.NewWorkerTest().Handler())
	ctx := san_remote.WithTarget(context.Background(), san_remote.Target{Browser: "chrome", Tab: 12})

	for name, c := range map[string]workertestv1connect.WorkerTestServiceClient{
		"Worker": san_remote.Worker(url, workertestv1connect.NewWorkerTestServiceClient),
		"plain":  workertestv1connect.NewWorkerTestServiceClient(san_remote.HTTPClient(http.DefaultClient), url),
		"json":   san_remote.Worker(url, workertestv1connect.NewWorkerTestServiceClient, connect.WithProtoJSON()),
	} {
		res, err := c.Echo(ctx, connect.NewRequest(&workertestv1.EchoRequest{Text: name}))
		if err != nil || res.Msg.Text != name || res.Msg.Browser != "chrome" || res.Msg.Tab != 12 {
			t.Errorf("%s: %v %v", name, res, err)
		}
	}
	// Without a target: one browser is enough, and NeedTab says what is missing.
	_, err := san_remote.Worker(url, workertestv1connect.NewWorkerTestServiceClient).NeedTab(context.Background(), connect.NewRequest(&workertestv1.NeedTabRequest{}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("no tab: %v", err)
	}
}
