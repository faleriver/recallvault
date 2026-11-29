import { proxyJsonToGo } from "@/lib/server/bff-proxy";

export async function GET(req: Request) {
  const url = new URL(req.url);
  return proxyJsonToGo(`/api/v1/search${url.search}`);
}
