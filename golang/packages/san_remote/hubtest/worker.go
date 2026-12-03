package hubtest

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	v1 "github.com/wargasipil/san_remote/gen/san/remote/v1"
	"github.com/wargasipil/san_remote/gen/san/remote/v1/remotev1connect"
	workertestv1 "github.com/wargasipil/san_remote/gen/san/remote/workertest/v1"
	"github.com/wargasipil/san_remote/gen/san/remote/workertest/v1/workertestv1connect"
	"github.com/wargasipil/san_remote/hub"
)

// Worker is a fake browser whose extension serves worker services, the way
// the extension's service worker does: each rpc_call the hub sends is run
// by handler (a Go Connect handler standing in for the worker's router),
// and its response goes back as numbered rpc_reply pieces, one Reply at a
// time. An rpc_cancel cancels the handler's request context. Classic
// commands are answered with Answer.
type Worker struct {
	t      testing.TB
	client remotev1connect.BrowserServiceClient
	ctx    context.Context
	stop   context.CancelFunc

	mu      sync.Mutex
	onCall  func(id string, call *v1.RpcCall)
	calls   []string // paths, in arrival order
	cancels []string // "<id>: <reason>"
	running map[string]context.CancelFunc
	handler http.Handler
}

// AttachWorker attaches a fake browser that announces services and serves
// them with handler. It returns once attached.
func AttachWorker(t testing.TB, url, id, name string, services []string, handler http.Handler) *Worker {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	w := &Worker{t: t, ctx: ctx, stop: stop, running: map[string]context.CancelFunc{}, handler: handler}
	w.client = BrowserClient(url)
	stream, err := w.client.Attach(ctx, connect.NewRequest(&v1.AttachRequest{BrowserId: id, Name: name, ExtensionVersion: "test", Services: services}))
	if err != nil {
		t.Fatal(err)
	}
	if !stream.Receive() { // the first ping
		t.Fatalf("attach: %v", stream.Err())
	}
	go func() {
		for stream.Receive() {
			cmd := stream.Msg()
			switch c := cmd.Command.(type) {
			case *v1.AttachResponse_Ping:
			case *v1.AttachResponse_RpcCall:
				w.mu.Lock()
				w.calls = append(w.calls, c.RpcCall.GetPath())
				on := w.onCall
				w.mu.Unlock()
				if on != nil {
					go on(cmd.CommandId, c.RpcCall)
				} else {
					go w.serve(cmd.CommandId, c.RpcCall)
				}
			case *v1.AttachResponse_RpcCancel:
				w.mu.Lock()
				w.cancels = append(w.cancels, cmd.CommandId+": "+c.RpcCancel.GetReason())
				cancel := w.running[cmd.CommandId]
				w.mu.Unlock()
				if cancel != nil {
					cancel()
				}
			default:
				go func() {
					r := Answer(cmd)
					r.CommandId = cmd.CommandId
					w.client.Reply(ctx, connect.NewRequest(r))
				}()
			}
		}
	}()
	return w
}

// OnCall makes f answer the rpc_calls that arrive from now on, instead of
// the handler: for tests of what the hub does with odd replies. f sends the
// pieces with Reply.
func (w *Worker) OnCall(f func(id string, call *v1.RpcCall)) {
	w.mu.Lock()
	w.onCall = f
	w.mu.Unlock()
}

// BrowserClient is a BrowserService client that calls as the extension
// does (with its Origin).
func BrowserClient(url string) remotev1connect.BrowserServiceClient {
	return remotev1connect.NewBrowserServiceClient(ExtensionClient(), url)
}

// Detach ends the fake browser's Attach stream, as a stopped service worker
// does.
func (w *Worker) Detach() { w.stop() }

// Calls are the paths of the rpc_calls that reached the fake browser.
func (w *Worker) Calls() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.calls...)
}

// Cancels are the rpc_cancels that reached it, as "<id>: <reason>".
func (w *Worker) Cancels() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.cancels...)
}

// Reply sends one rpc_reply piece of call id, as the extension does.
func (w *Worker) Reply(id string, seq uint32, piece *v1.RpcReply) error {
	piece.Seq = seq
	_, err := w.client.Reply(w.ctx, connect.NewRequest(&v1.ReplyRequest{CommandId: id, Result: &v1.ReplyRequest_RpcReply{RpcReply: piece}}))
	return err
}

func (w *Worker) serve(id string, call *v1.RpcCall) {
	ctx, cancel := context.WithCancel(w.ctx)
	defer cancel()
	w.mu.Lock()
	w.running[id] = cancel
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		delete(w.running, id)
		w.mu.Unlock()
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://worker.invalid"+call.GetPath(), bytes.NewReader(call.GetBody()))
	if err != nil {
		w.t.Errorf("rpc_call %s: %v", call.GetPath(), err)
		return
	}
	for _, h := range call.GetHeaders() {
		req.Header.Add(h.GetName(), h.GetValue())
	}
	rw := &replyWriter{w: w, id: id, header: http.Header{}, cancel: cancel}
	w.handler.ServeHTTP(rw, req)
	rw.finish()
}

// replyWriter turns a handler's response into rpc_reply pieces.
type replyWriter struct {
	w      *Worker
	id     string
	header http.Header
	cancel context.CancelFunc
	seq    uint32
	head   bool
	failed bool
}

func (r *replyWriter) Header() http.Header { return r.header }

func (r *replyWriter) WriteHeader(status int) {
	if r.head {
		return
	}
	r.head = true
	var hs []*v1.Header
	for name, values := range r.header {
		for _, v := range values {
			hs = append(hs, &v1.Header{Name: name, Value: v})
		}
	}
	r.send(&v1.RpcReply{Part: &v1.RpcReply_Head{Head: &v1.RpcHead{Status: int32(status), Headers: hs}}})
}

func (r *replyWriter) Write(p []byte) (int, error) {
	r.WriteHeader(http.StatusOK)
	for n := 0; n < len(p); n += hub.MaxWorkerChunkBytes {
		piece := p[n:min(n+hub.MaxWorkerChunkBytes, len(p))]
		r.send(&v1.RpcReply{Part: &v1.RpcReply_Data{Data: bytes.Clone(piece)}})
		if r.failed {
			return n, errors.New("the hub refused the reply")
		}
	}
	return len(p), nil
}

func (r *replyWriter) Flush() { r.WriteHeader(http.StatusOK) }

func (r *replyWriter) finish() {
	r.WriteHeader(http.StatusOK)
	var trailers []*v1.Header
	for name, values := range r.header {
		if t, ok := cutTrailer(name); ok {
			for _, v := range values {
				trailers = append(trailers, &v1.Header{Name: t, Value: v})
			}
		}
	}
	r.send(&v1.RpcReply{Part: &v1.RpcReply_End{End: &v1.RpcEnd{Trailers: trailers}}})
}

// send waits for the hub to take the piece; when it refuses (the call is
// over), the handler is cancelled and nothing more is sent.
func (r *replyWriter) send(piece *v1.RpcReply) {
	if r.failed {
		return
	}
	r.seq++
	if err := r.w.Reply(r.id, r.seq, piece); err != nil {
		r.failed = true
		r.cancel()
	}
}

func cutTrailer(name string) (string, bool) {
	if len(name) > len(http.TrailerPrefix) && http.CanonicalHeaderKey(name[:len(http.TrailerPrefix)]) == http.CanonicalHeaderKey(http.TrailerPrefix) {
		return name[len(http.TrailerPrefix):], true
	}
	return "", false
}

// WorkerTestServices is what a fake worker serving WorkerTest announces.
var WorkerTestServices = []string{workertestv1connect.WorkerTestServiceName}

// WorkerTest is WorkerTestService as the extension's test build serves it,
// in Go: Echo reports the San-Remote-Browser and San-Remote-Tab headers it
// got as the target, and Hang keeps its outcome for Outcome.
type WorkerTest struct {
	mu       sync.Mutex
	outcomes map[string]string
}

// NewWorkerTest is a WorkerTest with no calls yet.
func NewWorkerTest() *WorkerTest { return &WorkerTest{outcomes: map[string]string{}} }

// Handler serves it under its Connect path, as a worker's router would.
func (s *WorkerTest) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle(workertestv1connect.NewWorkerTestServiceHandler(s))
	return mux
}

// State is how the Hang call with that id is doing: "running",
// "cancelled", "finished", or "" when it never came.
func (s *WorkerTest) State(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.outcomes[id]
}

func (s *WorkerTest) Echo(_ context.Context, req *connect.Request[workertestv1.EchoRequest]) (*connect.Response[workertestv1.EchoResponse], error) {
	tab, _ := strconv.Atoi(req.Header().Get(hub.TabHeader))
	res := connect.NewResponse(&workertestv1.EchoResponse{
		Text:           req.Msg.GetText(),
		Data:           req.Msg.GetData(),
		Browser:        req.Header().Get(hub.BrowserHeader),
		Tab:            int32(tab),
		CallerExternal: true,
		CallerOrigin:   "hub",
	})
	res.Header().Set("X-Echo", req.Msg.GetText())
	res.Trailer().Set("X-Done", "yes")
	return res, nil
}

func (s *WorkerTest) Count(ctx context.Context, req *connect.Request[workertestv1.CountRequest], stream *connect.ServerStream[workertestv1.CountResponse]) error {
	for n := int32(1); n <= req.Msg.GetTo(); n++ {
		if d := req.Msg.GetIntervalMs(); d > 0 {
			select {
			case <-time.After(time.Duration(d) * time.Millisecond):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if err := stream.Send(&workertestv1.CountResponse{Number: n}); err != nil {
			return err
		}
	}
	return nil
}

func (s *WorkerTest) Hang(ctx context.Context, req *connect.Request[workertestv1.HangRequest]) (*connect.Response[workertestv1.HangResponse], error) {
	id := req.Msg.GetId()
	s.set(id, "running")
	var wait <-chan time.Time
	if d := req.Msg.GetDurationMs(); d > 0 {
		wait = time.After(time.Duration(d) * time.Millisecond)
	}
	select {
	case <-ctx.Done():
		s.set(id, "cancelled")
		return nil, ctx.Err()
	case <-wait:
		s.set(id, "finished")
		return connect.NewResponse(&workertestv1.HangResponse{}), nil
	}
}

func (s *WorkerTest) set(id, state string) {
	s.mu.Lock()
	s.outcomes[id] = state
	s.mu.Unlock()
}

func (s *WorkerTest) Outcome(_ context.Context, req *connect.Request[workertestv1.OutcomeRequest]) (*connect.Response[workertestv1.OutcomeResponse], error) {
	return connect.NewResponse(&workertestv1.OutcomeResponse{State: s.State(req.Msg.GetId())}), nil
}

func (s *WorkerTest) NeedTab(_ context.Context, req *connect.Request[workertestv1.NeedTabRequest]) (*connect.Response[workertestv1.NeedTabResponse], error) {
	tab, _ := strconv.Atoi(req.Header().Get(hub.TabHeader))
	if tab <= 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("this method needs a tab: send San-Remote-Tab"))
	}
	return connect.NewResponse(&workertestv1.NeedTabResponse{Tab: int32(tab)}), nil
}
