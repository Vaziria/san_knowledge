package san_telemetry

import (
	"bufio"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
)

type recorded struct {
	service string
	traceID string
	spanID  string
	parent  string
	name    string
	kind    ptrace.SpanKind
	attrs   map[string]string
	errMsg  string
}

// readSpans parses every line of the provider's files the way a collector or
// Jaeger would.
func readSpans(t *testing.T, p *FileProvider) []recorded {
	t.Helper()
	files, err := p.Files()
	if err != nil {
		t.Fatal(err)
	}
	var out []recorded
	var u ptrace.JSONUnmarshaler
	for _, f := range files {
		fh, err := os.Open(f)
		if err != nil {
			t.Fatal(err)
		}
		sc := bufio.NewScanner(fh)
		sc.Buffer(nil, 64<<20)
		for sc.Scan() {
			td, err := u.UnmarshalTraces(sc.Bytes())
			if err != nil {
				t.Fatalf("%s: not OTLP JSON: %v", f, err)
			}
			for i := 0; i < td.ResourceSpans().Len(); i++ {
				rs := td.ResourceSpans().At(i)
				svc, _ := rs.Resource().Attributes().Get("service.name")
				for j := 0; j < rs.ScopeSpans().Len(); j++ {
					spans := rs.ScopeSpans().At(j).Spans()
					for k := 0; k < spans.Len(); k++ {
						s := spans.At(k)
						r := recorded{
							service: svc.Str(),
							traceID: s.TraceID().String(),
							spanID:  s.SpanID().String(),
							parent:  s.ParentSpanID().String(),
							name:    s.Name(),
							kind:    s.Kind(),
							attrs:   map[string]string{},
						}
						s.Attributes().Range(func(k string, v pcommon.Value) bool {
							r.attrs[k] = v.AsString()
							return true
						})
						if s.Status().Code() == ptrace.StatusCodeError {
							r.errMsg = s.Status().Message()
						}
						out = append(out, r)
					}
				}
			}
		}
		if err := sc.Err(); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		fh.Close()
	}
	return out
}

func TestFileProviderSync(t *testing.T) {
	ctx := context.Background()
	p, err := NewFileProvider(ctx, FileConfig{Dir: t.TempDir(), ServiceName: "svc", Sync: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Shutdown(ctx)

	tr := p.Tracer("test")
	c, parent := tr.Start(ctx, "rpc /svc.Foo/Bar")
	_, child := tr.Start(c, "db query")
	child.SetAttributes(attribute.String("db.statement", "select 1"))
	child.SetStatus(codes.Error, "no rows")
	child.End()
	parent.End()

	// Sync: on disk without waiting for a flush or Shutdown.
	got := readSpans(t, p)
	if len(got) != 2 {
		t.Fatalf("got %d spans, want 2", len(got))
	}
	byName := map[string]recorded{}
	for _, r := range got {
		byName[r.name] = r
	}
	db, rpc := byName["db query"], byName["rpc /svc.Foo/Bar"]

	if db.service != "svc" {
		t.Errorf("service.name = %q, want svc", db.service)
	}
	// IDs must round-trip as the same hex IDs the SDK gave the spans.
	if want := parent.SpanContext().TraceID().String(); db.traceID != want || rpc.traceID != want {
		t.Errorf("trace IDs %s / %s, want %s", db.traceID, rpc.traceID, want)
	}
	if db.parent != rpc.spanID || rpc.spanID != parent.SpanContext().SpanID().String() {
		t.Errorf("child's parent %s, parent span %s", db.parent, rpc.spanID)
	}
	if db.attrs["db.statement"] != "select 1" {
		t.Errorf("attributes = %v", db.attrs)
	}
	if db.errMsg != "no rows" {
		t.Errorf("error status message = %q", db.errMsg)
	}
}

func TestFileProviderBatchFlushes(t *testing.T) {
	ctx := context.Background()
	p, err := NewFileProvider(ctx, FileConfig{Dir: t.TempDir(), FlushInterval: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Shutdown(ctx)

	_, s := p.Tracer("test").Start(ctx, "work")
	s.End()

	deadline := time.Now().Add(3 * time.Second)
	for len(readSpans(t, p)) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("batch was not written within the flush interval")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestFileProviderShutdownWritesBatch(t *testing.T) {
	ctx := context.Background()
	p, err := NewFileProvider(ctx, FileConfig{Dir: t.TempDir(), FlushInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b", "c"} {
		_, s := p.Tracer("test").Start(ctx, name)
		s.End()
	}
	if n := len(readSpans(t, p)); n != 0 {
		t.Fatalf("%d spans written before the batch was due", n)
	}
	if err := p.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(readSpans(t, p)); n != 3 {
		t.Fatalf("after Shutdown: %d spans, want 3", n)
	}

	// After Shutdown spans are dropped, not an error.
	_, s := p.Tracer("test").Start(ctx, "late")
	s.End()
	if n := len(readSpans(t, p)); n != 3 {
		t.Fatalf("span after Shutdown was written: %d spans", n)
	}
}

func TestFileProviderServiceNameFromEnv(t *testing.T) {
	t.Setenv("OTEL_SERVICE_NAME", "from_env")
	ctx := context.Background()
	p, err := NewFileProvider(ctx, FileConfig{Dir: t.TempDir(), Sync: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Shutdown(ctx)
	_, s := p.Tracer("test").Start(ctx, "work")
	s.End()
	if got := readSpans(t, p); len(got) != 1 || got[0].service != "from_env" {
		t.Fatalf("spans = %+v, want service from_env", got)
	}

	// ServiceName in the config wins over the environment.
	q, err := NewFileProvider(ctx, FileConfig{Dir: t.TempDir(), Sync: true, ServiceName: "from_config"})
	if err != nil {
		t.Fatal(err)
	}
	defer q.Shutdown(ctx)
	_, s = q.Tracer("test").Start(ctx, "work")
	s.End()
	if got := readSpans(t, q); len(got) != 1 || got[0].service != "from_config" {
		t.Fatalf("spans = %+v, want service from_config", got)
	}
}

func TestFileProviderDefaultServiceName(t *testing.T) {
	t.Setenv("OTEL_SERVICE_NAME", "")
	ctx := context.Background()
	p, err := NewFileProvider(ctx, FileConfig{Dir: t.TempDir(), Sync: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Shutdown(ctx)
	_, s := p.Tracer("test").Start(ctx, "work")
	s.End()
	if got := readSpans(t, p); len(got) != 1 || !strings.HasPrefix(got[0].service, "unknown_service:") {
		t.Fatalf("spans = %+v, want unknown_service:<exe>", got)
	}
}
