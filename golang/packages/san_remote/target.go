package san_remote

import (
	"context"
	"net/http"
	"strconv"

	"connectrpc.com/connect"
)

// Worker services are Connect services that the San Remote extension's
// service worker serves; Go code calls them at the hub, which carries each
// call to a browser (docs/worker-services.md). The browser and tab a call is
// for travel as Connect request headers, filled from the context (the user,
// 2026-12-03: "and what browser and tab we remote identity is passed in
// connect rpc context"):
//
//	client := testv1connect.NewThingServiceClient(san_remote.HTTPClient(http.DefaultClient), san_remote.DefaultHubURL)
//	ctx = san_remote.WithTarget(ctx, san_remote.Target{Browser: "Chrome", Tab: 123})
//	res, err := client.Exec(ctx, connect.NewRequest(&testv1.ExecRequest{...}))

const (
	// DefaultHubURL is where `san_remote serve` (and the tower's Browser
	// Remote Server) serve the hub the extension attaches to. Worker
	// services are called there, not at the site services' DefaultURL
	// (7478): the hub holds the browsers' Attach streams that carry them.
	DefaultHubURL = "http://127.0.0.1:7476"
	// BrowserHeader names the browser a worker-service call goes to: its id
	// or name, as `san_remote browsers` lists it. Optional when one browser
	// is attached; with several attached and none named, the call fails
	// failed_precondition naming them.
	BrowserHeader = "San-Remote-Browser"
	// TabHeader is the tab a worker-service call is about: a positive tab
	// id. The worker reads it as targetKey's tab; a method that needs one
	// fails invalid_argument without it.
	TabHeader = "San-Remote-Tab"
)

// Target is the browser and tab a worker-service call is for.
type Target struct {
	// Browser is the attached browser's id or name. Empty: the only browser
	// attached.
	Browser string
	// Tab is the tab id the call is about. 0: none.
	Tab int
}

type targetKey struct{}

// WithTarget returns ctx carrying t, for the calls made with it through a
// client built on HTTPClient (or Worker).
func WithTarget(ctx context.Context, t Target) context.Context {
	return context.WithValue(ctx, targetKey{}, t)
}

// TargetFrom is the Target WithTarget put in ctx; the zero Target (any
// browser, no tab) when there is none.
func TargetFrom(ctx context.Context) Target {
	t, _ := ctx.Value(targetKey{}).(Target)
	return t
}

// HTTPClient wraps hc (http.DefaultClient when nil) so each request carries
// the Target of its context as the San-Remote-Browser and San-Remote-Tab
// headers. A header the caller set itself (connect.Request.Header) is kept.
// Pass it to any generated Connect constructor:
//
//	client := thingv1connect.NewThingServiceClient(san_remote.HTTPClient(http.DefaultClient), "http://127.0.0.1:7476")
func HTTPClient(hc connect.HTTPClient) connect.HTTPClient {
	if hc == nil {
		hc = http.DefaultClient
	}
	return targetClient{hc}
}

type targetClient struct{ next connect.HTTPClient }

func (c targetClient) Do(req *http.Request) (*http.Response, error) {
	t := TargetFrom(req.Context())
	setBrowser := t.Browser != "" && req.Header.Get(BrowserHeader) == ""
	setTab := t.Tab > 0 && req.Header.Get(TabHeader) == ""
	if setBrowser || setTab {
		req = req.Clone(req.Context())
		if setBrowser {
			req.Header.Set(BrowserHeader, t.Browser)
		}
		if setTab {
			req.Header.Set(TabHeader, strconv.Itoa(t.Tab))
		}
	}
	return c.next.Do(req)
}

// Worker makes a client of a worker service from its generated constructor,
// sending each call's Target (WithTarget) to the hub at hubURL
// (DefaultHubURL when empty; add the prefix when the hub is mounted under
// one, such as http://127.0.0.1:8080/san_remote):
//
//	things := san_remote.Worker("", thingv1connect.NewThingServiceClient)
//	res, err := things.Exec(san_remote.WithTarget(ctx, san_remote.Target{Tab: 123}), connect.NewRequest(req))
//
// It is newClient(HTTPClient(http.DefaultClient), hubURL, opts...). Errors
// are the generated client's *connect.Error; see docs/worker-services.md
// for what each code means here.
func Worker[T any](hubURL string, newClient func(connect.HTTPClient, string, ...connect.ClientOption) T, opts ...connect.ClientOption) T {
	if hubURL == "" {
		hubURL = DefaultHubURL
	}
	return newClient(HTTPClient(http.DefaultClient), hubURL, opts...)
}
