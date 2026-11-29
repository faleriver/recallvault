import { NextResponse } from "next/server";
import type { UserSummary } from "@/lib/api-client";
import { goInternalFetch } from "@/lib/server/go-client";
import { setServerSessionCookie } from "@/lib/server/session";

export async function POST(req: Request) {
  const body = (await req.json()) as {
    username?: string;
    password?: string;
    load_demo_data?: boolean;
  };

  const res = await goInternalFetch("/api/v1/auth/setup", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      username: body.username ?? "",
      password: body.password ?? "",
    }),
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

  let demoSeed = null;
  if (body.load_demo_data) {
    const seedRes = await goInternalFetch(
      "/api/v1/demo/seed",
      { method: "POST" },
      user.id,
    );
    if (seedRes.ok) {
      demoSeed = await seedRes.json();
    }
  }

  return NextResponse.json({ user, demo_seed: demoSeed }, { status: 201 });
}
