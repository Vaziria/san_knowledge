package hub

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"

	v1 "github.com/wargasipil/san_remote/gen/san/remote/v1"
	"github.com/wargasipil/san_remote/gen/san/remote/v1/remotev1connect"
)

// Worker services are Connect services that the San Remote extension's
// service worker serves through the hub (docs/worker-services.md; the user,
// 2026-12-03: "we need ability to call that service worker by san remote as
// connect rpc to"). A Go client calls one at the hub's own URL, as any
// Connect service: every path the hub does not serve itself
// (BrowserService, RemoteService) is a worker service. The hub carries the
// call to the picked browser down its Attach stream as an rpc_call, and
// writes the numbered rpc_reply pieces the browser sends back as the HTTP
// response. Unary and server-streaming methods, Connect protocol only.

const (
	// BrowserHeader names the browser a worker-service call goes to: its id
	// or name, as `san_remote browsers` lists it. It may be left out when one
	// browser is attached (the user, 2026-12-03: "and what browser and tab we
	// remote identity is passed in connect rpc context").
	BrowserHeader = "San-Remote-Browser"
	// TabHeader is the tab a worker-service call is about: a positive tab
	// id, passed on to the worker, which reads it as targetKey's tab.
	// Optional; a method that needs a tab fails invalid_argument without one.
	TabHeader = "San-Remote-Tab"
	// MaxWorkerRequestBytes is the largest request body a worker-service call
	// takes (4 MiB): it travels to the browser in one Attach message.
	MaxWorkerRequestBytes = 4 << 20
	// MaxWorkerChunkBytes is the largest piece of a response the browser may
	// send in one Reply (1 MiB).
	MaxWorkerChunkBytes = 1 << 20
)

const (
	// maxUnaryResponseBytes bounds a unary response, which the hub holds
	// until it is complete so a browser that goes away midway still gets a
	// clean unavailable.
	maxUnaryResponseBytes = 32 << 20
	// rpcQueue is how many response pieces the hub holds per call before
	// the browser's next Reply waits: a slow reader slows the worker down
	// instead of filling memory.
	rpcQueue = 8
	// cancelWait bounds sending an rpc_cancel down a busy Attach stream.
	cancelWait = 5 * time.Second
)

// connectErrors writes errors in the protocol of the request: JSON for a
// unary call, an end-of-stream message for a stream.
var connectErrors = connect.NewErrorWriter()

// rpcCall is one worker-service call in flight.
type rpcCall struct {
	id    string
	b     *browser
	parts chan *v1.RpcReply
	// done is closed when the hub has finished with the call, for any
	// reason; a Reply waiting to hand over a piece then gives up.
	done chan struct{}
	// bad holds the first protocol fault of the browser's replies.
	bad chan error

	// deliver holds mu while it checks a piece's number and queues it, so
	// pieces are queued in order.
	mu   sync.Mutex
	next uint32
}

// deliver queues one piece of the response for the HTTP handler. It waits
// while the queue is full (so the browser sends no faster than the caller
// reads), and fails once the call is over: the extension then stops the
// method.
func (c *rpcCall) deliver(ctx context.Context, r *v1.RpcReply) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.done:
		return callOver(c.id)
	default:
	}
	if err := checkPiece(r); err != nil {
		c.fault(err)
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	if r.GetSeq() != c.next {
		err := fmt.Errorf("reply %d of call %s came out of order: expected %d", r.GetSeq(), c.id, c.next)
		c.fault(err)
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	c.next++
	select {
	case c.parts <- r:
		return nil
	case <-c.done:
		return callOver(c.id)
	case <-ctx.Done():
		// The piece is lost, so the response can't go on.
		c.fault(errors.New("the browser stopped sending the response"))
		return ctx.Err()
	}
}

func (c *rpcCall) fault(err error) {
	select {
	case c.bad <- err:
	default:
	}
}

func callOver(id string) error {
	return connect.NewError(connect.CodeNotFound, fmt.Errorf("call %s is over (cancelled, timed out, or its caller went away)", id))
}

func checkPiece(r *v1.RpcReply) error {
	switch p := r.GetPart().(type) {
	case nil:
		return errors.New("an rpc_reply without a part")
	case *v1.RpcReply_Data:
		if len(p.Data) > MaxWorkerChunkBytes {
			return fmt.Errorf("a response piece of %d bytes is over the %d byte limit", len(p.Data), MaxWorkerChunkBytes)
		}
	}
	return nil
}

// serveWorker carries one call for a worker service to a browser: the
// fallback route of the hub's mux, behind Guard.
func (h *Hub) serveWorker(w http.ResponseWriter, r *http.Request) {
	service, ok := procedureService(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "worker services take Connect POST requests", http.StatusMethodNotAllowed)
		return
	}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/grpc") {
		connectErrors.Write(w, r, connect.NewError(connect.CodeUnimplemented,
			errors.New("worker services speak the Connect protocol only, not gRPC or gRPC-Web: drop connect.WithGRPC / WithGRPCWeb from the client")))
		return
	}
	tab, err := parseTab(r.Header.Get(TabHeader))
	if err != nil {
		connectErrors.Write(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxWorkerRequestBytes+1))
	if err != nil {
		connectErrors.Write(w, r, connect.NewError(connect.CodeUnknown, fmt.Errorf("reading the request: %w", err)))
		return
	}
	if len(body) > MaxWorkerRequestBytes {
		connectErrors.Write(w, r, connect.NewError(connect.CodeResourceExhausted,
			fmt.Errorf("the request is larger than %d bytes, the most a worker-service call takes", MaxWorkerRequestBytes)))
		return
	}

	ctx := r.Context()
	if d, ok := connectTimeout(r.Header); ok {
		// The worker gets the same deadline from the header; the grace lets
		// its own deadline_exceeded arrive first.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d+h.grace)
		defer cancel()
	}
	b, err := h.pick(ctx, r.Header.Get(BrowserHeader))
	if err != nil {
		connectErrors.Write(w, r, workerPickError(err))
		return
	}
	if !slices.Contains(b.info.Services, service) {
		connectErrors.Write(w, r, notServed(b, service))
		return
	}

	c := &rpcCall{id: newID(), b: b, parts: make(chan *v1.RpcReply, rpcQueue), done: make(chan struct{}), bad: make(chan error, 1), next: 1}
	h.mu.Lock()
	h.pending[c.id] = &pending{browser: b, rpc: c}
	h.mu.Unlock()
	defer func() {
		close(c.done)
		h.mu.Lock()
		delete(h.pending, c.id)
		h.mu.Unlock()
	}()
	h.log.Debug("worker call", "id", c.id, "path", r.URL.Path, "browser", b.info.Name, "tab", tab)

	cmd := &v1.AttachResponse{CommandId: c.id, Command: &v1.AttachResponse_RpcCall{RpcCall: &v1.RpcCall{
		Path:    r.URL.Path,
		Headers: forwardHeaders(r.Header),
		Body:    body,
	}}}
	select {
	case b.send <- cmd:
	case <-b.ctx.Done():
		connectErrors.Write(w, r, detached(b))
		return
	case <-ctx.Done():
		connectErrors.Write(w, r, timedOut(ctx))
		return
	}
	h.relay(ctx, w, r, c)
}

// relay writes the browser's reply pieces as the HTTP response, until the
// response ends, the browser goes away, or the caller does.
func (h *Hub) relay(ctx context.Context, w http.ResponseWriter, r *http.Request, c *rpcCall) {
	out := &rpcResponse{w: w, r: r, stream: strings.HasPrefix(r.Header.Get("Content-Type"), "application/connect+")}
	for {
		select {
		case p := <-c.parts:
			end, err := out.piece(p)
			if err != nil {
				h.cancelRPC(c, err.Error())
				out.fail(connect.NewError(connect.CodeInternal, err))
				return
			}
			if end {
				return
			}
		case err := <-c.bad:
			h.cancelRPC(c, err.Error())
			out.fail(connect.NewError(connect.CodeInternal, fmt.Errorf("browser %s broke the response: %w", c.b.info.Name, err)))
			return
		case <-c.b.ctx.Done():
			out.fail(detached(c.b))
			return
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				h.cancelRPC(c, "deadline exceeded")
				out.fail(timedOut(ctx))
				return
			}
			// The caller went away: nobody reads what would be written.
			h.cancelRPC(c, "the caller went away")
			return
		}
	}
}

// cancelRPC tells the browser to stop a call. It gives up when the
// browser is gone or its stream stays full.
func (h *Hub) cancelRPC(c *rpcCall, reason string) {
	t := time.NewTimer(cancelWait)
	defer t.Stop()
	select {
	case c.b.send <- &v1.AttachResponse{CommandId: c.id, Command: &v1.AttachResponse_RpcCancel{RpcCancel: &v1.RpcCancel{Reason: reason}}}:
	case <-c.b.ctx.Done():
	case <-t.C:
	}
}

// rpcResponse is the HTTP response of one worker-service call. A unary
// response is held until it is complete; a stream goes out as it comes,
// with its envelopes followed so an error can still be put at the end.
type rpcResponse struct {
	w      http.ResponseWriter
	r      *http.Request
	stream bool

	head    *v1.RpcHead
	wrote   bool // the head went out
	body    []byte
	frames  envelopes
	flusher http.Flusher
}

// piece handles one reply piece; end is true when the response is
// complete or has failed (and was answered).
func (o *rpcResponse) piece(p *v1.RpcReply) (end bool, err error) {
	switch part := p.GetPart().(type) {
	case *v1.RpcReply_Head:
		if o.head != nil {
			return false, errors.New("a second response head")
		}
		o.head = part.Head
		if o.stream {
			o.writeHead()
		}
	case *v1.RpcReply_Data:
		if o.head == nil {
			return false, errors.New("response data before its head")
		}
		if !o.stream {
			if len(o.body)+len(part.Data) > maxUnaryResponseBytes {
				return false, fmt.Errorf("a unary response larger than %d bytes", maxUnaryResponseBytes)
			}
			o.body = append(o.body, part.Data...)
			return false, nil
		}
		o.frames.feed(part.Data)
		o.w.Write(part.Data)
		o.flush()
	case *v1.RpcReply_End:
		if o.head == nil {
			return false, errors.New("a response end before its head")
		}
		if !o.wrote {
			o.writeHead()
			o.w.Write(o.body)
		}
		for _, t := range part.End.GetTrailers() {
			o.w.Header().Add(http.TrailerPrefix+t.GetName(), t.GetValue())
		}
		return true, nil
	case *v1.RpcReply_Error:
		code, ok := codeOf(part.Error.GetCode())
		if !ok {
			code = connect.CodeUnknown
		}
		o.fail(connect.NewError(code, errors.New(part.Error.GetMessage())))
		return true, nil
	}
	return false, nil
}

func (o *rpcResponse) writeHead() {
	h := o.w.Header()
	for _, x := range o.head.GetHeaders() {
		if !dropped(x.GetName()) {
			h.Add(x.GetName(), x.GetValue())
		}
	}
	status := int(o.head.GetStatus())
	if status < 100 || status > 999 {
		status = http.StatusOK
	}
	o.w.WriteHeader(status)
	o.wrote = true
	o.flusher, _ = o.w.(http.Flusher)
	o.flush()
}

func (o *rpcResponse) flush() {
	if o.flusher != nil {
		o.flusher.Flush()
	}
}

// fail ends the response with err: as the error response when nothing was
// written yet, as an end-of-stream error between two messages of a stream,
// else by breaking the connection (the caller sees the call fail rather
// than a cut response that looks whole).
func (o *rpcResponse) fail(err error) {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		ce = connect.NewError(connect.CodeUnknown, err)
	}
	switch {
	case !o.wrote:
		connectErrors.Write(o.w, o.r, ce)
	case o.stream && o.frames.ended:
		// The end-of-stream message is out: the call is complete for the caller.
	case o.stream && o.frames.between():
		o.w.Write(endStreamError(ce))
		o.flush()
	default:
		panic(http.ErrAbortHandler)
	}
}

// envelopes follows the Connect streaming envelopes of a response body
// (a flags byte, a 4-byte length, the message), however it is split.
type envelopes struct {
	head  [5]byte
	headN int
	left  uint32
	ended bool // the end-of-stream message has been written whole
	last  byte // flags of the envelope being read
}

func (e *envelopes) feed(p []byte) {
	for len(p) > 0 {
		if e.left > 0 {
			n := min(uint32(len(p)), e.left)
			e.left -= n
			p = p[n:]
			if e.left == 0 && e.last&2 != 0 {
				e.ended = true
			}
			continue
		}
		n := copy(e.head[e.headN:], p)
		e.headN += n
		p = p[n:]
		if e.headN == 5 {
			e.headN = 0
			e.last = e.head[0]
			e.left = binary.BigEndian.Uint32(e.head[1:])
			if e.left == 0 && e.last&2 != 0 {
				e.ended = true
			}
		}
	}
}

// between says whether the body so far ends on a message boundary.
func (e *envelopes) between() bool { return e.headN == 0 && e.left == 0 }

// endStreamError is a Connect end-of-stream message carrying err.
func endStreamError(err *connect.Error) []byte {
	j, _ := json.Marshal(map[string]any{"error": map[string]string{"code": err.Code().String(), "message": err.Message()}})
	out := make([]byte, 5+len(j))
	out[0] = 2
	binary.BigEndian.PutUint32(out[1:], uint32(len(j)))
	copy(out[5:], j)
	return out
}

// procedureService is the service of a Connect path "/pkg.Service/Method".
func procedureService(path string) (string, bool) {
	rest, ok := strings.CutPrefix(path, "/")
	if !ok {
		return "", false
	}
	service, method, ok := strings.Cut(rest, "/")
	if !ok || service == "" || method == "" || strings.Contains(method, "/") {
		return "", false
	}
	return service, true
}

// parseTab reads TabHeader: empty, or a positive tab id.
func parseTab(v string) (int64, error) {
	if v == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 32)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%s must be a positive tab id, got %q", TabHeader, v)
	}
	return n, nil
}

// connectTimeout reads Connect-Timeout-Ms.
func connectTimeout(h http.Header) (time.Duration, bool) {
	v := h.Get("Connect-Timeout-Ms")
	if v == "" || len(v) > 10 {
		return 0, false
	}
	ms, err := strconv.ParseInt(v, 10, 64)
	if err != nil || ms < 0 {
		return 0, false
	}
	return time.Duration(ms) * time.Millisecond, true
}

// hopHeaders are not passed between the caller and the worker: the
// connection's own, and credentials the worker has no use for.
var hopHeaders = []string{
	"Connection", "Keep-Alive", "Proxy-Connection", "Proxy-Authenticate", "Proxy-Authorization",
	"Te", "Trailer", "Transfer-Encoding", "Upgrade", "Content-Length", "Host",
	"Cookie", "Set-Cookie", "Authorization", "Accept-Encoding", "Content-Encoding",
}

func dropped(name string) bool {
	return slices.ContainsFunc(hopHeaders, func(h string) bool { return strings.EqualFold(h, name) })
}

// forwardHeaders are the request headers the worker gets.
func forwardHeaders(h http.Header) []*v1.Header {
	var out []*v1.Header
	for name, values := range h {
		if dropped(name) {
			continue
		}
		for _, v := range values {
			out = append(out, &v1.Header{Name: name, Value: v})
		}
	}
	slices.SortStableFunc(out, func(a, b *v1.Header) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// codeOf reads a Connect code name ("unimplemented").
func codeOf(name string) (connect.Code, bool) {
	var c connect.Code
	if err := c.UnmarshalText([]byte(name)); err != nil {
		return 0, false
	}
	return c, true
}

// workerPickError adds to pick's "several browsers" error how to name one.
func workerPickError(err error) error {
	var ce *connect.Error
	if errors.As(err, &ce) && ce.Code() == connect.CodeFailedPrecondition {
		return connect.NewError(ce.Code(), fmt.Errorf("%s; name one in the %s header (Target.Browser with san_remote.WithTarget in Go)", ce.Message(), BrowserHeader))
	}
	return err
}

// notServed is the unimplemented answer for a service the picked browser
// did not announce. It comes at once, without asking the browser.
func notServed(b *browser, service string) error {
	if len(b.info.Services) == 0 {
		return connect.NewError(connect.CodeUnimplemented, fmt.Errorf(
			"browser %s announces no worker services, so it cannot serve %s: its San Remote extension is older than worker services or was not reloaded since its build (update it and press Reload in chrome://extensions), or it registers none",
			b.info.Name, service))
	}
	return connect.NewError(connect.CodeUnimplemented, fmt.Errorf(
		"browser %s does not serve %s (it serves %s): register it in the extension's services.ts, rebuild and reload the extension",
		b.info.Name, service, strings.Join(b.info.Services, ", ")))
}

// announced keeps the worker services of an AttachRequest that the hub
// can forward: named, each once, and not one the hub serves itself.
func announced(services []string) []string {
	var out []string
	for _, s := range services {
		s = strings.TrimSpace(s)
		if s == "" || s == remotev1connect.BrowserServiceName || s == remotev1connect.RemoteServiceName || slices.Contains(out, s) {
			continue
		}
		out = append(out, s)
	}
	return out
}
