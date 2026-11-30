# san-telemetry

Browser side of the Go package `golang/packages/san_telemetry`. It sends a frontend's OpenTelemetry spans to the Go server over Connect, using OTLP's own `TraceService`. The server writes them next to its own spans, ready to replay into Jaeger.

- `startTelemetry`: sets up tracing for the app. Spans are sent in batches every second, and at once when the tab is hidden.
- `tracingInterceptor`: makes a span for every Connect call and sends it in the `traceparent` header, so the server can continue the trace.
- `ConnectSpanExporter`: the exporter on its own, for your own provider setup.

Built on OpenTelemetry JS 3.x (`@opentelemetry/sdk-trace`).

## Use in a frontend

Build this package once (`npm install`, `npm run build`), then add it to the app with `npm install ../san_telemetry`.

```ts
import { createConnectTransport } from "@connectrpc/connect-web";
import { startTelemetry, tracingInterceptor } from "san-telemetry";

const transport = createConnectTransport({
  baseUrl: "http://127.0.0.1:8090",
  interceptors: [tracingInterceptor()],
});
startTelemetry({ transport, serviceName: "my_frontend" });
```

On the Go server, `p` is its `san_telemetry.FileProvider`:

```go
mux.Handle(p.TraceServiceHandler()) // receives the frontend's spans

interceptor, err := p.ConnectInterceptor() // continues the frontend's traces
mux.Handle(foov1connect.NewFooServiceHandler(svc, connect.WithInterceptors(interceptor)))
```

With both in place, one trace goes from the click to the RPC, and on to the server's handling and its own spans. Both ends of the RPC have the same span name and attributes (`rpc.system.name`, `rpc.method`, `rpc.response.status_code`).

If the page is on another origin, allow the `traceparent` and `tracestate` headers in the server's CORS setup.

Because the package is linked from a folder, Vite can end up with two copies of the shared libraries. Add them to `resolve.dedupe` in `vite.config.ts`:

```ts
resolve: { dedupe: ["@connectrpc/connect", "@bufbuild/protobuf", "@opentelemetry/api"] }
```

## Try it

```sh
cd golang/packages/san_telemetry && go run ./examples/frontend   # the server, writes traces/
cd typescripts/san_telemetry && npm run example                   # a page load and a click that calls it
```

The example's `OrderService` is defined in `golang/packages/san_telemetry/examples/proto`. Running `buf generate` in that folder writes the Go code and this package's `examples/gen`.

## Scripts

- `npm run build`: compiles `src/` to `dist/`.
- `npm test`: runs the tests.
- `npm run generate`: regenerates `src/gen` from the OTLP protos in `proto/` (opentelemetry-proto v1.11.1, the version the Go module uses). It needs `buf`.
