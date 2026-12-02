const SAFE_METHODS = new Set(["GET", "HEAD", "OPTIONS"]);

export interface CsrfCheckResult {
  allowed: boolean;
  reason?: string;
}

/**
 * Defense-in-depth CSRF verification complementing HttpOnly SameSite=Lax cookies.
 * Blocks cross-site browser state-changing requests via Fetch Metadata (`Sec-Fetch-Site`)
 * and strict `Origin` vs `X-Forwarded-Host` / `Host` comparison behind Caddy.
 */
export function verifySameOriginHeaders(
  method: string,
  headers: Pick<Headers, "get">,
): CsrfCheckResult {
  if (SAFE_METHODS.has(method.toUpperCase())) {
    return { allowed: true };
  }

  const fetchSite = headers.get("sec-fetch-site")?.trim().toLowerCase();
  if (fetchSite === "cross-site") {
    return { allowed: false, reason: "cross-site fetch metadata rejected" };
  }

  const origin = headers.get("origin")?.trim();
  if (origin) {
    if (origin === "null") {
      return { allowed: false, reason: "null origin rejected" };
    }
    let originHost: string;
    try {
      originHost = new URL(origin).host.toLowerCase();
    } catch {
      return { allowed: false, reason: "malformed Origin header" };
    }

    const expectedHost = (
      headers.get("x-forwarded-host") ||
      headers.get("host") ||
      ""
    )
      .split(",")[0]
      .trim()
      .toLowerCase();

    if (!expectedHost || originHost !== expectedHost) {
      return {
        allowed: false,
        reason: `Origin host mismatch (${originHost} != ${expectedHost || "missing"})`,
      };
    }
  }

  return { allowed: true };
}
