import { NextResponse } from "next/server";
import { resolveServerAuth } from "@/lib/server/go-client";

export async function GET() {
  const auth = await resolveServerAuth();
  if (!auth) {
    return NextResponse.json({ code: "unauthorized", message: "not authenticated" }, { status: 401 });
  }
  return NextResponse.json({
    id: auth.userId || "demo",
    username: auth.username,
    role: auth.role,
    is_demo: auth.isDemo,
  });
}
