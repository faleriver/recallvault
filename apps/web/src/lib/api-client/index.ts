import createClient from "openapi-fetch";
import type { components, paths } from "./schema";

export type { components, paths };

export type SetupStatus = components["schemas"]["SetupStatus"];
export type UserSummary = components["schemas"]["UserSummary"];
export type TicketResponse = components["schemas"]["TicketResponse"];
export type APITokenSummary = components["schemas"]["APITokenSummary"];
export type CreateTokenResponse = components["schemas"]["CreateTokenResponse"];
export type ItemSummary = components["schemas"]["ItemSummary"];
export type ItemDetail = components["schemas"]["ItemDetail"];
export type ItemListResponse = components["schemas"]["ItemListResponse"];
export type SearchHit = components["schemas"]["SearchHit"];
export type SearchResponse = components["schemas"]["SearchResponse"];
export type AutoCluster = components["schemas"]["AutoCluster"];
export type Collection = components["schemas"]["Collection"];
export type PublicCollectionDetail = components["schemas"]["PublicCollectionDetail"];
export type CheckHashResponse = components["schemas"]["CheckHashResponse"];
export type BookmarkImportResponse = components["schemas"]["BookmarkImportResponse"];
export type DemoSeedResponse = components["schemas"]["DemoSeedResponse"];
export type ErrorResponse = components["schemas"]["ErrorResponse"];

/**
 * Strongly typed OpenAPI client for RecallVault BFF (/api/*) and direct Go (/direct/*) routes.
 */
export function createRecallClient(baseUrl = "") {
  return createClient<paths>({
    baseUrl,
    credentials: "same-origin",
  });
}

export const apiClient = createRecallClient("");
