import { proxyJsonToGo } from "@/lib/server/bff-proxy";

export async function GET() {
  return proxyJsonToGo("/api/v1/clusters");
}
