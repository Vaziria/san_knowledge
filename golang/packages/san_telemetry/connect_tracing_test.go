package san_telemetry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

const sayProcedure = "/san_telemetry.test.v1.EchoService/Say"

// echoServer serves a Say RPC traced by the provider's interceptor. The
// handler does some work in a child span, as real handlers do.
func echoServer(t *testing.T, p *FileProvider) *httptest.Server {
	t.Helper()
	interceptor, err := p.ConnectInterceptor()
	if err != nil {
		t.Fatal(err)
	}
	say := func(ctx context.Context, req *connect.Request[wrapperspb.StringValue]) (*connect.Response[wrapperspb.StringValue], error) {
		_, work := p.Tracer("handler").Start(ctx, "load from db")
		work.End()
		return connect.NewResponse(wrapperspb.String(req.Msg.GetValue())), nil
	}
	mux := http.NewServeMux()
	mux.Handle(sayProcedure, connect.NewUnaryHandler(sayProcedure, say, connect.WithInterceptors(interceptor)))
	mux.Handle(p.TraceServiceHandler(connect.WithInterceptors(interceptor)))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func sayClient(srv *httptest.Server, opts ...connect.ClientOption) *connect.Client[wrapperspb.StringValue, wrapperspb.StringValue] {
	return connect.NewClient[wrapperspb.StringValue, wrapperspb.StringValue](srv.Client(), srv.URL+sayProcedure, opts...)
}

func spansByName(t *testing.T, p *FileProvider) map[string]recorded {
	t.Helper()
	m := map[string]recorded{}
	for _, r := range readSpans(t, p) {
		if _, dup := m[r.name]; dup {
			t.Fatalf("two spans named %q", r.name)
		}
		m[r.name] = r
	}
	return m
}

func newSyncProvider(t *testing.T) *FileProvider {
	t.Helper()
	p, err := NewFileProvider(context.Background(), FileConfig{Dir: t.TempDir(), ServiceName: "server", Sync: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Shutdown(context.Background()) })
	return p
}

func TestConnectInterceptorContinuesBrowserTrace(t *testing.T) {
	p := newSyncProvider(t)
	srv := echoServer(t, p)

	// What the browser's tracingInterceptor sends: its RPC span's context.
	req := connect.NewRequest(wrapperspb.String("hi"))
	req.Header().Set("traceparent", "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01")
	if _, err := sayClient(srv).CallUnary(context.Background(), req); err != nil {
		t.Fatal(err)
	}

	spans := spansByName(t, p)
	rpc, work := spans["san_telemetry.test.v1.EchoService/Say"], spans["load from db"]
	if rpc.traceID != "0af7651916cd43dd8448eb211c80319c" || rpc.parent != "b7ad6b7169203331" {
		t.Errorf("server span trace %s parent %s: want the browser's trace, as a child of its span", rpc.traceID, rpc.parent)
	}
	if rpc.kind != ptrace.SpanKindServer || rpc.service != "server" {
		t.Errorf("server span kind %v service %q", rpc.kind, rpc.service)
	}
	if rpc.attrs["rpc.method"] != "san_telemetry.test.v1.EchoService/Say" || rpc.attrs["rpc.response.status_code"] != "OK" {
		t.Errorf("server span attributes: %v", rpc.attrs)
	}
	if work.traceID != rpc.traceID || work.parent != rpc.spanID {
		t.Errorf("handler's span trace %s parent %s, want a child of the server span %s", work.traceID, work.parent, rpc.spanID)
	}
}

func TestConnectInterceptorNewTraceWithoutCaller(t *testing.T) {
	p := newSyncProvider(t)
	srv := echoServer(t, p)
	if _, err := sayClient(srv).CallUnary(context.Background(), connect.NewRequest(wrapperspb.String("hi"))); err != nil {
		t.Fatal(err)
	}
	if rpc := spansByName(t, p)["san_telemetry.test.v1.EchoService/Say"]; rpc.parent != "" {
		t.Errorf("server span without a traceparent has parent %s, want a new trace", rpc.parent)
	}
}

func TestConnectInterceptorGoClient(t *testing.T) {
	p := newSyncProvider(t)
	srv := echoServer(t, p)
	interceptor, err := p.ConnectInterceptor()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sayClient(srv, connect.WithInterceptors(interceptor)).CallUnary(
		context.Background(), connect.NewRequest(wrapperspb.String("hi"))); err != nil {
		t.Fatal(err)
	}

	var client, server recorded
	for _, r := range readSpans(t, p) {
		switch {
		case r.name == "san_telemetry.test.v1.EchoService/Say" && r.kind == ptrace.SpanKindClient:
			client = r
		case r.name == "san_telemetry.test.v1.EchoService/Say" && r.kind == ptrace.SpanKindServer:
			server = r
		}
	}
	if client.spanID == "" || server.traceID != client.traceID || server.parent != client.spanID {
		t.Fatalf("client span %+v, server span %+v: want the server span as the client span's child", client, server)
	}
}

func TestConnectInterceptorSkipsTraceService(t *testing.T) {
	p := newSyncProvider(t)
	srv := echoServer(t, p)
	_, err := exportClient(srv).CallUnary(context.Background(),
		connect.NewRequest(browserRequest(browserTraceID, browserSpanID)))
	if err != nil {
		t.Fatal(err)
	}
	spans := readSpans(t, p)
	if len(spans) != 1 || spans[0].name != "click" {
		t.Fatalf("spans = %+v, want only the browser's click, no span for the export", spans)
	}
}
