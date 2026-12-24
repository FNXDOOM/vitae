import { describe, expect, it } from "vitest";

import { deriveKey } from "@/lib/keys";
import {
  createMobileInternalNonce,
  MOBILE_INTERNAL_PATH,
  MobileInternalAuthError,
  MobileInternalRequest,
  signMobileInternalRequest,
  verifyMobileInternalRequest,
} from "@/lib/mobile-internal-auth";

const secret = "a".repeat(32);
const now = 1_790_510_400_000;
const expectedKey = "cfdccf3f4c9aab322188e983a6f25a9ecc26c4c7b44aeba2b8d4aa872e4ff193";
const expectedSignature = "UfCzDZnOEsatA9M_TkU1NJAORGjxGYqZ34JhJYVg9Gc";

function request(): MobileInternalRequest {
  return {
    method: "POST",
    path: MOBILE_INTERNAL_PATH,
    timestamp: 1_790_510_400,
    nonce: "AAECAwQFBgcICQoLDA0ODxAR",
    authorization: `Bearer dossier_pat_${"a".repeat(43)}`,
    body: Buffer.from('{"operation":"status"}'),
  };
}

describe("mobile internal authentication", () => {
  it("matches the fixed Node key and signature vector", () => {
    expect(Buffer.from(deriveKey("mobile-internal", secret)).toString("hex")).toBe(expectedKey);
    const signature = signMobileInternalRequest(request(), secret);
    expect(signature).toBe(expectedSignature);
    expect(() => verifyMobileInternalRequest(request(), signature, now, secret)).not.toThrow();
  });

  it("rejects altered requests and the wrong key", () => {
    const original = request();
    const signature = signMobileInternalRequest(original, secret);
    const alterations: MobileInternalRequest[] = [
      { ...original, method: "PUT" },
      { ...original, path: "/api/internal/mobile/v1/other" },
      { ...original, body: Buffer.from('{"operation":"start"}') },
      { ...original, authorization: `Bearer dossier_pat_${"b".repeat(43)}` },
      { ...original, nonce: createMobileInternalNonce() },
    ];
    for (const altered of alterations) {
      expect(() => verifyMobileInternalRequest(altered, signature, now, secret)).toThrow(
        MobileInternalAuthError,
      );
    }
    expect(() =>
      verifyMobileInternalRequest(original, signature, now, "b".repeat(32)),
    ).toThrow(MobileInternalAuthError);
  });

  it("enforces freshness and strict input shapes", () => {
    const expired = { ...request(), timestamp: request().timestamp - 31 };
    const expiredSignature = signMobileInternalRequest(expired, secret);
    expect(() => verifyMobileInternalRequest(expired, expiredSignature, now, secret)).toThrow(
      MobileInternalAuthError,
    );
    expect(() => signMobileInternalRequest({ ...request(), nonce: "short" }, secret)).toThrow(
      MobileInternalAuthError,
    );
    expect(() =>
      signMobileInternalRequest(
        { ...request(), body: new Uint8Array(64 * 1024 + 1) },
        secret,
      ),
    ).toThrow(MobileInternalAuthError);
    expect(() => verifyMobileInternalRequest(request(), "abc", now, secret)).toThrow(
      MobileInternalAuthError,
    );
  });

  it("creates unique 144-bit nonces", () => {
    const first = createMobileInternalNonce();
    const second = createMobileInternalNonce();
    expect(first).toMatch(/^[A-Za-z0-9_-]{24}$/);
    expect(Buffer.from(first, "base64url")).toHaveLength(18);
    expect(second).not.toBe(first);
  });
});
