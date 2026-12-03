package hub_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"

	v1 "github.com/wargasipil/san_remote/gen/san/remote/v1"
	workertestv1 "github.com/wargasipil/san_remote/gen/san/remote/workertest/v1"
	"github.com/wargasipil/san_remote/gen/san/remote/workertest/v1/workertestv1connect"
	"github.com/wargasipil/san_remote/hub"
	"github.com/wargasipil/san_remote/hubtest"
)

// The worker-service tunnel (worker.go), with a fake extension that serves
// WorkerTestService from a Go handler the way the service worker does.

func workerClient(url string, opts ...connect.ClientOption) workertestv1connect.WorkerTestServiceClient {
	return workertestv1connect.NewWorkerTestServiceClient(http.DefaultClient, url, opts...)
}

func echo(text string, headers ...string) *connect.Request[workertestv1.EchoRequest] {
	req := connect.NewRequest(&workertestv1.EchoRequest{Text: text})
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header().Set(headers[i], headers[i+1])
	}
	return req
}

func eventually(t *testing.T, what string, check func() bool) {
	t.Helper()
	until := time.Now().Add(5 * time.Second)
	for !check() {
		if time.Now().After(until) {
			t.Fatalf("waited 5s for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func wantCode(t *testing.T, err error, code connect.Code, text string) {
	t.Helper()
	if connect.CodeOf(err) != code || !strings.Contains(err.Error(), text) {
		t.Fatalf("err = %v, want %s with %q", err, code, text)
	}
}

func TestWorkerUnary(t *testing.T) {
	_, url := hubtest.Start(t)
	w := hubtest.AttachWorker(t, url, "b1", "Chrome", hubtest.WorkerTestServices, hubtest.NewWorkerTest().Handler())
	c := workerClient(url)

	res, err := c.Echo(context.Background(), echo("hi", hub.TabHeader, "42", "X-Mine", "kept"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Msg.Text != "hi" || res.Msg.Tab != 42 || res.Msg.Browser != "" {
		t.Errorf("echo: %v", res.Msg)
	}
	if res.Header().Get("X-Echo") != "hi" || res.Trailer().Get("X-Done") != "yes" {
		t.Errorf("header %v trailer %v", res.Header(), res.Trailer())
	}
	res, err = c.Echo(context.Background(), echo("named", hub.BrowserHeader, "chrome"))
	if err != nil || res.Msg.Browser != "chrome" || res.Msg.Tab != 0 {
		t.Errorf("named: %v %v", res, err)
	}
	if got := w.Calls(); len(got) != 2 || got[0] != "/"+workertestv1connect.WorkerTestServiceName+"/Echo" {
		t.Errorf("calls: %v", got)
	}
	// JSON works the same way.
	res, err = workerClient(url, connect.WithProtoJSON()).Echo(context.Background(), echo("json"))
	if err != nil || res.Msg.Text != "json" {
		t.Errorf("json: %v %v", res, err)
	}
}

// Bodies bigger than a Reply piece (1 MiB) go both ways; one over the
// request cap (4 MiB) is refused before anything is sent to the browser.
func TestWorkerLargeBodies(t *testing.T) {
	_, url := hubtest.Start(t)
	w := hubtest.AttachWorker(t, url, "b1", "Chrome", hubtest.WorkerTestServices, hubtest.NewWorkerTest().Handler())
	c := workerClient(url)
	data := bytes.Repeat([]byte("0123456789abcdef"), 3<<20/16+7)
	res, err := c.Echo(context.Background(), connect.NewRequest(&workertestv1.EchoRequest{Data: data}))
	if err != nil || !bytes.Equal(res.Msg.Data, data) {
		t.Fatalf("3 MiB echo: %d bytes, %v", len(res.Msg.GetData()), err)
	}
	_, err = c.Echo(context.Background(), connect.NewRequest(&workertestv1.EchoRequest{Data: make([]byte, hub.MaxWorkerRequestBytes)}))
	wantCode(t, err, connect.CodeResourceExhausted, "the most a worker-service call takes")
	if n := len(w.Calls()); n != 1 {
		t.Errorf("%d calls reached the browser, want 1", n)
	}
}

func TestWorkerStream(t *testing.T) {
	_, url := hubtest.Start(t)
	hubtest.AttachWorker(t, url, "b1", "Chrome", hubtest.WorkerTestServices, hubtest.NewWorkerTest().Handler())
	st, err := workerClient(url).Count(context.Background(), connect.NewRequest(&workertestv1.CountRequest{To: 5, IntervalMs: 1}))
	if err != nil {
		t.Fatal(err)
	}
	var got []int32
	for st.Receive() {
		got = append(got, st.Msg().Number)
	}
	if err := st.Err(); err != nil || len(got) != 5 || got[4] != 5 {
		t.Errorf("got %v, %v", got, err)
	}
}

// A service the browser did not announce is unimplemented at once, with
// no rpc_call sent; an extension that announces nothing is told to update.
func TestWorkerNotAnnounced(t *testing.T) {
	_, url := hubtest.Start(t)
	w := hubtest.AttachWorker(t, url, "b1", "Chrome", []string{"other.v1.OtherService"}, hubtest.NewWorkerTest().Handler())
	_, err := workerClient(url).Echo(context.Background(), echo("x"))
	wantCode(t, err, connect.CodeUnimplemented, "does not serve san.remote.workertest.v1.WorkerTestService (it serves other.v1.OtherService)")
	if len(w.Calls()) != 0 {
		t.Errorf("calls: %v", w.Calls())
	}

	_, url2 := hubtest.Start(t)
	hubtest.Attach(t, url2, "old", "Chrome", nil)
	_, err = workerClient(url2).Echo(context.Background(), echo("x"))
	wantCode(t, err, connect.CodeUnimplemented, "announces no worker services")
	wantCode(t, err, connect.CodeUnimplemented, "Reload in chrome://extensions")
}

func TestWorkerPickBrowser(t *testing.T) {
	h, url := hubtest.Start(t)
	h.AttachWait = 0
	_, err := workerClient(url).Echo(context.Background(), echo("x"))
	wantCode(t, err, connect.CodeUnavailable, "no browser is attached")

	chrome := hubtest.AttachWorker(t, url, "b1", "Chrome", hubtest.WorkerTestServices, hubtest.NewWorkerTest().Handler())
	edge := hubtest.AttachWorker(t, url, "b2", "Edge", hubtest.WorkerTestServices, hubtest.NewWorkerTest().Handler())
	c := workerClient(url)
	_, err = c.Echo(context.Background(), echo("x"))
	wantCode(t, err, connect.CodeFailedPrecondition, "several browsers are attached")
	wantCode(t, err, connect.CodeFailedPrecondition, "Chrome (b1), Edge (b2)")
	wantCode(t, err, connect.CodeFailedPrecondition, hub.BrowserHeader)

	res, err := c.Echo(context.Background(), echo("x", hub.BrowserHeader, "edge"))
	if err != nil || res.Msg.Browser != "edge" || len(edge.Calls()) != 1 || len(chrome.Calls()) != 0 {
		t.Errorf("by name: %v %v; edge %v chrome %v", res, err, edge.Calls(), chrome.Calls())
	}
	if _, err := c.Echo(context.Background(), echo("x", hub.BrowserHeader, "b1")); err != nil || len(chrome.Calls()) != 1 {
		t.Errorf("by id: %v", err)
	}
	_, err = c.Echo(context.Background(), echo("x", hub.BrowserHeader, "firefox"))
	wantCode(t, err, connect.CodeNotFound, `no attached browser is called "firefox"`)
}

func TestWorkerTab(t *testing.T) {
	_, url := hubtest.Start(t)
	w := hubtest.AttachWorker(t, url, "b1", "Chrome", hubtest.WorkerTestServices, hubtest.NewWorkerTest().Handler())
	c := workerClient(url)
	for _, bad := range []string{"abc", "0", "-3", "1.5"} {
		_, err := c.Echo(context.Background(), echo("x", hub.TabHeader, bad))
		wantCode(t, err, connect.CodeInvalidArgument, "San-Remote-Tab must be a positive tab id")
	}
	if len(w.Calls()) != 0 {
		t.Errorf("a bad tab reached the browser: %v", w.Calls())
	}
	_, err := c.NeedTab(context.Background(), connect.NewRequest(&workertestv1.NeedTabRequest{}))
	wantCode(t, err, connect.CodeInvalidArgument, "needs a tab")
	req := connect.NewRequest(&workertestv1.NeedTabRequest{})
	req.Header().Set(hub.TabHeader, "9")
	if res, err := c.NeedTab(context.Background(), req); err != nil || res.Msg.Tab != 9 {
		t.Errorf("tab 9: %v %v", res, err)
	}
}

// The caller cancelling ends the worker's method: the hub sends an
// rpc_cancel down Attach.
func TestWorkerCancel(t *testing.T) {
	_, url := hubtest.Start(t)
	svc := hubtest.NewWorkerTest()
	w := hubtest.AttachWorker(t, url, "b1", "Chrome", hubtest.WorkerTestServices, svc.Handler())
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		eventually(t, "the hang to start", func() bool { return svc.State("c1") == "running" })
		cancel()
	}()
	_, err := workerClient(url).Hang(ctx, connect.NewRequest(&workertestv1.HangRequest{Id: "c1"}))
	if connect.CodeOf(err) != connect.CodeCanceled {
		t.Fatalf("err = %v", err)
	}
	eventually(t, "the rpc_cancel", func() bool {
		cs := w.Cancels()
		return len(cs) == 1 && strings.HasSuffix(cs[0], ": the caller went away")
	})
	eventually(t, "the method to end", func() bool { return svc.State("c1") == "cancelled" })
}

// A deadline reaches the worker as Connect-Timeout-Ms, and the hub cancels
// the call too.
func TestWorkerDeadline(t *testing.T) {
	_, url := hubtest.Start(t)
	svc := hubtest.NewWorkerTest()
	hubtest.AttachWorker(t, url, "b1", "Chrome", hubtest.WorkerTestServices, svc.Handler())
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := workerClient(url).Hang(ctx, connect.NewRequest(&workertestv1.HangRequest{Id: "d1"}))
	if connect.CodeOf(err) != connect.CodeDeadlineExceeded || time.Since(start) > 3*time.Second {
		t.Fatalf("err = %v after %s", err, time.Since(start))
	}
	eventually(t, "the method to end", func() bool { return svc.State("d1") == "cancelled" })
}

// A browser that never answers: the hub's own deadline (Connect-Timeout-Ms
// plus its grace) ends the call and cancels it in the browser.
func TestWorkerHubDeadline(t *testing.T) {
	h, url := hubtest.Start(t)
	h.SetGrace(0)
	w := hubtest.AttachWorker(t, url, "b1", "Chrome", hubtest.WorkerTestServices, nil)
	w.OnCall(func(string, *v1.RpcCall) {}) // never answers
	body := []byte(`{"text":"x"}`)
	req, _ := http.NewRequest(http.MethodPost, url+"/"+workertestv1connect.WorkerTestServiceName+"/Echo", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	req.Header.Set("Connect-Timeout-Ms", "150")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusGatewayTimeout || !strings.Contains(string(out), "deadline_exceeded") {
		t.Errorf("%d %s", res.StatusCode, out)
	}
	eventually(t, "the rpc_cancel", func() bool {
		cs := w.Cancels()
		return len(cs) == 1 && strings.HasSuffix(cs[0], ": deadline exceeded")
	})
}

// The browser going away mid-stream ends the stream with unavailable, after
// the messages that came.
func TestWorkerDetachMidStream(t *testing.T) {
	_, url := hubtest.Start(t)
	w := hubtest.AttachWorker(t, url, "b1", "Chrome", hubtest.WorkerTestServices, hubtest.NewWorkerTest().Handler())
	st, err := workerClient(url).Count(context.Background(), connect.NewRequest(&workertestv1.CountRequest{To: 100000, IntervalMs: 5}))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for st.Receive() {
		if n++; n == 3 {
			w.Detach()
		}
	}
	wantCode(t, st.Err(), connect.CodeUnavailable, "went away")
	if n < 3 {
		t.Errorf("%d messages", n)
	}
}

// A unary response is held until complete, so a browser that goes away
// after part of it still gives a clean unavailable.
func TestWorkerDetachMidUnary(t *testing.T) {
	_, url := hubtest.Start(t)
	w := hubtest.AttachWorker(t, url, "b1", "Chrome", hubtest.WorkerTestServices, nil)
	w.OnCall(func(id string, _ *v1.RpcCall) {
		w.Reply(id, 1, &v1.RpcReply{Part: &v1.RpcReply_Head{Head: &v1.RpcHead{Status: 200, Headers: []*v1.Header{{Name: "Content-Type", Value: "application/proto"}}}}})
		w.Reply(id, 2, &v1.RpcReply{Part: &v1.RpcReply_Data{Data: []byte{0x0a}}})
		w.Detach()
	})
	_, err := workerClient(url).Echo(context.Background(), echo("x"))
	wantCode(t, err, connect.CodeUnavailable, "went away")
}

// The extension's error part ends a call with its code and message.
func TestWorkerErrorPiece(t *testing.T) {
	_, url := hubtest.Start(t)
	w := hubtest.AttachWorker(t, url, "b1", "Chrome", hubtest.WorkerTestServices, nil)
	w.OnCall(func(id string, _ *v1.RpcCall) {
		w.Reply(id, 1, &v1.RpcReply{Part: &v1.RpcReply_Error{Error: &v1.RpcError{Code: "permission_denied", Message: "not for the hub"}}})
	})
	_, err := workerClient(url).Echo(context.Background(), echo("x"))
	wantCode(t, err, connect.CodePermissionDenied, "not for the hub")
	st, err := workerClient(url).Count(context.Background(), connect.NewRequest(&workertestv1.CountRequest{To: 2}))
	if err == nil {
		for st.Receive() {
		}
		err = st.Err()
	}
	wantCode(t, err, connect.CodePermissionDenied, "not for the hub")
}

// Replies out of order end the call (internal) and cancel it in the
// browser; replies to a call that is over are refused.
func TestWorkerBadReplies(t *testing.T) {
	_, url := hubtest.Start(t)
	w := hubtest.AttachWorker(t, url, "b1", "Chrome", hubtest.WorkerTestServices, nil)
	refused := make(chan error, 1)
	w.OnCall(func(id string, _ *v1.RpcCall) {
		refused <- w.Reply(id, 2, &v1.RpcReply{Part: &v1.RpcReply_Head{Head: &v1.RpcHead{Status: 200}}})
	})
	_, err := workerClient(url).Echo(context.Background(), echo("x"))
	wantCode(t, err, connect.CodeInternal, "came out of order: expected 1")
	wantCode(t, <-refused, connect.CodeInvalidArgument, "out of order")
	eventually(t, "the rpc_cancel", func() bool { return len(w.Cancels()) == 1 })

	// Data before the head.
	w.OnCall(func(id string, _ *v1.RpcCall) {
		w.Reply(id, 1, &v1.RpcReply{Part: &v1.RpcReply_Data{Data: []byte("x")}})
	})
	_, err = workerClient(url).Echo(context.Background(), echo("x"))
	wantCode(t, err, connect.CodeInternal, "response data before its head")

	// A piece over the 1 MiB limit.
	w.OnCall(func(id string, _ *v1.RpcCall) {
		w.Reply(id, 1, &v1.RpcReply{Part: &v1.RpcReply_Head{Head: &v1.RpcHead{Status: 200}}})
		refused <- w.Reply(id, 2, &v1.RpcReply{Part: &v1.RpcReply_Data{Data: make([]byte, hub.MaxWorkerChunkBytes+1)}})
	})
	_, err = workerClient(url).Echo(context.Background(), echo("x"))
	wantCode(t, err, connect.CodeInternal, "over the 1048576 byte limit")
	wantCode(t, <-refused, connect.CodeInvalidArgument, "over the 1048576 byte limit")

	// A stale reply, after the call ended.
	ids := make(chan string, 1)
	w.OnCall(func(id string, _ *v1.RpcCall) {
		w.Reply(id, 1, &v1.RpcReply{Part: &v1.RpcReply_Error{Error: &v1.RpcError{Code: "aborted", Message: "no"}}})
		ids <- id
	})
	workerClient(url).Echo(context.Background(), echo("x"))
	id := <-ids
	eventually(t, "the stale reply to be refused", func() bool {
		return connect.CodeOf(w.Reply(id, 2, &v1.RpcReply{Part: &v1.RpcReply_End{End: &v1.RpcEnd{}}})) == connect.CodeNotFound
	})
	// A classic result for a worker call, and the other way round.
	hubtest.Attach(t, url, "b2", "Edge", nil)
	w.OnCall(func(id string, _ *v1.RpcCall) {
		_, err := hubtest.BrowserClient(url).Reply(context.Background(), connect.NewRequest(&v1.ReplyRequest{CommandId: id, Result: &v1.ReplyRequest_Error{Error: "x"}}))
		refused <- err
		w.Reply(id, 1, &v1.RpcReply{Part: &v1.RpcReply_Error{Error: &v1.RpcError{Code: "aborted", Message: "done"}}})
	})
	workerClient(url).Echo(context.Background(), echo("x", hub.BrowserHeader, "Chrome"))
	wantCode(t, <-refused, connect.CodeInvalidArgument, "answer it with rpc_reply")
}

// Many calls at once each get their own answer.
func TestWorkerConcurrent(t *testing.T) {
	_, url := hubtest.Start(t)
	hubtest.AttachWorker(t, url, "b1", "Chrome", hubtest.WorkerTestServices, hubtest.NewWorkerTest().Handler())
	c := workerClient(url)
	var wg sync.WaitGroup
	var failed atomic.Int32
	for i := range 60 {
		wg.Go(func() {
			text := strings.Repeat("x", i)
			res, err := c.Echo(context.Background(), echo(text, hub.TabHeader, string(rune('1'+i%9))))
			if err != nil || res.Msg.Text != text || res.Msg.Tab != int32(1+i%9) {
				failed.Add(1)
				t.Errorf("call %d: %v %v", i, res, err)
			}
		})
	}
	wg.Wait()
	if failed.Load() > 0 {
		t.Errorf("%d calls failed", failed.Load())
	}
}

// A caller that does not read holds the browser back: the hub queues a few
// pieces, then each Reply waits, and when the caller goes the waiting Reply
// fails, which stops the extension.
func TestWorkerSlowReader(t *testing.T) {
	_, url := hubtest.Start(t)
	w := hubtest.AttachWorker(t, url, "b1", "Chrome", hubtest.WorkerTestServices, nil)
	var taken atomic.Int32
	stopped := make(chan error, 1)
	w.OnCall(func(id string, _ *v1.RpcCall) {
		if err := w.Reply(id, 1, &v1.RpcReply{Part: &v1.RpcReply_Head{Head: &v1.RpcHead{Status: 200, Headers: []*v1.Header{{Name: "Content-Type", Value: "application/connect+proto"}}}}}); err != nil {
			stopped <- err
			return
		}
		piece := make([]byte, hub.MaxWorkerChunkBytes)
		for seq := uint32(2); seq < 500; seq++ {
			if err := w.Reply(id, seq, &v1.RpcReply{Part: &v1.RpcReply_Data{Data: piece}}); err != nil {
				stopped <- err
				return
			}
			taken.Add(1)
		}
		stopped <- nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, url+"/"+workertestv1connect.WorkerTestServiceName+"/Count", bytes.NewReader([]byte{0, 0, 0, 0, 0}))
	req.Header.Set("Content-Type", "application/connect+proto")
	req.Header.Set("Connect-Protocol-Version", "1")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	time.Sleep(time.Second) // read nothing
	n := taken.Load()
	if n >= 200 {
		t.Errorf("the hub took %d MiB from the browser for a caller that read nothing", n)
	}
	time.Sleep(200 * time.Millisecond)
	if again := taken.Load(); again > n+1 {
		t.Errorf("still taking: %d, then %d", n, again)
	}
	cancel()
	select {
	case err := <-stopped:
		if err == nil {
			t.Error("the browser sent everything")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the waiting Reply did not end when the caller went away")
	}
}

// The hub's own services win over worker services of the same name, and
// ListBrowsers shows what each browser serves.
func TestWorkerListAndOwnServices(t *testing.T) {
	_, url := hubtest.Start(t)
	hubtest.AttachWorker(t, url, "b1", "Chrome", []string{"san.remote.v1.RemoteService", "a.v1.AService", "a.v1.AService", hubtest.WorkerTestServices[0]}, hubtest.NewWorkerTest().Handler())
	bs, err := hub.NewClient(url).ListBrowsers(context.Background(), connect.NewRequest(&v1.ListBrowsersRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(bs.Msg.Browsers[0].Services, ","); got != "a.v1.AService,"+hubtest.WorkerTestServices[0] {
		t.Errorf("services: %s", got)
	}
}

// Paths that are not a Connect method, other methods, and gRPC.
func TestWorkerOddRequests(t *testing.T) {
	_, url := hubtest.Start(t)
	hubtest.AttachWorker(t, url, "b1", "Chrome", hubtest.WorkerTestServices, hubtest.NewWorkerTest().Handler())
	for path, want := range map[string]int{"/": 404, "/favicon.ico": 404, "/a/b/c": 404, "/nopackage/Method": http.StatusNotImplemented} {
		res, err := http.Post(url+path, "application/json", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("%s: %d, want %d", path, res.StatusCode, want)
		}
	}
	res, err := http.Get(url + "/" + workertestv1connect.WorkerTestServiceName + "/Echo")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", res.StatusCode)
	}
	_, err = workerClient(url, connect.WithGRPC()).Echo(context.Background(), echo("x"))
	if err == nil {
		t.Error("a gRPC call went through")
	}
}

// San Remote mounted under a prefix on an app's own mux (the user,
// 2026-12-03: "a"): the extension attaches and Go calls worker services at
// the prefix, the app's other route is untouched, and Guard covers only the
// prefix.
func TestWorkerPrefixMount(t *testing.T) {
	h := hub.New(nil)
	app := http.NewServeMux()
	app.HandleFunc("/app/hello", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "hello from the app") })
	app.Handle("/san_remote/", http.StripPrefix("/san_remote", h.Handler()))
	srv := httptest.NewServer(app)
	t.Cleanup(func() {
		h.Close()
		srv.Close()
	})
	base := srv.URL + "/san_remote"
	w := hubtest.AttachWorker(t, base, "b1", "Chrome", hubtest.WorkerTestServices, hubtest.NewWorkerTest().Handler())

	res, err := workerClient(base).Echo(context.Background(), echo("prefixed", hub.TabHeader, "5"))
	if err != nil || res.Msg.Text != "prefixed" || res.Msg.Tab != 5 {
		t.Fatalf("echo: %v %v", res, err)
	}
	if got := w.Calls(); len(got) != 1 || got[0] != "/"+workertestv1connect.WorkerTestServiceName+"/Echo" {
		t.Errorf("the browser got %v, want the path without the prefix", got)
	}
	if _, err := hub.NewClient(base).ListBrowsers(context.Background(), connect.NewRequest(&v1.ListBrowsersRequest{})); err != nil {
		t.Errorf("ListBrowsers: %v", err)
	}
	if _, err := hub.NewClient(srv.URL).ListBrowsers(context.Background(), connect.NewRequest(&v1.ListBrowsersRequest{})); err == nil {
		t.Error("the hub answered outside its prefix")
	}

	do := func(method, path, host, origin string) (int, string) {
		r := httptest.NewRequest(method, path, strings.NewReader("{}"))
		r.Host = host
		r.Header.Set("Content-Type", "application/json")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, r)
		return rec.Code, rec.Body.String()
	}
	list := "/san_remote/san.remote.v1.RemoteService/ListBrowsers"
	echoPath := "/san_remote/" + workertestv1connect.WorkerTestServiceName + "/Echo"
	attach := "/san_remote/san.remote.v1.BrowserService/Reply"
	ext := "chrome-extension://" + hub.ExtensionID
	for _, c := range []struct {
		name, method, path, host, origin string
		want                             int
	}{
		{"app route", "GET", "/app/hello", "127.0.0.1:1", "", 200},
		{"app route from a web page on another host", "GET", "/app/hello", "evil.example", "https://evil.example", 200},
		{"hub", "POST", list, "127.0.0.1:1", "", 200},
		{"hub, dns rebinding", "POST", list, "evil.example:1", "", 403},
		{"hub, web page", "POST", list, "127.0.0.1:1", "https://evil.example", 403},
		{"worker service, web page", "POST", echoPath, "127.0.0.1:1", "http://127.0.0.1:5173", 403},
		{"worker service, dns rebinding", "POST", echoPath, "evil.example:1", "", 403},
		{"attach side, no extension origin", "POST", attach, "127.0.0.1:1", "", 403},
		{"attach side, extension", "POST", attach, "127.0.0.1:1", ext, 404}, // passes Guard; no such command
	} {
		if got, body := do(c.method, c.path, c.host, c.origin); got != c.want {
			t.Errorf("%s: %d %q, want %d", c.name, got, body, c.want)
		}
	}
}
