import { Code, ConnectError, type Interceptor } from "@connectrpc/connect";
import {
  context,
  propagation,
  SpanKind,
  SpanStatusCode,
  trace,
  type Span,
  type TextMapSetter,
  type Tracer,
} from "@opentelemetry/api";
import { TraceService } from "./gen/opentelemetry/proto/collector/trace/v1/trace_service_pb.js";

export interface TracingInterceptorOptions {
  /** Tracer for the RPC spans. Default: the global provider's "san-telemetry/connect". */
  tracer?: Tracer;
}

const headerSetter: TextMapSetter<Headers> = {
  set: (headers, key, value) => headers.set(key, value),
};

/**
 * A Connect interceptor that makes a client span for every RPC and sends its
 * context in the traceparent header, so a Go server traced with san_telemetry's
 * ConnectInterceptor (otelconnect) continues the same trace. Name and
 * attributes match otelconnect's server span: "<service>/<method>",
 * rpc.system.name "connectrpc", rpc.method, rpc.response.status_code ("OK",
 * "NOT_FOUND", ...) and error.type on failure.
 *
 * The span's parent is the span active when the RPC is called. A server
 * stream's span ends when the stream does. Calls to the trace service itself
 * (the exporter's) are passed through untraced, so the interceptor can sit on
 * the same transport as the exporter.
 */
export function tracingInterceptor(options: TracingInterceptorOptions = {}): Interceptor {
  return (next) => async (req) => {
    if (req.service.typeName === TraceService.typeName) {
      return next(req); // tracing an export would make a span to export, forever
    }
    const tracer = options.tracer ?? trace.getTracer("san-telemetry/connect");
    const procedure = `${req.service.typeName}/${req.method.name}`;
    const span = tracer.startSpan(procedure, {
      kind: SpanKind.CLIENT,
      attributes: { "rpc.system.name": "connectrpc", "rpc.method": procedure },
    });
    propagation.inject(trace.setSpan(context.active(), span), req.header, headerSetter);

    let res;
    try {
      res = await next(req);
    } catch (err) {
      fail(span, err);
      span.end();
      throw err;
    }
    if (!res.stream) {
      succeed(span);
      return res;
    }
    return { ...res, message: endWhenDone(res.message, span) };
  };
}

async function* endWhenDone<T>(messages: AsyncIterable<T>, span: Span): AsyncIterable<T> {
  let failed = false;
  try {
    yield* messages;
  } catch (err) {
    failed = true;
    fail(span, err);
    throw err;
  } finally {
    if (failed) span.end();
    else succeed(span);
  }
}

function succeed(span: Span): void {
  span.setAttribute("rpc.response.status_code", "OK");
  span.end();
}

function fail(span: Span, err: unknown): void {
  const ce = ConnectError.from(err);
  const code = codeName(ce.code);
  span.setStatus({ code: SpanStatusCode.ERROR, message: ce.rawMessage });
  span.setAttributes({ "rpc.response.status_code": code, "error.type": code });
  span.recordException(ce);
}

/** Code.NotFound -> "NOT_FOUND", gRPC's canonical name, as otelconnect writes it. */
function codeName(code: Code): string {
  return Code[code].replace(/([a-z])([A-Z])/g, "$1_$2").toUpperCase();
}
