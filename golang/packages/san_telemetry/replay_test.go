package san_telemetry

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"go.opentelemetry.io/collector/pdata/ptrace"
)

// otlpServer accepts OTLP/HTTP JSON the way Jaeger's receiver does and counts
// the spans it gets.
type otlpServer struct {
	mu    sync.Mutex
	spans int
	names []string
	fail  bool
}

func (o *otlpServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/v1/traces" || r.Header.Get("Content-Type") != "application/json" {
		http.Error(w, "unexpected "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		return
	}
	if o.fail {
		http.Error(w, "storage full", http.StatusServiceUnavailable)
		return
	}
	body, _ := io.ReadAll(r.Body)
	var u ptrace.JSONUnmarshaler
	td, err := u.UnmarshalTraces(body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.spans += td.SpanCount()
	for i := 0; i < td.ResourceSpans().Len(); i++ {
		ss := td.ResourceSpans().At(i).ScopeSpans()
		for j := 0; j < ss.Len(); j++ {
			for k := 0; k < ss.At(j).Spans().Len(); k++ {
				o.names = append(o.names, ss.At(j).Spans().At(k).Name())
			}
		}
	}
	w.Write([]byte("{}"))
}

// recordTraces writes one span per name, each in its own file.
func recordTraces(t *testing.T, dir string, names ...string) {
	t.Helper()
	ctx := context.Background()
	p, err := NewFileProvider(ctx, FileConfig{Dir: dir, Sync: true, MaxFileSize: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		_, s := p.Tracer("test").Start(ctx, name)
		s.End()
	}
	if err := p.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestReplay(t *testing.T) {
	dir := t.TempDir()
	recordTraces(t, dir, "first", "second", "third")

	// A crash can leave the last line cut off: it is skipped, not sent.
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	last := files[len(files)-1]
	f, _ := os.OpenFile(last, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"resourceSpans":[{"resource":`)
	f.Close()

	srv := &otlpServer{}
	ts := httptest.NewServer(srv)
	defer ts.Close()

	report, err := Replay(context.Background(), ts.URL, filepath.Join(dir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if report.Files != 3 || report.Batches != 3 || report.Spans != 3 {
		t.Errorf("report = %+v, want 3 files, 3 batches, 3 spans", report)
	}
	if len(report.Skipped) != 1 || !strings.HasPrefix(report.Skipped[0], last+":") {
		t.Errorf("skipped = %q, want the cut-off line of %s", report.Skipped, last)
	}
	if got := strings.Join(srv.names, ","); got != "first,second,third" {
		t.Errorf("server got %q, want the spans in the order they were written", got)
	}
}

func TestReplayEndpointPath(t *testing.T) {
	for in, want := range map[string]string{
		"http://localhost:4318":            "http://localhost:4318/v1/traces",
		"http://localhost:4318/":           "http://localhost:4318/v1/traces",
		"http://localhost:4318/v1/traces":  "http://localhost:4318/v1/traces",
		"https://otel.example/custom/path": "https://otel.example/custom/path",
	} {
		got, err := tracesURL(in)
		if err != nil || got != want {
			t.Errorf("tracesURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := tracesURL("localhost:4318"); err == nil {
		t.Error("endpoint without a scheme was accepted")
	}
}

func TestReplayErrors(t *testing.T) {
	dir := t.TempDir()
	recordTraces(t, dir, "only")

	srv := &otlpServer{fail: true}
	ts := httptest.NewServer(srv)
	defer ts.Close()

	_, err := Replay(context.Background(), ts.URL, filepath.Join(dir, "*.json"))
	if err == nil || !strings.Contains(err.Error(), "503") {
		t.Errorf("failing endpoint: err = %v, want the 503", err)
	}
	if _, err := Replay(context.Background(), ts.URL, filepath.Join(dir, "none-*.json")); err == nil {
		t.Error("no matching files: no error")
	}
}
