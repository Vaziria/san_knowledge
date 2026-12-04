package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"time"

	remotev1 "github.com/wargasipil/san_remote/gen/san/remote/v1"
	"github.com/wargasipil/san_remote_apps"
	"github.com/wargasipil/san_remote_apps/server"
)

// ServiceHandler starts what the crawl needs besides itself, and returns once it is ready.
// What it started stops when ctx ends.
type ServiceHandler func(ctx context.Context) error

// browserWait is how long to wait for the San Remote extension to attach: it retries the hub
// with a backoff of up to 30s.
const browserWait = 60 * time.Second

// NewServiceHandler runs San Remote inside the crawler: the hub the extension attaches to
// (server.HubAddr, what `san_remote serve` runs) and the site services the downloads call
// (server.APIAddr, what `san_remote_apps api` runs). When both already answer (san_remote, or the
// tower's Browser Remote Server), those are used instead. Either way it then waits until a
// browser is attached (cfg.RemoteBrowser, or any when that is "").
func NewServiceHandler(
	cfg *CrawlerConfig,
	remote *san_remote_apps.Client,
) ServiceHandler {
	return func(ctx context.Context) error {
		hubUp, apiUp := inUse(server.HubAddr), inUse(server.APIAddr)

		switch {
		case hubUp && apiUp:
			slog.Info("san remote already running", "hub", server.HubAddr, "api", server.APIAddr)
		case hubUp || apiUp:
			return fmt.Errorf("san remote: only one of the hub (%s, up %t) and the api (%s, up %t) runs: stop it, or start the other",
				server.HubAddr, hubUp, server.APIAddr, apiUp)
		default:
			err := startRemote(ctx)
			if err != nil {
				return err
			}
		}

		return waitBrowser(ctx, remote, cfg.RemoteBrowser)
	}
}

// startRemote listens on both addresses before serving, so a port taken in between is an
// error rather than a server half up. Both servers stop when ctx ends.
func startRemote(ctx context.Context) error {
	hubLn, err := net.Listen("tcp", server.HubAddr)
	if err != nil {
		return fmt.Errorf("san remote hub on %s: %w", server.HubAddr, err)
	}

	apiLn, err := net.Listen("tcp", server.APIAddr)
	if err != nil {
		hubLn.Close()
		return fmt.Errorf("san remote api on %s: %w", server.APIAddr, err)
	}

	log := slog.Default()
	hub := server.NewHub(log)

	// No WriteTimeout: the extension's Attach stream stays open, and a download takes minutes.
	hubSrv := &http.Server{Handler: hub.Handler(), ReadHeaderTimeout: 10 * time.Second}
	apiSrv := &http.Server{Handler: server.API("http://"+server.HubAddr, log), ReadHeaderTimeout: 10 * time.Second}

	go serve(hubSrv, hubLn)
	go serve(apiSrv, apiLn)

	go func() {
		<-ctx.Done()

		hub.Close() // ends the Attach streams, which Shutdown would otherwise wait on

		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		for _, srv := range []*http.Server{hubSrv, apiSrv} {
			if srv.Shutdown(shutdownCtx) != nil {
				srv.Close()
			}
		}
	}()

	slog.Info("san remote started", "hub", server.HubAddr, "api", server.APIAddr)

	return nil
}

func serve(srv *http.Server, ln net.Listener) {
	err := srv.Serve(ln)
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("san remote", "addr", ln.Addr().String(), "err", err)
	}
}

// waitBrowser waits until browser (its id or name, "" for any) is attached.
func waitBrowser(ctx context.Context, remote *san_remote_apps.Client, browser string) error {
	ctx, cancel := context.WithTimeout(ctx, browserWait)
	defer cancel()

	slog.Info("waiting for a browser with the San Remote extension", "browser", browser)

	for {
		res, err := remote.Remote().ListBrowsers(ctx, &remotev1.ListBrowsersRequest{})
		if err == nil {
			attached := slices.ContainsFunc(res.GetBrowsers(), func(b *remotev1.Browser) bool {
				return browser == "" || b.GetId() == browser || b.GetName() == browser
			})
			if attached {
				slog.Info("browser attached", "browser", browser)
				return nil
			}
		}

		select {
		case <-ctx.Done():
			if err == nil {
				err = ctx.Err()
			}
			return fmt.Errorf("no browser attached to san remote within %s (is Chrome open with the San Remote extension?): %w", browserWait, err)
		case <-time.After(time.Second):
		}
	}
}

// inUse says whether something answers at addr.
func inUse(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, 300*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()

	return true
}
