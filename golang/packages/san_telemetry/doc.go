// Package san_telemetry records OpenTelemetry traces to files, so a program
// can be traced with no collector running and the traces opened in Jaeger
// later.
//
// NewFileProvider returns a TracerProvider that writes its spans to ./traces
// as OTLP JSON, one export per line (the format of the collector's "file"
// exporter). When a file reaches its size threshold (MaxFileSize) a new one is
// started, and only the newest MaxFiles are kept. Spans are written in batches
// by default, or each as it ends with Sync.
//
//	p, err := san_telemetry.NewFileProvider(ctx, san_telemetry.FileConfig{ServiceName: "my_service"})
//	if err != nil {
//		return err
//	}
//	defer p.Shutdown(context.Background()) // writes what is left, closes the file
//	otel.SetTracerProvider(p)
//
// A frontend sends its spans to the same files through OTLP's TraceService,
// served over Connect (and gRPC, gRPC-Web). In the browser, the TypeScript
// package typescripts/san_telemetry sends them with the app's Connect
// transport, and its interceptor carries the trace into the server's RPCs:
//
//	mux.Handle(p.TraceServiceHandler())
//
// ConnectInterceptor traces the program's own Connect handlers and clients
// (with otelconnect). A handler's span continues the caller's trace, so a
// browser click, its RPC, the server's handling and the server's own spans are
// one trace:
//
//	interceptor, err := p.ConnectInterceptor()
//	mux.Handle(foov1connect.NewFooServiceHandler(svc, connect.WithInterceptors(interceptor)))
//
// examples/frontend runs both, with an example service the TypeScript example
// calls.
//
// To look at the traces, start Jaeger and Replay the files into it:
//
//	docker run --rm -p 16686:16686 -p 4318:4318 jaegertracing/jaeger
//	go run ./examples/replay "traces/*.json"
//
// then open http://localhost:16686.
package san_telemetry
