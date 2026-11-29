import { NextResponse } from "next/server";
import type { UserSummary } from "@/lib/api-client";
import { goInternalFetch } from "@/lib/server/go-client";
import { setServerSessionCookie } from "@/lib/server/session";

export async function POST(req: Request) {
  const body = await req.text();
  const res = await goInternalFetch("/api/v1/auth/login", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body,
  });

  const rawText = await res.text();
  if (!res.ok) {
    return new NextResponse(rawText, {
      status: res.status,
      headers: { "Content-Type": "application/json" },
    });
  }

  const user = JSON.parse(rawText) as UserSummary;
  await setServerSessionCookie({
    uid: user.id,
    username: user.username,
    role: user.role,
  });

  return NextResponse.json(user, { status: 200 });
}
