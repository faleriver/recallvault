import { redirect } from "next/navigation";
import { AuthSplitShell } from "@/components/AuthSplitShell";
import { fetchSetupStatus, resolveServerAuth } from "@/lib/server/go-client";

export const dynamic = "force-dynamic";

export default async function LoginPage() {
  const status = await fetchSetupStatus();
  if (status.demo_mode) {
    redirect("/");
  }
  if (!status.initialized) {
    redirect("/setup");
  }
  const auth = await resolveServerAuth();
  if (auth) {
    redirect("/");
  }

  return <AuthSplitShell mode="login" />;
}
