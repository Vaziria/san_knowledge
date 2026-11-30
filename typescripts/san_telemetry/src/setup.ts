import type { Transport } from "@connectrpc/connect";
import { context, propagation, trace, type Attributes } from "@opentelemetry/api";
import { W3CTraceContextPropagator } from "@opentelemetry/core";
import { defaultResource, resourceFromAttributes } from "@opentelemetry/resources";
import { BatchSpanProcessor, StackContextManager, TracerProvider } from "@opentelemetry/sdk-trace";
import { ConnectSpanExporter } from "./exporter.js";

export interface TelemetryOptions {
  /** Connect transport to the Go server that serves the trace service; usually the app's own. */
  transport: Transport;
  /** The service.name Jaeger lists the spans under, e.g. "san_tower_frontend". */
  serviceName: string;
  /** More resource attributes, e.g. { "service.version": "1.2.0" }. */
  attributes?: Attributes;
  /** How long ended spans wait before they are sent as a batch, in milliseconds. Default 1000. */
  flushIntervalMs?: number;
  /**
   * Make the provider, a StackContextManager and the W3C trace context
   * propagator the global ones, so trace.getTracer() and tracingInterceptor()
   * use them. Default true.
   */
  register?: boolean;
}

export interface Telemetry {
  readonly provider: TracerProvider;
  /** Sends the spans waiting in the batch now. */
  flush(): Promise<void>;
  /** Sends what is left, then stops; with register, the globals are reset. */
  shutdown(): Promise<void>;
}

/**
 * Starts tracing for a frontend: spans are batched and sent to the Go
 * server's trace service over the given Connect transport.
 *
 *     const transport = createConnectTransport({ baseUrl, interceptors: [tracingInterceptor()] });
 *     startTelemetry({ transport, serviceName: "my_frontend" });
 *
 * When the tab is hidden (switched away from, or being closed) the waiting
 * batch is sent at once, since it would otherwise be lost.
 */
export function startTelemetry(options: TelemetryOptions): Telemetry {
  const register = options.register ?? true;
  const provider = new TracerProvider({
    resource: defaultResource().merge(
      resourceFromAttributes({ ...options.attributes, "service.name": options.serviceName }),
    ),
    spanProcessors: [
      new BatchSpanProcessor({
        exporter: new ConnectSpanExporter(options.transport),
        scheduledDelayMillis: options.flushIntervalMs ?? 1000,
      }),
    ],
  });
  if (register) {
    trace.setGlobalTracerProvider(provider);
    context.setGlobalContextManager(new StackContextManager().enable());
    propagation.setGlobalPropagator(new W3CTraceContextPropagator());
  }

  const hasDocument = typeof document !== "undefined";
  const onVisibility = () => {
    if (document.visibilityState === "hidden") void provider.forceFlush();
  };
  if (hasDocument) document.addEventListener("visibilitychange", onVisibility);

  return {
    provider,
    flush: () => provider.forceFlush(),
    async shutdown() {
      if (hasDocument) document.removeEventListener("visibilitychange", onVisibility);
      await provider.shutdown();
      if (register) {
        trace.disable();
        context.disable();
        propagation.disable();
      }
    },
  };
}
