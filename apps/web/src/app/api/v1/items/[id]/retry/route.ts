import { proxyJsonToGo } from "@/lib/server/bff-proxy";

export async function POST(_req: Request, ctx: { params: Promise<{ id: string }> }) {
  const { id } = await ctx.params;
  return proxyJsonToGo(`/api/v1/items/${encodeURIComponent(id)}/retry`, {
    method: "POST",
  });
}
