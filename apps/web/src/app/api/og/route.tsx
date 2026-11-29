import fs from "node:fs";
import { ImageResponse } from "next/og";
import type { PublicCollectionDetail } from "@/lib/api-client";
import { getGoInternalUrl } from "@/lib/server/go-client";

export const runtime = "nodejs";

let cachedFontData: ArrayBuffer | null | undefined;

function loadBilingualFont(): ArrayBuffer | null {
  if (cachedFontData !== undefined) {
    return cachedFontData;
  }
  const candidates = [
    process.env.OG_CJK_FONT_PATH,
    "/usr/share/fonts/droid/DroidSansFallbackFull.ttf",
    "/usr/share/fonts/truetype/droid/DroidSansFallbackFull.ttf",
    "/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc",
    "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
  ].filter((p): p is string => Boolean(p));

  for (const fontPath of candidates) {
    try {
      if (fs.existsSync(fontPath)) {
        const buf = fs.readFileSync(fontPath);
        cachedFontData = buf.buffer.slice(buf.byteOffset, buf.byteOffset + buf.byteLength);
        return cachedFontData;
      }
    } catch {
      // Try next font candidate
    }
  }
  cachedFontData = null;
  return null;
}

export async function GET(req: Request) {
  const { searchParams } = new URL(req.url);
  const slug = searchParams.get("slug")?.trim() || "";

  let title = searchParams.get("title")?.trim() || "RecallVault Knowledge Collection";
  let description =
    searchParams.get("desc")?.trim() ||
    "Privacy-first, zero-manual-organization fragment memory & anti-rot vault / 隐私优先碎片记忆库";
  let itemCount = Number(searchParams.get("count") || "0");
  let sampleTitles: string[] = [];

  if (slug) {
    try {
      const res = await fetch(
        `${getGoInternalUrl()}/api/v1/public/collections/${encodeURIComponent(slug)}`,
        { cache: "no-store" },
      );
      if (res.ok) {
        const col = (await res.json()) as PublicCollectionDetail;
        title = col.title;
        description = col.description || description;
        itemCount = col.item_count;
        sampleTitles = col.items.slice(0, 3).map((i) => i.title);
      }
    } catch {
      // Fallback to query params if go-core is unreachable during static build
    }
  }

  const fontData = loadBilingualFont();
  const fontFamily = fontData ? "RecallBilingual" : "sans-serif";

  return new ImageResponse(
    (
      <div
        style={{
          width: "100%",
          height: "100%",
          display: "flex",
          flexDirection: "column",
          justifyContent: "space-between",
          padding: "56px 64px",
          background: "linear-gradient(135deg, #090A0F 0%, #111422 55%, #0D111A 100%)",
          color: "#F4F4F5",
          fontFamily,
          border: "1px solid rgba(255,255,255,0.08)",
        }}
      >
        <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between" }}>
          <div style={{ display: "flex", alignItems: "center", gap: "14px" }}>
            <div
              style={{
                width: "36px",
                height: "36px",
                borderRadius: "10px",
                background: "linear-gradient(135deg, #6366F1, #8B5CF6)",
                display: "flex",
                alignItems: "center",
                justifyContent: "center",
                fontSize: "20px",
                fontWeight: 700,
                color: "#FFFFFF",
              }}
            >
              R
            </div>
            <div style={{ display: "flex", flexDirection: "column" }}>
              <span style={{ fontSize: "22px", fontWeight: 700, letterSpacing: "-0.02em" }}>
                RecallVault
              </span>
              <span style={{ fontSize: "13px", color: "#A1A1AA" }}>
                Self-Hosted Local Multimodal Vault
              </span>
            </div>
          </div>

          <div
            style={{
              display: "flex",
              alignItems: "center",
              padding: "8px 18px",
              borderRadius: "999px",
              background: "rgba(99, 102, 241, 0.16)",
              border: "1px solid rgba(129, 140, 248, 0.35)",
              color: "#C7D2FE",
              fontSize: "16px",
            }}
          >
            {itemCount > 0 ? `${itemCount} Archived Fragments` : "Public Collection"}
          </div>
        </div>

        <div style={{ display: "flex", flexDirection: "column", gap: "18px", marginTop: "24px" }}>
          <div
            style={{
              fontSize: "44px",
              fontWeight: 700,
              lineHeight: 1.2,
              letterSpacing: "-0.02em",
              color: "#FFFFFF",
            }}
          >
            {title.length > 72 ? `${title.slice(0, 72)}...` : title}
          </div>
          <div
            style={{
              fontSize: "22px",
              lineHeight: 1.45,
              color: "#A1A1AA",
            }}
          >
            {description.length > 140 ? `${description.slice(0, 140)}...` : description}
          </div>
        </div>

        <div style={{ display: "flex", flexDirection: "column", gap: "10px", marginTop: "24px" }}>
          {sampleTitles.length > 0 && (
            <div style={{ display: "flex", gap: "12px", flexWrap: "wrap" }}>
              {sampleTitles.map((t, idx) => (
                <div
                  key={idx}
                  style={{
                    display: "flex",
                    padding: "8px 14px",
                    borderRadius: "8px",
                    background: "rgba(255,255,255,0.05)",
                    border: "1px solid rgba(255,255,255,0.1)",
                    fontSize: "15px",
                    color: "#D4D4D8",
                  }}
                >
                  {t.length > 34 ? `${t.slice(0, 34)}...` : t}
                </div>
              ))}
            </div>
          )}

          <div
            style={{
              display: "flex",
              justifyContent: "space-between",
              alignItems: "center",
              paddingTop: "18px",
              borderTop: "1px solid rgba(255,255,255,0.08)",
              fontSize: "15px",
              color: "#71717A",
            }}
          >
            <span>Hybrid Search: Bilingual FTS + E5-Small (384d) + SigLIP 2 (768d)</span>
            <span>recallvault.local</span>
          </div>
        </div>
      </div>
    ),
    {
      width: 1200,
      height: 630,
      fonts: fontData
        ? [
            {
              name: "RecallBilingual",
              data: fontData,
              style: "normal",
              weight: 400,
            },
          ]
        : undefined,
    },
  );
}
