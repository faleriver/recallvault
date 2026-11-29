import { NextResponse } from "next/server";
import { mintShortTicket } from "@/lib/server/go-client";

export async function POST() {
  const res = await mintShortTicket("sse");
  if (!res.data) {
    return NextResponse.json(
      { code: "ticket_error", message: res.error || "failed to mint sse ticket" },
      { status: res.status },
    );
  }
  return NextResponse.json(res.data);
}
