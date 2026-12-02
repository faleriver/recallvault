import { describe, expect, it } from "vitest";
import { verifySameOriginHeaders } from "../csrf";
import { encodeSessionToken, resolveSessionSecret, verifySessionToken } from "../session";

describe("session secret fail-fast & HMAC token integrity", () => {
  it("fails fast in production when SESSION_SECRET is missing, short, or dev default", () => {
    expect(() => resolveSessionSecret({ NODE_ENV: "production" })).toThrow(/SESSION_SECRET/);
    expect(() =>
      resolveSessionSecret({ NODE_ENV: "production", SESSION_SECRET: "short-secret" }),
    ).toThrow(/SESSION_SECRET/);
    expect(() =>
      resolveSessionSecret({
        NODE_ENV: "production",
        SESSION_SECRET: "dev-session-secret-change-me-32bytes",
      }),
    ).toThrow(/SESSION_SECRET/);
    expect(
      resolveSessionSecret({
        NODE_ENV: "production",
        SESSION_SECRET: "prod-strong-random-32byte-secret-ok",
      }),
    ).toBe("prod-strong-random-32byte-secret-ok");
  });

  it("signs and verifies valid tokens and rejects tampered or malformed tokens", () => {
    const token = encodeSessionToken({
      uid: "user-123",
      username: "admin",
      role: "admin",
    });
    const decoded = verifySessionToken(token);
    expect(decoded).not.toBeNull();
    expect(decoded?.uid).toBe("user-123");
    expect(decoded?.username).toBe("admin");

    // Tamper signature byte
    const [payload, sig] = token.split(".");
    const flippedSig = (sig[0] === "A" ? "B" : "A") + sig.slice(1);
    expect(verifySessionToken(`${payload}.${flippedSig}`)).toBeNull();

    // Tamper payload role escalation
    const escalatedPayload = Buffer.from(
      JSON.stringify({ uid: "user-123", username: "evil", role: "admin", exp: 9999999999 }),
    ).toString("base64url");
    expect(verifySessionToken(`${escalatedPayload}.${sig}`)).toBeNull();

    expect(verifySessionToken("")).toBeNull();
    expect(verifySessionToken("not-a-valid-token")).toBeNull();
  });
});

describe("CSRF defense-in-depth same-origin check", () => {
  it("allows safe GET/HEAD methods unconditionally", () => {
    const h = new Headers({
      origin: "https://evil.example",
      "sec-fetch-site": "cross-site",
      host: "vault.local:8080",
    });
    expect(verifySameOriginHeaders("GET", h).allowed).toBe(true);
    expect(verifySameOriginHeaders("HEAD", h).allowed).toBe(true);
  });

  it("allows same-origin POST/DELETE behind Caddy reverse proxy", () => {
    const h = new Headers({
      origin: "http://localhost:8080",
      "sec-fetch-site": "same-origin",
      "x-forwarded-host": "localhost:8080",
      host: "web:3000",
    });
    expect(verifySameOriginHeaders("POST", h).allowed).toBe(true);
    expect(verifySameOriginHeaders("DELETE", h).allowed).toBe(true);
  });

  it("blocks cross-site Sec-Fetch-Site, mismatched Origin, and null Origin", () => {
    expect(
      verifySameOriginHeaders(
        "POST",
        new Headers({
          "sec-fetch-site": "cross-site",
          host: "localhost:8080",
        }),
      ).allowed,
    ).toBe(false);

    expect(
      verifySameOriginHeaders(
        "DELETE",
        new Headers({
          origin: "https://attacker.example",
          "x-forwarded-host": "localhost:8080",
        }),
      ).allowed,
    ).toBe(false);

    expect(
      verifySameOriginHeaders(
        "POST",
        new Headers({
          origin: "null",
          host: "localhost:8080",
        }),
      ).allowed,
    ).toBe(false);
  });
});
