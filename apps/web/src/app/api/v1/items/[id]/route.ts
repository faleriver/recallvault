import { proxyJsonToGo } from "@/lib/server/bff-proxy";

export async function GET(_req: Request, ctx: { params: Promise<{ id: string }> }) {
  const { id } = await ctx.params;
  return proxyJsonToGo(`/api/v1/items/${encodeURIComponent(id)}`);
}

export async function DELETE(_req: Request, ctx: { params: Promise<{ id: string }> }) {
  const { id } = await ctx.params;
  return proxyJsonToGo(`/api/v1/items/${encodeURIComponent(id)}`, {
    method: "DELETE",
  });
}
