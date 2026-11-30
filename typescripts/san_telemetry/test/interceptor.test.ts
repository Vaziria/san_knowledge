import assert from "node:assert/strict";
import { beforeEach, test } from "node:test";
import { Code, ConnectError, createClient, createRouterTransport } from "@connectrpc/connect";
import { context, propagation, SpanKind, SpanStatusCode, trace } from "@opentelemetry/api";
import { W3CTraceContextPropagator } from "@opentelemetry/core";
import { InMemorySpanExporter, SimpleSpanProcessor, StackContextManager, TracerProvider } from "@opentelemetry/sdk-trace";
import { TraceService, tracingInterceptor } from "../src/index.js";
import { EchoService } from "./gen/san_telemetry/test/v1/echo_pb.js";

// Browser setup: StackContextManager, as startTelemetry registers it.
context.setGlobalContextManager(new StackContextManager().enable());
propagation.setGlobalPropagator(new W3CTraceContextPropagator());

const memory = new InMemorySpanExporter();
const provider = new TracerProvider({ spanProcessors: [new SimpleSpanProcessor({ exporter: memory })] });
const tracer = provider.getTracer("test");
beforeEach(() => memory.reset());

const exportHeaders: (string | null)[] = [];
const transport = createRouterTransport(
  ({ service }) => {
    service(EchoService, {
      say(req, ctx) {
        if (req.text === "fail") throw new ConnectError("no such text", Code.NotFound);
        return { text: req.text, traceparent: ctx.requestHeader.get("traceparent") ?? "" };
      },
      async *count(req, ctx) {
        for (const c of req.text) yield { text: c, traceparent: ctx.requestHeader.get("traceparent") ?? "" };
      },
    });
    service(TraceService, {
      export(_req, ctx) {
        exportHeaders.push(ctx.requestHeader.get("traceparent"));
        return {};
      },
    });
  },
  { transport: { interceptors: [tracingInterceptor({ tracer })] } },
);
const echo = createClient(EchoService, transport);

test("makes a client span per RPC and sends its traceparent", async () => {
  const res = await echo.say({ text: "hi" });

  const [span] = memory.getFinishedSpans();
  assert.equal(memory.getFinishedSpans().length, 1);
  assert.equal(span.name, "san_telemetry.test.v1.EchoService/Say");
  assert.equal(span.kind, SpanKind.CLIENT);
  // The same name and attributes as otelconnect's span on the Go side.
  assert.deepEqual(span.attributes, {
    "rpc.system.name": "connectrpc",
    "rpc.method": "san_telemetry.test.v1.EchoService/Say",
    "rpc.response.status_code": "OK",
  });
  const { traceId, spanId } = span.spanContext();
  assert.equal(res.traceparent, `00-${traceId}-${spanId}-01`);
});

test("the RPC span is a child of the span active when it is called", async () => {
  const page = tracer.startSpan("click");
  await context.with(trace.setSpan(context.active(), page), () => echo.say({ text: "hi" }));
  page.end();

  const rpc = memory.getFinishedSpans().find((s) => s.name.endsWith("/Say"))!;
  assert.equal(rpc.spanContext().traceId, page.spanContext().traceId);
  assert.equal(rpc.parentSpanContext?.spanId, page.spanContext().spanId);
});

test("marks a failed RPC with its Connect code", async () => {
  await assert.rejects(echo.say({ text: "fail" }), (err) => ConnectError.from(err).code === Code.NotFound);

  const [span] = memory.getFinishedSpans();
  assert.equal(span.status.code, SpanStatusCode.ERROR);
  assert.equal(span.status.message, "no such text");
  assert.equal(span.attributes["rpc.response.status_code"], "NOT_FOUND");
  assert.equal(span.attributes["error.type"], "NOT_FOUND");
  assert.equal(span.events[0]?.name, "exception");
});

test("a server stream's span ends when the stream does", async () => {
  const got: string[] = [];
  for await (const res of echo.count({ text: "abc" })) {
    got.push(res.text);
    assert.equal(memory.getFinishedSpans().length, 0, "span ended while the stream was still open");
  }
  assert.deepEqual(got, ["a", "b", "c"]);
  const [span] = memory.getFinishedSpans();
  assert.equal(span.name, "san_telemetry.test.v1.EchoService/Count");
  assert.equal(span.attributes["rpc.response.status_code"], "OK");
});

test("calls to the trace service are not traced", async () => {
  await createClient(TraceService, transport).export({});
  assert.equal(memory.getFinishedSpans().length, 0);
  assert.deepEqual(exportHeaders, [null]);
});
