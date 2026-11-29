import type { NextConfig } from "next";

const nextConfig: NextConfig = {
  output: "standalone",
  poweredByHeader: false,
  // Ensure shiki stays strictly server-side (never bundled into client chunks)
  serverExternalPackages: ["shiki"],
  images: {
    unoptimized: true,
  },
};

export default nextConfig;
