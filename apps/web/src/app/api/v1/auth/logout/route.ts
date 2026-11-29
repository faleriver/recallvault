import { NextResponse } from "next/server";
import { clearServerSessionCookie } from "@/lib/server/session";

export async function POST() {
  await clearServerSessionCookie();
  return new NextResponse(null, { status: 204 });
}
