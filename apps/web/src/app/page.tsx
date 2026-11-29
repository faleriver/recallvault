import { redirect } from "next/navigation";
import type { AutoCluster, Collection, ItemListResponse } from "@/lib/api-client";
import { VaultWorkspace } from "@/components/VaultWorkspace";
import {
  fetchSetupStatus,
  getGoInternalUrl,
  goInternalFetch,
  resolveServerAuth,
} from "@/lib/server/go-client";

export const dynamic = "force-dynamic";

async function fetchFromGo<T>(path: string, userId: string): Promise<T | null> {
  try {
    const res = userId
      ? await goInternalFetch(path, {}, userId)
      : await fetch(`${getGoInternalUrl()}${path}`, { cache: "no-store" });
    if (!res.ok) return null;
    return (await res.json()) as T;
  } catch {
    return null;
  }
}

export default async function HomePage() {
  const status = await fetchSetupStatus();
  if (!status.demo_mode && !status.initialized) {
    redirect("/setup");
  }

  const auth = await resolveServerAuth();
  if (!auth) {
    redirect("/login");
  }

  const [itemsData, clusters, collections] = await Promise.all([
    fetchFromGo<ItemListResponse>("/api/v1/items?limit=60", auth.userId),
    fetchFromGo<AutoCluster[]>("/api/v1/clusters", auth.userId),
    fetchFromGo<Collection[]>("/api/v1/collections", auth.userId),
  ]);

  const initialItems = itemsData?.items ?? [];
  const initialNextCursor =
    initialItems.length >= 60 ? (itemsData?.next_cursor ?? null) : null;

  return (
    <VaultWorkspace
      username={auth.username}
      isDemo={auth.isDemo}
      initialItems={initialItems}
      initialNextCursor={initialNextCursor}
      initialClusters={clusters ?? []}
      initialCollections={collections ?? []}
    />
  );
}
