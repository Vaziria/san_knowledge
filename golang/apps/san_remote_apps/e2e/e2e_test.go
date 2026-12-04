// Package e2e drives the user's real browser through a running
// `san_remote serve`, with the sites' services in this process. The tests
// are skipped unless SAN_REMOTE_E2E=1, and each site's also needs its own
// variable, since it touches that account:
//
//	$env:SAN_REMOTE_E2E=1; $env:SAN_REMOTE_E2E_THREADS=1; go test ./e2e -run Threads -v
//
// The bridge's own end-to-end tests (a Google search, worker services) are
// in golang/packages/san_remote/e2e.
package e2e

import (
	"os"
	"testing"

	"github.com/wargasipil/san_remote/gen/san/remote/v1/remotev1connect"
	"github.com/wargasipil/san_remote/hub"
)

func client(t *testing.T) (remotev1connect.RemoteServiceClient, string) {
	if os.Getenv("SAN_REMOTE_E2E") != "1" {
		t.Skip("drives the real browser: set SAN_REMOTE_E2E=1 to run it")
	}
	server := os.Getenv("SAN_REMOTE_SERVER")
	if server == "" {
		server = hub.DefaultServer
	}
	return hub.NewClient(server), os.Getenv("SAN_REMOTE_BROWSER")
}
