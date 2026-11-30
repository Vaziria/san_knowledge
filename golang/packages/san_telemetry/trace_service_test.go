package san_telemetry

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

var (
	browserTraceID = mustHex("0af7651916cd43dd8448eb211c80319c")
	browserSpanID  = mustHex("b7ad6b7169203331")
)

func mustHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

// browserRequest is what the TypeScript exporter sends: one "click" span from
// a service called "browser".
func browserRequest(traceID, spanID []byte) *coltracepb.ExportTraceServiceRequest {
	return &coltracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{
		Resource: &resourcepb.Resource{Attributes: []*commonpb.KeyValue{{
			Key:   "service.name",
			Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "browser"}},
		}}},
		ScopeSpans: []*tracepb.ScopeSpans{{
			Scope: &commonpb.InstrumentationScope{Name: "ui"},
			Spans: []*tracepb.Span{{
				TraceId:           traceID,
				SpanId:            spanID,
				Name:              "click",
				Kind:              tracepb.Span_SPAN_KIND_INTERNAL,
				StartTimeUnixNano: 1_795_000_000_000_000_000,
				EndTimeUnixNano:   1_795_000_000_100_000_000,
			}},
		}},
	}}}
}

// syncBuffer is a bytes.Buffer safe for the handler's concurrent writes.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func exportClient(srv *httptest.Server, opts ...connect.ClientOption) *connect.Client[coltracepb.ExportTraceServiceRequest, coltracepb.ExportTraceServiceResponse] {
	return connect.NewClient[coltracepb.ExportTraceServiceRequest, coltracepb.ExportTraceServiceResponse](
		srv.Client(), srv.URL+TraceServiceExportProcedure, opts...)
}

func TestTraceServiceProtocols(t *testing.T) {
	for _, tc := range []struct {
		name  string
		http2 bool
		opts  []connect.ClientOption
	}{
		{"connect binary", false, nil},
		{"connect json", false, []connect.ClientOption{connect.WithProtoJSON()}}, // connect-web's default
		{"grpc-web", false, []connect.ClientOption{connect.WithGRPCWeb()}},
		{"grpc", true, []connect.ClientOption{connect.WithGRPC()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf syncBuffer
			mux := http.NewServeMux()
			mux.Handle(NewTraceServiceHandler(&buf))
			srv := httptest.NewUnstartedServer(mux)
			if tc.http2 {
				srv.EnableHTTP2 = true
				srv.StartTLS()
			} else {
				srv.Start()
			}
			defer srv.Close()

			_, err := exportClient(srv, tc.opts...).CallUnary(context.Background(),
				connect.NewRequest(browserRequest(browserTraceID, browserSpanID)))
			if err != nil {
				t.Fatal(err)
			}

			got := buf.String()
			if strings.Count(got, "\n") != 1 {
				t.Fatalf("want one line, got %q", got)
			}
			// Hex IDs in the file, whatever encoding came over the wire.
			for _, want := range []string{
				`"traceId":"0af7651916cd43dd8448eb211c80319c"`,
				`"spanId":"b7ad6b7169203331"`,
				`"stringValue":"browser"`,
				`"name":"click"`,
			} {
				if !strings.Contains(got, want) {
					t.Errorf("line lacks %s: %s", want, got)
				}
			}
		})
	}
}

func TestTraceServiceRefusesBadSpans(t *testing.T) {
	var buf syncBuffer
	mux := http.NewServeMux()
	mux.Handle(NewTraceServiceHandler(&buf))
	srv := httptest.NewServer(mux)
	defer srv.Close()

	_, err := exportClient(srv).CallUnary(context.Background(),
		connect.NewRequest(browserRequest([]byte{1, 2, 3}, browserSpanID))) // 3-byte trace ID
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("err = %v, want invalid_argument", err)
	}
	if buf.String() != "" {
		t.Fatalf("bad spans were written: %q", buf.String())
	}

	// An empty request is fine and writes nothing.
	if _, err := exportClient(srv).CallUnary(context.Background(),
		connect.NewRequest(&coltracepb.ExportTraceServiceRequest{})); err != nil {
		t.Fatalf("empty request: %v", err)
	}
	if buf.String() != "" {
		t.Fatalf("empty request wrote %q", buf.String())
	}
}

func TestTraceServiceReadLimit(t *testing.T) {
	var buf syncBuffer
	mux := http.NewServeMux()
	mux.Handle(NewTraceServiceHandler(&buf, connect.WithReadMaxBytes(64)))
	srv := httptest.NewServer(mux)
	defer srv.Close()

	_, err := exportClient(srv).CallUnary(context.Background(),
		connect.NewRequest(browserRequest(browserTraceID, browserSpanID)))
	if connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Fatalf("err = %v, want resource_exhausted", err)
	}
}

func TestTraceServiceOnlyExport(t *testing.T) {
	mux := http.NewServeMux()
	mux.Handle(NewTraceServiceHandler(&syncBuffer{}))
	srv := httptest.NewServer(mux)
	defer srv.Close()

	resp, err := http.Post(srv.URL+"/"+TraceServiceName+"/Other", "application/proto", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("other method: %s, want 404", resp.Status)
	}
}

func TestFileProviderTraceService(t *testing.T) {
	ctx := context.Background()
	p, err := NewFileProvider(ctx, FileConfig{Dir: t.TempDir(), ServiceName: "server", Sync: true})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle(p.TraceServiceHandler())
	srv := httptest.NewServer(mux)
	defer srv.Close()

	// The server's own span and the browser's land in the same files.
	_, s := p.Tracer("test").Start(ctx, "rpc")
	s.End()
	if _, err := exportClient(srv).CallUnary(ctx,
		connect.NewRequest(browserRequest(browserTraceID, browserSpanID))); err != nil {
		t.Fatal(err)
	}
	services := map[string]string{}
	for _, r := range readSpans(t, p) {
		services[r.name] = r.service
	}
	if services["rpc"] != "server" || services["click"] != "browser" {
		t.Fatalf("spans by name -> service: %v", services)
	}

	// Once the provider is shut down the files are closed: the frontend is
	// told to try later rather than losing spans silently.
	if err := p.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = exportClient(srv).CallUnary(ctx, connect.NewRequest(browserRequest(browserTraceID, browserSpanID)))
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeUnavailable {
		t.Fatalf("after Shutdown: %v, want unavailable", err)
	}
}
