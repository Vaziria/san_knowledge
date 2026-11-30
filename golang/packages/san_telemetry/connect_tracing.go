package san_telemetry

import (
	"context"
	"strings"

	"connectrpc.com/connect"
	"connectrpc.com/otelconnect"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// ConnectInterceptor returns a Connect interceptor that traces RPCs into the
// provider's files. Add it to the program's Connect handlers, and to its
// Connect clients:
//
//	interceptor, err := p.ConnectInterceptor()
//	mux.Handle(foov1connect.NewFooServiceHandler(svc, connect.WithInterceptors(interceptor)))
//
// See NewConnectInterceptor for what it records.
func (p *FileProvider) ConnectInterceptor(opts ...otelconnect.Option) (*otelconnect.Interceptor, error) {
	return NewConnectInterceptor(p, opts...)
}

// NewConnectInterceptor returns an otelconnect interceptor that records a span
// per RPC with tp. A handler's span continues the trace in the caller's
// traceparent header (W3C trace context) as a child of the caller's span: the
// browser's RPC span from tracingInterceptor in typescripts/san_telemetry, or
// another Go program's client span. So Jaeger shows the click, the RPC and the
// server's work as one trace. Spans the handler starts from its ctx are
// children of the RPC span. A client's span sends its context the same way.
//
// Calls to the trace service are not traced (a frontend's exports would
// otherwise each leave a span), and no metrics are recorded. opts are applied
// after these defaults.
//
// Trusting the caller's trace context suits callers that are your own
// frontends and services. For a public server, build the interceptor with
// otelconnect.NewInterceptor without otelconnect.WithTrustRemote: the server
// span then starts a new trace with a link to the caller's span.
func NewConnectInterceptor(tp trace.TracerProvider, opts ...otelconnect.Option) (*otelconnect.Interceptor, error) {
	base := []otelconnect.Option{
		otelconnect.WithTracerProvider(tp),
		otelconnect.WithPropagator(propagation.NewCompositeTextMapPropagator(
			propagation.TraceContext{}, propagation.Baggage{})),
		otelconnect.WithTrustRemote(),
		otelconnect.WithoutMetrics(),
		otelconnect.WithFilter(func(_ context.Context, spec connect.Spec) bool {
			return !strings.HasPrefix(spec.Procedure, "/"+TraceServiceName+"/")
		}),
	}
	return otelconnect.NewInterceptor(append(base, opts...)...)
}
