import { NextResponse } from "next/server";
import { getGoInternalUrl, goInternalFetch, resolveServerAuth } from "./go-client";

/**
 * Proxies lightweight JSON control-plane API calls from Next.js BFF to go-core.
 * NEVER used for large file uploads, image/thumbnail binary streams, or SSE connections.
 */
export async function proxyJsonToGo(
  goPath: string,
  init: RequestInit = {},
): Promise<NextResponse> {
  const auth = await resolveServerAuth();
  if (!auth) {
    return NextResponse.json(
      { code: "unauthorized", message: "authentication required" },
      { status: 401 },
    );
  }

  let res: Response;
  if (auth.userId) {
    res = await goInternalFetch(goPath, init, auth.userId);
  } else {
    // DEMO_MODE zero-login user: call go-core without X-Internal-Secret so Go resolves EnsureDemoUser
    res = await fetch(`${getGoInternalUrl()}${goPath}`, {
      ...init,
      cache: "no-store",
    });
  }

  if (res.status === 204) {
    return new NextResponse(null, { status: 204 });
  }
  const text = await res.text();
  return new NextResponse(text, {
    status: res.status,
    headers: {
      "Content-Type": res.headers.get("Content-Type") || "application/json; charset=utf-8",
    },
  });
}
