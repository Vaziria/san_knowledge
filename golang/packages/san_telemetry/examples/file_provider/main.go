// File_provider traces a pretend request (an RPC that loads a user and then
// fails a database query) and writes the spans to ./traces as OTLP JSON lines.
// Send them to Jaeger afterwards with the replay example.
//
//	go run ./examples/file_provider
//	go run ./examples/file_provider -sync   # write each span as it ends
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"time"

	"github.com/wargasipil/san_telemetry"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
)

func main() {
	sync := flag.Bool("sync", false, "write each span as it ends instead of in batches")
	dir := flag.String("dir", "traces", "folder for the trace files")
	flag.Parse()

	ctx := context.Background()
	p, err := san_telemetry.NewFileProvider(ctx, san_telemetry.FileConfig{
		Dir:         *dir,
		ServiceName: "san_telemetry_example",
		MaxFileSize: 10 << 20, // start a new file after 10 MiB
		MaxFiles:    5,        // keep the newest 5
		Sync:        *sync,
	})
	if err != nil {
		log.Fatal(err)
	}
	otel.SetTracerProvider(p)

	handleRequest(ctx)

	// Shutdown writes the spans still waiting in a batch and closes the file.
	if err := p.Shutdown(ctx); err != nil {
		log.Fatal(err)
	}
	files, _ := p.Files()
	fmt.Println("trace files:")
	for _, f := range files {
		fmt.Println("  " + f)
	}
}

func handleRequest(ctx context.Context) {
	tr := otel.Tracer("examples/file_provider")

	ctx, span := tr.Start(ctx, "GET /orders")
	defer span.End()
	span.SetAttributes(attribute.String("http.request.method", "GET"), attribute.String("url.path", "/orders"))

	_, load := tr.Start(ctx, "load user")
	load.SetAttributes(attribute.Int("user.id", 42))
	time.Sleep(15 * time.Millisecond)
	load.End()

	_, query := tr.Start(ctx, "query orders")
	query.SetAttributes(attribute.String("db.query.text", "SELECT * FROM orders WHERE user_id = ?"))
	time.Sleep(30 * time.Millisecond)
	err := errors.New("connection reset")
	query.RecordError(err)
	query.SetStatus(codes.Error, err.Error())
	query.End()

	span.SetStatus(codes.Error, "orders unavailable")
}
