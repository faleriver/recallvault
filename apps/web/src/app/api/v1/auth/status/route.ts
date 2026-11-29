import { NextResponse } from "next/server";
import { fetchSetupStatus } from "@/lib/server/go-client";

export async function GET() {
  const status = await fetchSetupStatus();
  return NextResponse.json(status);
}
