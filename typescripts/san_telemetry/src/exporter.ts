import { fromBinary } from "@bufbuild/protobuf";
import { ConnectError, createClient, type Client, type Transport } from "@connectrpc/connect";
import { context } from "@opentelemetry/api";
import { ExportResultCode, suppressTracing, type ExportResult } from "@opentelemetry/core";
import { ProtobufTraceSerializer } from "@opentelemetry/otlp-transformer";
import type { ReadableSpan, SpanExporter } from "@opentelemetry/sdk-trace";
import {
  ExportTraceServiceRequestSchema,
  TraceService,
} from "./gen/opentelemetry/proto/collector/trace/v1/trace_service_pb.js";

export interface ConnectSpanExporterOptions {
  /** How long one export may take, in milliseconds. Default 10000. */
  timeoutMs?: number;
}

/**
 * A SpanExporter that sends spans to OTLP's TraceService over Connect: the
 * Go package san_telemetry serves it (FileProvider.TraceServiceHandler) and
 * writes the spans next to the server's own, ready to replay into Jaeger.
 *
 * Use the app's own Connect transport (createConnectTransport from
 * @connectrpc/connect-web), so the spans go to the same server, through the
 * same CORS setup, as the app's RPCs.
 */
export class ConnectSpanExporter implements SpanExporter {
  private readonly client: Client<typeof TraceService>;
  private readonly timeoutMs: number;
  private readonly pending = new Set<Promise<void>>();
  private stopped = false;

  constructor(transport: Transport, options: ConnectSpanExporterOptions = {}) {
    this.client = createClient(TraceService, transport);
    this.timeoutMs = options.timeoutMs ?? 10_000;
  }

  export(spans: ReadableSpan[], resultCallback: (result: ExportResult) => void): void {
    if (this.stopped) {
      resultCallback({ code: ExportResultCode.FAILED, error: new Error("exporter is shut down") });
      return;
    }
    // The SDK's own OTLP encoding, so every span field is converted the way
    // the official OTLP exporters do it.
    const bytes = ProtobufTraceSerializer.serializeRequest(spans);
    if (!bytes) {
      resultCallback({ code: ExportResultCode.FAILED, error: new Error("spans could not be encoded as OTLP") });
      return;
    }
    const request = fromBinary(ExportTraceServiceRequestSchema, bytes);

    // Suppressed, so instrumentation (e.g. of fetch) does not trace the export.
    const call = context.with(suppressTracing(context.active()), () =>
      this.client.export(request, { timeoutMs: this.timeoutMs }),
    );
    const done = call.then(
      () => resultCallback({ code: ExportResultCode.SUCCESS }),
      (err: unknown) => resultCallback({ code: ExportResultCode.FAILED, error: ConnectError.from(err) }),
    );
    this.pending.add(done);
    void done.finally(() => this.pending.delete(done));
  }

  /** Waits for the exports already sent. */
  async forceFlush(): Promise<void> {
    await Promise.all(this.pending);
  }

  /** Waits for the exports already sent; later exports fail. */
  async shutdown(): Promise<void> {
    this.stopped = true;
    await this.forceFlush();
  }
}
