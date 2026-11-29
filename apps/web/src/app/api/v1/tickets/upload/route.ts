import { NextResponse } from "next/server";
import { mintShortTicket } from "@/lib/server/go-client";

export async function POST() {
  const res = await mintShortTicket("upload");
  if (!res.data) {
    return NextResponse.json(
      { code: "ticket_error", message: res.error || "failed to mint upload ticket" },
      { status: res.status },
    );
  }
  return NextResponse.json(res.data);
}
