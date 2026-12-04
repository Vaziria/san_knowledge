// Package server runs San Remote Apps' two servers inside another program,
// as the tower does: the bridge's hub the extension attaches to (what
// `san_remote_apps serve` runs) and the site services (what
// `san_remote_apps api` runs). The extension, the CLI, the MCP server and
// the tower's San Remote connection reach them as they reach those, at the
// same addresses. The hub is the bridge's server package, here again so
// one import is enough.
package server

import (
	"log/slog"
	"net/http"

	"github.com/wargasipil/san_remote/hub"
	"github.com/wargasipil/san_remote/page"
	bridge "github.com/wargasipil/san_remote/server"

	"github.com/wargasipil/san_remote_apps/api"
	"github.com/wargasipil/san_remote_apps/sites/chatgpt"
	"github.com/wargasipil/san_remote_apps/sites/claude"
	"github.com/wargasipil/san_remote_apps/sites/facebook"
	"github.com/wargasipil/san_remote_apps/sites/gemini"
	"github.com/wargasipil/san_remote_apps/sites/gmaps"
	"github.com/wargasipil/san_remote_apps/sites/grok"
	"github.com/wargasipil/san_remote_apps/sites/instagram"
	"github.com/wargasipil/san_remote_apps/sites/linkedin"
	"github.com/wargasipil/san_remote_apps/sites/medium"
	"github.com/wargasipil/san_remote_apps/sites/shopee"
	"github.com/wargasipil/san_remote_apps/sites/telegram"
	"github.com/wargasipil/san_remote_apps/sites/threads"
	"github.com/wargasipil/san_remote_apps/sites/tiktok"
	"github.com/wargasipil/san_remote_apps/sites/trends"
	"github.com/wargasipil/san_remote_apps/sites/vidara"
	"github.com/wargasipil/san_remote_apps/sites/x"
	"github.com/wargasipil/san_remote_apps/sites/youtube"
)

const (
	// HubAddr is where `serve` listens, and where the extension, the CLI
	// and the MCP server look for it (the bridge's server.HubAddr).
	HubAddr = bridge.HubAddr
	// APIAddr is where `san_remote_apps api` listens, and where a San
	// Remote connection looks for it.
	APIAddr = api.DefaultAddr
)

// Hub is the bridge's hub (server.Hub of github.com/wargasipil/san_remote).
type Hub = bridge.Hub

// NewHub is the bridge's server.NewHub.
func NewHub(log *slog.Logger) *Hub { return bridge.NewHub(log) }

// API serves the site services (Threads, X, Facebook, Vidara, Medium,
// LinkedIn, TikTok, YouTube, Instagram, Telegram, Shopee, Google Maps,
// Google Trends, ChatGPT, Gemini, Grok, Claude),
// reaching the browser through the hub at hubURL, as `san_remote_apps api
// --server hubURL` does. The sites' steps go to log as debug lines.
func API(hubURL string, log *slog.Logger) http.Handler { return newAPI(hubURL, log).Handler() }

// LANAPI serves the site services as API does, but takes calls from the
// local network too, as the hub's LANHandler does: anyone on that network
// can then post as the user.
func LANAPI(hubURL string, log *slog.Logger) http.Handler {
	a := newAPI(hubURL, log)
	a.LAN = true
	return a.Handler()
}

func newAPI(hubURL string, log *slog.Logger) *api.API {
	c := hub.NewClient(hubURL)
	b := page.Remote{C: c}
	progress := func(site string) func(string) {
		return func(step string) { log.Debug(site, "step", step) }
	}
	a := &api.API{
		Client:     c,
		Server:     hubURL,
		Threads:    &threads.Service{B: b, Progress: progress("threads")},
		X:          &x.Service{B: b, Progress: progress("x")},
		Facebook:   &facebook.Service{B: b, Progress: progress("facebook")},
		Vidara:     &vidara.Service{B: b, Progress: progress("vidara")},
		Medium:     &medium.Service{B: b, Progress: progress("medium")},
		LinkedIn:   &linkedin.Service{B: b, Progress: progress("linkedin")},
		TikTok:     &tiktok.Service{B: b, Progress: progress("tiktok")},
		YouTube:    &youtube.Service{B: b, Progress: progress("youtube")},
		Telegram:   &telegram.Service{B: b, Progress: progress("telegram")},
		Instagram:  &instagram.Service{B: b, Progress: progress("instagram")},
		Shopee:     &shopee.Service{B: b, Progress: progress("shopee")},
		GoogleMaps: &gmaps.Service{B: b, Progress: progress("gmaps")},
		Trends:     &trends.Service{B: b, Progress: progress("trends")},
		ChatGPT:    &chatgpt.Service{B: b, Progress: progress("chatgpt")},
		Gemini:     &gemini.Service{B: b, Progress: progress("gemini")},
		Grok:       &grok.Service{B: b, Progress: progress("grok")},
		Claude:     &claude.Service{B: b, Progress: progress("claude")},
	}
	return a
}
