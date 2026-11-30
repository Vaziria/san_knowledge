package san_telemetry

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"

	"connectrpc.com/connect"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
)

// The OTLP trace service, as Connect and gRPC name it. A frontend sends its
// spans by calling TraceServiceExportProcedure.
const (
	TraceServiceName            = "opentelemetry.proto.collector.trace.v1.TraceService"
	TraceServiceExportProcedure = "/" + TraceServiceName + "/Export"
)

// DefaultMaxRequestBytes is the largest export request the trace service
// handler reads. Pass connect.WithReadMaxBytes to change it.
const DefaultMaxRequestBytes = 4 << 20 // 4 MiB

// NewTraceServiceHandler serves OTLP's TraceService over Connect, so a
// frontend can send its spans with a Connect client (the TypeScript package
// typescripts/san_telemetry does). A Connect handler also answers gRPC and
// gRPC-Web, so any OpenTelemetry SDK's OTLP gRPC exporter can send to it too,
// if the server speaks HTTP/2.
//
// Each request is written to w as one OTLP JSON line, the same format a
// FileProvider writes, so Replay sends the frontend's spans to Jaeger the same
// way. Like generated Connect code it returns the path to mount it at:
//
//	mux.Handle(san_telemetry.NewTraceServiceHandler(w))
//
// Requests larger than DefaultMaxRequestBytes are refused. opts are added
// after that limit, so connect.WithReadMaxBytes in opts replaces it. CORS is
// not handled here: put the handler behind the same CORS middleware as the
// program's other Connect handlers.
func NewTraceServiceHandler(w io.Writer, opts ...connect.HandlerOption) (string, http.Handler) {
	return newTraceServiceHandler(&lineWriter{w: w}, opts)
}

// TraceServiceHandler serves OTLP's TraceService like NewTraceServiceHandler,
// writing into the provider's own files, so the frontend's spans and the
// server's spans are replayed together and one trace can show both.
func (p *FileProvider) TraceServiceHandler(opts ...connect.HandlerOption) (string, http.Handler) {
	return newTraceServiceHandler(p.lw, opts)
}

func newTraceServiceHandler(lw *lineWriter, opts []connect.HandlerOption) (string, http.Handler) {
	export := func(_ context.Context, req *connect.Request[coltracepb.ExportTraceServiceRequest]) (*connect.Response[coltracepb.ExportTraceServiceResponse], error) {
		if err := lw.writeSpans(req.Msg.GetResourceSpans()); err != nil {
			switch {
			case errors.Is(err, errBadTraces):
				return nil, connect.NewError(connect.CodeInvalidArgument, err)
			case errors.Is(err, os.ErrClosed):
				return nil, connect.NewError(connect.CodeUnavailable, errors.New("san_telemetry: trace files are closed"))
			default:
				return nil, connect.NewError(connect.CodeInternal, err)
			}
		}
		return connect.NewResponse(&coltracepb.ExportTraceServiceResponse{}), nil
	}

	method := coltracepb.File_opentelemetry_proto_collector_trace_v1_trace_service_proto.
		Services().ByName("TraceService").Methods().ByName("Export")
	all := append([]connect.HandlerOption{
		connect.WithSchema(method),
		connect.WithReadMaxBytes(DefaultMaxRequestBytes),
	}, opts...)
	h := connect.NewUnaryHandler(TraceServiceExportProcedure, export, all...)

	return "/" + TraceServiceName + "/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != TraceServiceExportProcedure {
			http.NotFound(w, r)
			return
		}
		h.ServeHTTP(w, r)
	})
}
