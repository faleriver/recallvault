/**
 * Next.js 15 server instrumentation hook for optional zero-overhead OpenTelemetry tracing.
 * When OTEL_EXPORTER_OTLP_ENDPOINT is unset, zero SDK modules are loaded (0 MB overhead).
 */
export async function register(): Promise<void> {
  if (process.env.NEXT_RUNTIME !== "nodejs") {
    return;
  }
  const endpoint = (process.env.OTEL_EXPORTER_OTLP_ENDPOINT || "").trim();
  if (!endpoint) {
    return;
  }

  const tracesUrl = endpoint.replace(/\/+$/, "").endsWith("/v1/traces")
    ? endpoint.replace(/\/+$/, "")
    : `${endpoint.replace(/\/+$/, "")}/v1/traces`;

  const [{ trace }, { OTLPTraceExporter }, { resourceFromAttributes }, { BatchSpanProcessor, NodeTracerProvider }] =
    await Promise.all([
      import("@opentelemetry/api"),
      import("@opentelemetry/exporter-trace-otlp-http"),
      import("@opentelemetry/resources"),
      import("@opentelemetry/sdk-trace-node"),
    ]);

  const exporter = new OTLPTraceExporter({ url: tracesUrl });
  const provider = new NodeTracerProvider({
    resource: resourceFromAttributes({
      "service.name": process.env.OTEL_SERVICE_NAME || "recallvault-web",
    }),
    spanProcessors: [new BatchSpanProcessor(exporter)],
  });

  // NodeTracerProvider.register() installs W3C TraceContext + Baggage propagators globally.
  provider.register();
  trace.setGlobalTracerProvider(provider);
}
