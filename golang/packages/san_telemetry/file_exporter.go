package san_telemetry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

// errBadTraces marks spans that are not valid OTLP, e.g. a trace ID that is
// not 16 bytes. Only spans from outside (a frontend) can be bad.
var errBadTraces = errors.New("san_telemetry: invalid OTLP traces")

// lineWriter writes span batches to w as OTLP JSON, one batch per line and one
// Write call per line, so a RotatingWriter never splits a line. The SDK
// exporter and the trace service handler of one FileProvider share it.
type lineWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (lw *lineWriter) writeSpans(spans []*tracepb.ResourceSpans) error {
	if len(spans) == 0 {
		return nil
	}

	// 1. Spans -> OTLP protobuf bytes.
	raw, err := proto.Marshal(&coltracepb.ExportTraceServiceRequest{ResourceSpans: spans})
	if err != nil {
		return fmt.Errorf("%w: %v", errBadTraces, err)
	}

	// 2. Protobuf -> collector pdata -> OTLP JSON.
	// Going through pdata matters: plain protojson would write trace and span
	// IDs as base64, but OTLP JSON requires hex strings. pdata also refuses IDs
	// of the wrong length.
	var unmarshaler ptrace.ProtoUnmarshaler
	td, err := unmarshaler.UnmarshalTraces(raw)
	if err != nil {
		return fmt.Errorf("%w: %v", errBadTraces, err)
	}
	var marshaler ptrace.JSONMarshaler
	js, err := marshaler.MarshalTraces(td)
	if err != nil {
		return err
	}
	js = append(js, '\n') // JSON lines: one export per line

	// 3. One Write call per line.
	lw.mu.Lock()
	defer lw.mu.Unlock()
	_, err = lw.w.Write(js)
	return err
}

// fileClient implements otlptrace.Client. The otlptrace package converts SDK
// spans to OTLP protobuf for us; we only decide where the bytes go.
type fileClient struct {
	lw *lineWriter
}

func (c *fileClient) Start(context.Context) error { return nil }
func (c *fileClient) Stop(context.Context) error  { return nil }

func (c *fileClient) UploadTraces(ctx context.Context, spans []*tracepb.ResourceSpans) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.lw.writeSpans(spans)
}

// NewFileExporter returns a SpanExporter that writes spans to w as OTLP JSON,
// one export per line: the format the collector's "file" exporter writes, and
// the body of an OTLP/HTTP export request, which is what Replay sends. Each
// line is one Write call. Most programs want NewFileProvider, which sets this
// up with a RotatingWriter.
func NewFileExporter(ctx context.Context, w io.Writer) (*otlptrace.Exporter, error) {
	return newFileExporter(ctx, &lineWriter{w: w})
}

func newFileExporter(ctx context.Context, lw *lineWriter) (*otlptrace.Exporter, error) {
	return otlptrace.New(ctx, &fileClient{lw: lw})
}
