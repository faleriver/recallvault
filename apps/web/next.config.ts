import type { NextConfig } from "next";

const nextConfig: NextConfig = {
  output: "standalone",
  poweredByHeader: false,
  // Ensure shiki and optional OpenTelemetry Node SDK stay strictly server-side (0 KB client chunks)
  serverExternalPackages: [
    "shiki",
    "@opentelemetry/api",
    "@opentelemetry/core",
    "@opentelemetry/resources",
    "@opentelemetry/sdk-trace-node",
    "@opentelemetry/exporter-trace-otlp-http",
  ],
  images: {
    unoptimized: true,
  },
};

export default nextConfig;
