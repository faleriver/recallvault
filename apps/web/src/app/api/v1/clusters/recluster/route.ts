import { proxyJsonToGo } from "@/lib/server/bff-proxy";

export async function POST() {
  return proxyJsonToGo("/api/v1/clusters/recluster", { method: "POST" });
}
