import { type NextRequest, NextResponse } from "next/server";
import { verifySameOriginHeaders } from "@/lib/server/csrf";

/**
 * Enforces same-origin CSRF defense-in-depth across all state-changing BFF API routes.
 */
export function middleware(req: NextRequest) {
  const check = verifySameOriginHeaders(req.method, req.headers);
  if (!check.allowed) {
    return NextResponse.json(
      { code: "csrf_rejected", message: check.reason || "cross-origin mutation forbidden" },
      { status: 403 },
    );
  }
  return NextResponse.next();
}

export const config = {
  matcher: ["/api/v1/:path*"],
};
