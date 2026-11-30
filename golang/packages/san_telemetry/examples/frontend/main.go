// Frontend runs the server side of a traced frontend:
//
//   - OTLP's TraceService over Connect, which the frontend sends its spans to;
//   - an OrderService the frontend calls, traced with the provider's Connect
//     interceptor, so the server's span continues the browser's trace.
//
// Both write into ./traces, so one trace holds the click, the RPC and the
// server's work. Send to it with the TypeScript example (typescripts/
// san_telemetry, `npm run example`) or a browser app using that package, then
// replay the files into Jaeger with the replay example.
//
//	go run ./examples/frontend
//	go run ./examples/frontend -addr 127.0.0.1:8090 -origin http://localhost:5173
//
// The OrderService code is generated from examples/proto with `buf generate`
// in examples/.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/wargasipil/san_telemetry"
	examplev1 "github.com/wargasipil/san_telemetry/examples/gen/san_telemetry/example/v1"
	"github.com/wargasipil/san_telemetry/examples/gen/san_telemetry/example/v1/examplev1connect"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8090", "address to listen on")
	origins := flag.String("origin", "http://localhost:5173,http://127.0.0.1:5173", "comma-separated origins allowed to call it (CORS)")
	dir := flag.String("dir", "traces", "folder for the trace files")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	p, err := san_telemetry.NewFileProvider(ctx, san_telemetry.FileConfig{
		Dir:         *dir,
		ServiceName: "san_telemetry_example_server",
	})
	if err != nil {
		log.Fatal(err)
	}
	interceptor, err := p.ConnectInterceptor()
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.Handle(p.TraceServiceHandler())
	mux.Handle(examplev1connect.NewOrderServiceHandler(
		&orderService{tracer: p.Tracer("examples/frontend")},
		connect.WithInterceptors(interceptor),
	))

	srv := &http.Server{
		Addr:              *addr,
		Handler:           withCORS(mux, strings.Split(*origins, ",")),
		ReadHeaderTimeout: 10 * time.Second,
		Protocols:         new(http.Protocols),
	}
	// HTTP/1 for browsers, cleartext HTTP/2 for gRPC clients (other OTel SDKs).
	srv.Protocols.SetHTTP1(true)
	srv.Protocols.SetUnencryptedHTTP2(true)

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdownCtx)
	}()

	log.Printf("listening on http://%s, writing traces to %s/", *addr, *dir)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	// Writes the server spans still waiting in a batch.
	if err := p.Shutdown(context.Background()); err != nil {
		log.Fatal(err)
	}
}

type orderService struct {
	tracer trace.Tracer
}

// ListOrders runs inside the interceptor's server span: spans started from ctx
// are its children.
func (s *orderService) ListOrders(ctx context.Context, req *connect.Request[examplev1.ListOrdersRequest]) (*connect.Response[examplev1.ListOrdersResponse], error) {
	_, span := s.tracer.Start(ctx, "SELECT orders")
	span.SetAttributes(
		attribute.String("db.query.text", "SELECT id, total FROM orders WHERE user_id = ?"),
		attribute.Int64("user.id", req.Msg.GetUserId()),
	)
	time.Sleep(20 * time.Millisecond) // the pretend query
	orders := make([]*examplev1.Order, 3)
	for i := range orders {
		orders[i] = &examplev1.Order{Id: fmt.Sprintf("ord-%d", i+1), Total: int64(i+1) * 125_000}
	}
	span.SetAttributes(attribute.Int("db.response.returned_rows", len(orders)))
	span.End()
	return connect.NewResponse(&examplev1.ListOrdersResponse{Orders: orders}), nil
}

// withCORS lets browser pages on the given origins call the Connect handlers.
// A real program puts the trace service behind the CORS setup its other
// Connect handlers already use.
func withCORS(next http.Handler, origins []string) http.Handler {
	allowed := map[string]bool{}
	for _, o := range origins {
		allowed[strings.TrimSpace(o)] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "" || !allowed[origin] {
			next.ServeHTTP(w, r)
			return
		}
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", origin)
		h.Add("Vary", "Origin")
		h.Set("Access-Control-Expose-Headers", "Grpc-Status, Grpc-Message, Grpc-Status-Details-Bin")
		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			h.Set("Access-Control-Allow-Methods", "POST, GET, OPTIONS")
			h.Set("Access-Control-Allow-Headers", "Content-Type, Connect-Protocol-Version, Connect-Timeout-Ms, "+
				"Grpc-Timeout, X-Grpc-Web, X-User-Agent, traceparent, tracestate")
			h.Set("Access-Control-Max-Age", "7200")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
