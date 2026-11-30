import assert from "node:assert/strict";
import { test } from "node:test";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import { context, SpanKind, SpanStatusCode, trace } from "@opentelemetry/api";
import { ExportResultCode, type ExportResult } from "@opentelemetry/core";
import { resourceFromAttributes } from "@opentelemetry/resources";
import { InMemorySpanExporter, SimpleSpanProcessor, TracerProvider } from "@opentelemetry/sdk-trace";
import { ConnectSpanExporter, TraceService } from "../src/index.js";
import type { ExportTraceServiceRequest } from "../src/gen/opentelemetry/proto/collector/trace/v1/trace_service_pb.js";
import { Span_SpanKind, Status_StatusCode } from "../src/gen/opentelemetry/proto/trace/v1/trace_pb.js";

const hex = (b: Uint8Array) => Buffer.from(b).toString("hex");

/** An in-memory TraceService, standing in for the Go server. */
function receiver(failWith?: ConnectError) {
  const got: ExportTraceServiceRequest[] = [];
  const transport = createRouterTransport(({ service }) => {
    service(TraceService, {
      export(req) {
        if (failWith) throw failWith;
        got.push(req);
        return {};
      },
    });
  });
  const spans = () =>
    got.flatMap((r) =>
      r.resourceSpans.flatMap((rs) => rs.scopeSpans.flatMap((ss) => ss.spans.map((s) => ({ rs, ss, s })))),
    );
  return { transport, spans };
}

test("sends spans as OTLP over Connect", async () => {
  const { transport, spans } = receiver();
  const provider = new TracerProvider({
    resource: resourceFromAttributes({ "service.name": "browser" }),
    spanProcessors: [new SimpleSpanProcessor({ exporter: new ConnectSpanExporter(transport) })],
  });
  const tracer = provider.getTracer("ui");
  const click = tracer.startSpan("click");
  const load = tracer.startSpan(
    "load orders",
    { kind: SpanKind.CLIENT, attributes: { "user.id": 42, "page": "/orders" } },
    trace.setSpan(context.active(), click),
  );
  load.setStatus({ code: SpanStatusCode.ERROR, message: "no rows" });
  load.end();
  click.end();
  await provider.forceFlush();

  const got = spans();
  assert.equal(got.length, 2);
  const l = got.find((x) => x.s.name === "load orders")!;
  const c = got.find((x) => x.s.name === "click")!;

  // IDs are the SDK's, so the Go side writes the same hex IDs.
  assert.equal(hex(l.s.traceId), click.spanContext().traceId);
  assert.equal(hex(c.s.spanId), click.spanContext().spanId);
  assert.equal(hex(l.s.parentSpanId), click.spanContext().spanId);
  assert.equal(l.s.kind, Span_SpanKind.CLIENT);
  assert.equal(l.s.status?.code, Status_StatusCode.ERROR);
  assert.equal(l.s.status?.message, "no rows");

  const attr = (k: string) => l.s.attributes.find((a) => a.key === k)?.value?.value;
  assert.deepEqual(attr("user.id"), { case: "intValue", value: 42n });
  assert.deepEqual(attr("page"), { case: "stringValue", value: "/orders" });
  const service = l.rs.resource?.attributes.find((a) => a.key === "service.name")?.value?.value;
  assert.deepEqual(service, { case: "stringValue", value: "browser" });
  assert.equal(l.ss.scope?.name, "ui");

  await provider.shutdown();
});

function finishedSpans() {
  const memory = new InMemorySpanExporter();
  const provider = new TracerProvider({ spanProcessors: [new SimpleSpanProcessor({ exporter: memory })] });
  provider.getTracer("t").startSpan("work").end();
  return memory.getFinishedSpans();
}

const exportOnce = (e: ConnectSpanExporter, spans = finishedSpans()) =>
  new Promise<ExportResult>((resolve) => e.export(spans, resolve));

test("reports a failed export with the Connect error", async () => {
  const { transport } = receiver(new ConnectError("trace files are closed", Code.Unavailable));
  const result = await exportOnce(new ConnectSpanExporter(transport));
  assert.equal(result.code, ExportResultCode.FAILED);
  assert.equal(ConnectError.from(result.error).code, Code.Unavailable);
});

test("shutdown waits for exports in flight, then refuses new ones", async () => {
  let release!: () => void;
  const gate = new Promise<void>((r) => (release = r));
  let received = 0;
  const transport = createRouterTransport(({ service }) => {
    service(TraceService, {
      async export() {
        await gate;
        received++;
        return {};
      },
    });
  });
  const exporter = new ConnectSpanExporter(transport);
  const first = exportOnce(exporter);
  const stopped = exporter.shutdown();
  release();
  await stopped;
  assert.equal(received, 1, "shutdown returned before the export in flight finished");
  assert.equal((await first).code, ExportResultCode.SUCCESS);
  assert.equal((await exportOnce(exporter)).code, ExportResultCode.FAILED);
});
