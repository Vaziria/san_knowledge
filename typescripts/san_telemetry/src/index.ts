/**
 * Browser side of the Go package san_telemetry: send OpenTelemetry spans to a
 * Go server over Connect (OTLP's TraceService), and trace Connect calls so the
 * server continues the same trace.
 *
 *     import { createConnectTransport } from "@connectrpc/connect-web";
 *     import { startTelemetry, tracingInterceptor } from "san-telemetry";
 *
 *     const transport = createConnectTransport({ baseUrl, interceptors: [tracingInterceptor()] });
 *     startTelemetry({ transport, serviceName: "my_frontend" });
 *
 * @module
 */
export { ConnectSpanExporter, type ConnectSpanExporterOptions } from "./exporter.js";
export { tracingInterceptor, type TracingInterceptorOptions } from "./interceptor.js";
export { startTelemetry, type Telemetry, type TelemetryOptions } from "./setup.js";
export { TraceService } from "./gen/opentelemetry/proto/collector/trace/v1/trace_service_pb.js";
