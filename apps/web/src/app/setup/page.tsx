import { redirect } from "next/navigation";
import { AuthSplitShell } from "@/components/AuthSplitShell";
import { fetchSetupStatus } from "@/lib/server/go-client";

export const dynamic = "force-dynamic";

export default async function SetupPage() {
  const status = await fetchSetupStatus();
  if (status.demo_mode) {
    redirect("/");
  }
  if (status.initialized) {
    redirect("/login");
  }

  return <AuthSplitShell mode="setup" />;
}
