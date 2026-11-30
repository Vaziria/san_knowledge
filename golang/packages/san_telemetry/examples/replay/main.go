// Replay sends recorded trace files to Jaeger (or any OTLP/HTTP endpoint).
// Start Jaeger first, e.g.
//
//	docker run --rm -p 16686:16686 -p 4318:4318 jaegertracing/jaeger
//
// then
//
//	go run ./examples/replay                          # traces/*.json to http://localhost:4318
//	go run ./examples/replay -endpoint http://host:4318 "traces/*.json"
//
// and open http://localhost:16686. Spans keep the times they were recorded at,
// so for older files widen the search's Lookback. Replaying a file twice stores
// its spans twice.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"

	"github.com/wargasipil/san_telemetry"
)

func main() {
	endpoint := flag.String("endpoint", "http://localhost:4318", "OTLP/HTTP endpoint")
	flag.Parse()
	patterns := flag.Args()
	if len(patterns) == 0 {
		patterns = []string{"traces/*.json"}
	}

	report, err := san_telemetry.Replay(context.Background(), *endpoint, patterns...)
	fmt.Printf("sent %d spans in %d batches from %d files\n", report.Spans, report.Batches, report.Files)
	for _, s := range report.Skipped {
		fmt.Println("skipped (not OTLP JSON):", s)
	}
	if err != nil {
		log.Fatal(err)
	}
}
