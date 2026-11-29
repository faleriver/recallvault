import { proxyJsonToGo } from "@/lib/server/bff-proxy";

export async function GET() {
  return proxyJsonToGo("/api/v1/collections");
}

export async function POST(req: Request) {
  const body = await req.text();
  return proxyJsonToGo("/api/v1/collections", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body,
  });
}
