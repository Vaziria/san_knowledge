// Package server runs San Remote's hub inside another program, as the
// tower does: the server the extension attaches to (what `san_remote
// serve` runs). The extension, the CLI, the MCP server and Go clients reach
// it as they reach serve, at the same address. San Remote Apps' server
// package adds its site services next to it.
package server

import (
	"log/slog"
	"net/http"

	v1 "github.com/wargasipil/san_remote/gen/san/remote/v1"
	"github.com/wargasipil/san_remote/hub"
)

// HubAddr is where `san_remote serve` listens, and where the extension, the
// CLI and the MCP server look for it.
const HubAddr = "127.0.0.1:7476"

// Hub is the server the San Remote extension attaches to, and the CLI, the
// MCP server and the site services send their commands to.
type Hub struct{ h *hub.Hub }

func NewHub(log *slog.Logger) *Hub { return &Hub{hub.New(log)} }

// Handler serves the hub: on a loopback address only, with only the San
// Remote extension allowed to attach.
func (h *Hub) Handler() http.Handler { return h.h.Handler() }

// LANHandler serves the hub as Handler does, but takes calls from the local
// network too: a Host that is a private network's address or this machine's
// name. Anyone on that network can then run code in the attached browsers.
func (h *Hub) LANHandler() http.Handler { return h.h.LANHandler() }

// Browsers lists the attached browsers, the longest attached first.
func (h *Hub) Browsers() []*v1.Browser { return h.h.Browsers() }

// Close ends the browsers' Attach streams, which a graceful shutdown would
// otherwise wait on until its timeout.
func (h *Hub) Close() { h.h.Close() }
