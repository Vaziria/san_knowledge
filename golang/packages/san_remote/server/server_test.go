package server

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"

	v1 "github.com/wargasipil/san_remote/gen/san/remote/v1"
	"github.com/wargasipil/san_remote/gen/san/remote/v1/remotev1connect"
)

// The hub answers RemoteService itself: with no browser attached it lists
// none, through Handler and LANHandler alike.
func TestHub(t *testing.T) {
	h := NewHub(slog.New(slog.DiscardHandler))
	t.Cleanup(h.Close)
	for name, handler := range map[string]http.Handler{"Handler": h.Handler(), "LANHandler": h.LANHandler()} {
		srv := httptest.NewServer(handler)
		t.Cleanup(srv.Close)
		c := remotev1connect.NewRemoteServiceClient(srv.Client(), srv.URL)
		r, err := c.ListBrowsers(t.Context(), connect.NewRequest(&v1.ListBrowsersRequest{}))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(r.Msg.GetBrowsers()) != 0 || len(h.Browsers()) != 0 {
			t.Errorf("%s: browsers = %v, %v; want none", name, r.Msg.GetBrowsers(), h.Browsers())
		}
	}
}
