import assert from "node:assert/strict";
import { test } from "node:test";
import { createRouterTransport } from "@connectrpc/connect";
import { trace } from "@opentelemetry/api";
import { startTelemetry, TraceService } from "../src/index.js";
import type { ExportTraceServiceRequest } from "../src/gen/opentelemetry/proto/collector/trace/v1/trace_service_pb.js";

function receiver() {
  const got: ExportTraceServiceRequest[] = [];
  const transport = createRouterTransport(({ service }) => {
    service(TraceService, {
      export(req) {
        got.push(req);
        return {};
      },
    });
  });
  return { got, transport };
}

const resourceAttr = (r: ExportTraceServiceRequest, key: string) =>
  r.resourceSpans[0]?.resource?.attributes.find((a) => a.key === key)?.value?.value.value;

test("startTelemetry registers a global provider that sends in batches", async () => {
  const { got, transport } = receiver();
  const telemetry = startTelemetry({
    transport,
    serviceName: "my_frontend",
    attributes: { "service.version": "1.2.0" },
    flushIntervalMs: 60_000, // only flush() sends
  });

  trace.getTracer("ui").startSpan("one").end();
  trace.getTracer("ui").startSpan("two").end();
  assert.equal(got.length, 0, "sent before the batch was due");
  await telemetry.flush();

  assert.equal(got.length, 1, "both spans in one batch");
  assert.equal(got[0].resourceSpans[0].scopeSpans[0].spans.length, 2);
  assert.equal(resourceAttr(got[0], "service.name"), "my_frontend");
  assert.equal(resourceAttr(got[0], "service.version"), "1.2.0");
  assert.equal(resourceAttr(got[0], "telemetry.sdk.language"), "nodejs");

  await telemetry.shutdown();
});

test("after shutdown telemetry can be started again", async () => {
  const { got, transport } = receiver();
  const telemetry = startTelemetry({ transport, serviceName: "again" });
  trace.getTracer("ui").startSpan("three").end();
  await telemetry.shutdown(); // sends what is left

  assert.equal(got.length, 1);
  assert.equal(resourceAttr(got[0], "service.name"), "again");
});
