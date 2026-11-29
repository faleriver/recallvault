import { proxyJsonToGo } from "@/lib/server/bff-proxy";

export async function DELETE(_req: Request, ctx: { params: Promise<{ id: string }> }) {
  const { id } = await ctx.params;
  return proxyJsonToGo(`/api/v1/tokens/${encodeURIComponent(id)}`, {
    method: "DELETE",
  });
}
