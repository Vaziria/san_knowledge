// Package hub is the san_remote server. Browsers attach to it through the San
// Remote extension; the CLI and the MCP server send it commands, which it
// passes to a browser down that browser's Attach stream and answers with the
// browser's Reply. Go code also calls the worker services the extension's
// service worker serves through it (worker.go).
package hub

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	v1 "github.com/wargasipil/san_remote/gen/san/remote/v1"
	"github.com/wargasipil/san_remote/gen/san/remote/v1/remotev1connect"
)

// ExtensionID is the San Remote extension's ID, fixed by the key in its
// manifest.json, so it is the same in every Chrome or Edge that loads it.
const ExtensionID = "kmlmiiljeiakjbilabmpdiegmoagkmkg"

const (
	pingEvery = 20 * time.Second
	// defaultWait is how long a command may take when it does not say.
	defaultWait = 30 * time.Second
	// grace is added to a command's own timeout, for the trip to the browser
	// and back, so the browser's timeout error arrives before ours.
	grace = 5 * time.Second
)

type Hub struct {
	log       *slog.Logger
	pingEvery time.Duration
	grace     time.Duration
	// AttachWait is how long a command waits for a browser when none is
	// attached (AttachWaitDefault from New).
	AttachWait time.Duration

	mu       sync.Mutex
	browsers map[string]*browser // by id
	pending  map[string]*pending // by command id
	// attached is closed when a browser attaches, for the commands waiting
	// for one; nil when none waits.
	attached chan struct{}
}

// AttachWaitDefault is how long a command waits for a browser to attach
// when none is (2026-10-28: a tower that restarted ran its queued runs at
// once, before the extension was back, and they failed). The extension
// attaches again within its backoff, at most 30 s, or its 30 s alarm.
const AttachWaitDefault = 45 * time.Second

type browser struct {
	info *v1.Browser
	send chan *v1.AttachResponse
	// ctx ends when its Attach stream ends, or when the browser attaches again.
	ctx    context.Context
	cancel context.CancelFunc
}

type pending struct {
	browser *browser
	reply   chan *v1.ReplyRequest
	// rpc is set for a worker-service call, whose replies are rpc_reply
	// pieces (worker.go).
	rpc *rpcCall
}

func New(log *slog.Logger) *Hub {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Hub{
		log:        log,
		pingEvery:  pingEvery,
		grace:      grace,
		AttachWait: AttachWaitDefault,
		browsers:   map[string]*browser{},
		pending:    map[string]*pending{},
	}
}

// Mount adds the hub's two services to mux. It does not add the worker
// services' route, which takes every other path: Handler has both.
func (h *Hub) Mount(mux *http.ServeMux) {
	mux.Handle(remotev1connect.NewBrowserServiceHandler(browserService{h}))
	mux.Handle(remotev1connect.NewRemoteServiceHandler(remoteService{h}))
}

// Handler serves the hub's services and the attached browsers' worker
// services behind Guard. To serve it next to other routes of an app, mount
// it under a prefix (the user, 2026-12-03, picked "a" for "if i have already
// mux server that contain other app how can i register it"):
//
//	appMux.Handle("/san_remote/", http.StripPrefix("/san_remote", h.Handler()))
//
// The extension's Server setting and Go clients then use
// http://host:port/san_remote. Guard covers only that subtree.
func (h *Hub) Handler(extensionIDs ...string) http.Handler {
	return Guard(h.mux(), extensionIDs...)
}

// LANHandler serves the hub's services behind GuardLAN, for a server that
// listens on the local network too.
func (h *Hub) LANHandler(extensionIDs ...string) http.Handler {
	return GuardLAN(h.mux(), extensionIDs...)
}

// mux has the hub's own services, which win, and every other path for the
// worker services (worker.go).
func (h *Hub) mux() *http.ServeMux {
	mux := http.NewServeMux()
	h.Mount(mux)
	mux.HandleFunc("/", h.serveWorker)
	return mux
}

// Close ends every Attach stream, which a graceful shutdown would otherwise
// wait on until its timeout.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, b := range h.browsers {
		b.cancel()
	}
}

// Guard keeps the server to this machine. There is no token: a process of
// the user's could read the browser's cookies anyway, so what has to be kept
// out is web pages.
//   - Host must be a loopback name, against DNS rebinding.
//   - BrowserService only takes the San Remote extension's origin, so another
//     extension or a page cannot attach and receive the commands.
//   - Every other service takes no Origin at all: browsers always send one on
//     a POST, and the CLI and MCP server never do.
//
// extensionIDs are the extensions allowed to attach (default: ExtensionID).
func Guard(next http.Handler, extensionIDs ...string) http.Handler {
	return guard(next, IsLoopback, "san_remote only answers on a loopback address", extensionIDs)
}

// GuardLAN is Guard for a server that listens on the local network too (the
// tower's Browser Remote Server on all networks; the user, 2026-10-28): Host
// may also be an address of a private network or this machine's name, still
// never another name, against DNS rebinding. Anyone on that network can then
// run code in the attached browsers. The Origin rules are Guard's.
func GuardLAN(next http.Handler, extensionIDs ...string) http.Handler {
	name, _ := os.Hostname()
	local := func(host string) bool { return IsLoopback(host) || IsLocalNetwork(host, name) }
	return guard(next, local, "san_remote only answers on this machine's name or a local network address", extensionIDs)
}

func guard(next http.Handler, hostOK func(string) bool, refusal string, extensionIDs []string) http.Handler {
	if len(extensionIDs) == 0 {
		extensionIDs = []string{ExtensionID}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hostOK(r.Host) {
			http.Error(w, refusal, http.StatusForbidden)
			return
		}
		origin := r.Header.Get("Origin")
		if strings.HasPrefix(r.URL.Path, "/"+remotev1connect.BrowserServiceName+"/") {
			id, ok := strings.CutPrefix(origin, "chrome-extension://")
			if !ok || !slices.Contains(extensionIDs, id) {
				http.Error(w, "only the San Remote extension may attach", http.StatusForbidden)
				return
			}
		} else if origin != "" {
			http.Error(w, "san_remote does not take calls from web pages", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// IsLoopback says whether a host or host:port is localhost or a loopback IP.
func IsLoopback(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// cgnat is 100.64.0.0/10, which VPNs such as Tailscale give out.
var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

// IsLocalNetwork says whether a host or host:port is an address of a private
// network (10/8, 172.16/12, 192.168/16, fc00::/7, link-local, 100.64/10) or
// the machine called name (raspi, raspi.local, raspi.lan).
func IsLocalNetwork(hostport, name string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsPrivate() || ip.IsLinkLocalUnicast() || cgnat.Contains(ip)
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	name = strings.ToLower(name)
	return name != "" && (host == name || host == name+".local" || host == name+".lan")
}

// ---- browsers ------------------------------------------------------------------------

func (h *Hub) attach(ctx context.Context, req *v1.AttachRequest, stream *connect.ServerStream[v1.AttachResponse]) error {
	if req.GetBrowserId() == "" {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("browser_id is required"))
	}
	bctx, cancel := context.WithCancel(ctx)
	defer cancel()
	b := &browser{
		info: &v1.Browser{
			Id:               req.GetBrowserId(),
			Name:             req.GetName(),
			UserAgent:        req.GetUserAgent(),
			ExtensionVersion: req.GetExtensionVersion(),
			AttachedAt:       timestamppb.Now(),
			Services:         announced(req.GetServices()),
		},
		send:   make(chan *v1.AttachResponse, 16),
		ctx:    bctx,
		cancel: cancel,
	}
	h.mu.Lock()
	if old := h.browsers[b.info.Id]; old != nil {
		// The extension's service worker restarted before the old stream was
		// seen to close.
		old.cancel()
	}
	h.browsers[b.info.Id] = b
	if h.attached != nil {
		close(h.attached)
		h.attached = nil
	}
	h.mu.Unlock()
	h.log.Info("browser attached", "id", b.info.Id, "name", b.info.Name, "services", b.info.Services)
	defer func() {
		h.mu.Lock()
		if h.browsers[b.info.Id] == b {
			delete(h.browsers, b.info.Id)
		}
		h.mu.Unlock()
		h.log.Info("browser detached", "id", b.info.Id, "name", b.info.Name)
	}()

	ping := &v1.AttachResponse{Command: &v1.AttachResponse_Ping{Ping: &v1.Ping{}}}
	// The first ping also sends the response headers, which tells the
	// extension it is attached.
	if err := stream.Send(ping); err != nil {
		return err
	}
	t := time.NewTicker(h.pingEvery)
	defer t.Stop()
	for {
		var msg *v1.AttachResponse
		select {
		case <-bctx.Done():
			return nil
		case <-t.C:
			msg = ping
		case msg = <-b.send:
		}
		if err := stream.Send(msg); err != nil {
			return err
		}
	}
}

func (h *Hub) reply(ctx context.Context, req *v1.ReplyRequest) error {
	h.mu.Lock()
	p := h.pending[req.GetCommandId()]
	h.mu.Unlock()
	if p == nil {
		return connect.NewError(connect.CodeNotFound, fmt.Errorf("no command %q is waiting (it may have timed out)", req.GetCommandId()))
	}
	piece, isRPC := req.GetResult().(*v1.ReplyRequest_RpcReply)
	switch {
	case p.rpc != nil && isRPC:
		return p.rpc.deliver(ctx, piece.RpcReply)
	case p.rpc != nil:
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%s is a worker-service call: answer it with rpc_reply", req.GetCommandId()))
	case isRPC:
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%s is not a worker-service call", req.GetCommandId()))
	}
	select {
	case p.reply <- req:
	default: // answered twice
	}
	return nil
}

// Browsers lists the attached browsers, the longest attached first.
func (h *Hub) Browsers() []*v1.Browser {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]*v1.Browser, 0, len(h.browsers))
	for _, b := range h.browsers {
		out = append(out, b.info)
	}
	slices.SortFunc(out, func(a, b *v1.Browser) int { return a.AttachedAt.AsTime().Compare(b.AttachedAt.AsTime()) })
	return out
}

// pick finds the browser named by sel (its id or name, ignoring case), or
// the only one attached when sel is empty. When none is attached, it waits
// up to AttachWait for one.
func (h *Hub) pick(ctx context.Context, sel string) (*browser, error) {
	deadline := time.Now().Add(h.AttachWait)
	for {
		h.mu.Lock()
		if len(h.browsers) > 0 || !time.Now().Before(deadline) {
			defer h.mu.Unlock()
			return h.pickLocked(sel)
		}
		if h.attached == nil {
			h.attached = make(chan struct{})
		}
		attached := h.attached
		h.mu.Unlock()
		timer := time.NewTimer(time.Until(deadline))
		select {
		case <-attached:
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		}
		timer.Stop()
	}
}

func (h *Hub) pickLocked(sel string) (*browser, error) {
	var found []*browser
	for _, b := range h.browsers {
		if sel == "" || b.info.Id == sel || strings.EqualFold(b.info.Name, sel) {
			found = append(found, b)
		}
	}
	switch {
	case len(found) == 1:
		return found[0], nil
	case len(h.browsers) == 0:
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("no browser is attached: is the San Remote extension installed and pointed at this server?"))
	case len(found) == 0:
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no attached browser is called %q (attached: %s)", sel, h.namesLocked()))
	default:
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("several browsers are attached, pick one by id or name: %s", h.namesLocked()))
	}
}

func (h *Hub) namesLocked() string {
	var names []string
	for _, b := range h.browsers {
		names = append(names, fmt.Sprintf("%s (%s)", b.info.Name, b.info.Id))
	}
	slices.Sort(names)
	return strings.Join(names, ", ")
}

// call sends cmd to the browser named by sel and waits for its reply, up to
// timeoutMs (0 is 30s) plus the grace.
func (h *Hub) call(ctx context.Context, sel string, timeoutMs int32, cmd *v1.AttachResponse) (*v1.ReplyRequest, error) {
	b, err := h.pick(ctx, sel)
	if err != nil {
		return nil, err
	}
	wait := defaultWait
	if timeoutMs > 0 {
		wait = time.Duration(timeoutMs) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, wait+h.grace)
	defer cancel()

	id := newID()
	cmd.CommandId = id
	p := &pending{browser: b, reply: make(chan *v1.ReplyRequest, 1)}
	h.mu.Lock()
	h.pending[id] = p
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.pending, id)
		h.mu.Unlock()
	}()

	select {
	case b.send <- cmd:
	case <-b.ctx.Done():
		return nil, detached(b)
	case <-ctx.Done():
		return nil, timedOut(ctx)
	}
	select {
	case r := <-p.reply:
		if msg, ok := r.GetResult().(*v1.ReplyRequest_Error); ok {
			return nil, connect.NewError(connect.CodeAborted, errors.New(msg.Error))
		}
		return r, nil
	case <-b.ctx.Done():
		return nil, detached(b)
	case <-ctx.Done():
		return nil, timedOut(ctx)
	}
}

func detached(b *browser) error {
	return connect.NewError(connect.CodeUnavailable, fmt.Errorf("browser %s went away before it answered", b.info.Name))
}

func timedOut(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return connect.NewError(connect.CodeDeadlineExceeded, errors.New("the browser did not answer in time"))
	}
	return connect.NewError(connect.CodeCanceled, ctx.Err())
}

func newID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
