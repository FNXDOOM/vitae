import "server-only";
import { verifyPersonalToken } from "@/lib/connector/personal-tokens";
import {
  MOBILE_INTERNAL_SKEW_SECONDS,
  MobileInternalAuthError,
  verifyMobileInternalRequest,
} from "@/lib/mobile-internal-auth";

const MAX_BODY_BYTES = 64 * 1024;
const NONCE_TTL_MS = 60 * 1000;
const MAX_NONCES = 1024;

class NonceReplayError extends Error {}

// Share the bounded cache across development hot reloads. The durable
// MobileRequest mapping remains the write-replay backstop after a restart.
const globalForNonces = globalThis as unknown as {
  dossierMobileInternalNonceReplay?: Map<string, number>;
};
const nonceReplay = (globalForNonces.dossierMobileInternalNonceReplay ??= new Map());

function acceptNonce(credentialId: string, nonce: string, timestamp: number, now: number = Date.now()): void {
  for (const [key, expiresAt] of nonceReplay) {
    if (expiresAt <= now) nonceReplay.delete(key);
  }
  const key = JSON.stringify([credentialId, nonce]);
  // No eviction: a full cache fails closed rather than admitting a replay.
  if (nonceReplay.has(key) || nonceReplay.size >= MAX_NONCES) throw new NonceReplayError();
  // Contract: validity-bounded retention, not a hard 60-second maximum. HMAC
  // accepts the whole T+30 second, ending at T+31, so retain the ordinary
  // 60-second TTL and extend it when needed to cover the signature's full life.
  const signatureValidUntil = (timestamp + MOBILE_INTERNAL_SKEW_SECONDS + 1) * 1000;
  nonceReplay.set(key, Math.max(now + NONCE_TTL_MS, signatureValidUntil));
}

/** Stops accumulating at 64 KiB and cancels an oversized stream. */
async function readRawBody(request: Request): Promise<Uint8Array | null> {
  const declared = Number(request.headers.get("content-length") ?? 0);
  if (Number.isFinite(declared) && declared > MAX_BODY_BYTES) return null;
  if (!request.body) return new Uint8Array();

  const reader = request.body.getReader();
  const chunks: Uint8Array[] = [];
  let total = 0;
  while (true) {
    const { done, value } = await reader.read();
    if (done) break;
    total += value.byteLength;
    if (total > MAX_BODY_BYTES) {
      await reader.cancel().catch(() => undefined);
      return null;
    }
    chunks.push(value);
  }
  const body = new Uint8Array(total);
  let offset = 0;
  for (const chunk of chunks) {
    body.set(chunk, offset);
    offset += chunk.byteLength;
  }
  return body;
}

export async function readMobileInternal(request: Request, path: string, error: (status: number) => Response) {
  try {
    const mediaType = request.headers.get("content-type")?.split(";", 1)[0].trim().toLowerCase();
    if (mediaType !== "application/json") return error(400);
    const body = await readRawBody(request);
    if (!body) return error(400);

    const url = new URL(request.url);
    const timestampHeader = request.headers.get("x-dossier-internal-timestamp") ?? "";
    if (!/^\d+$/.test(timestampHeader)) throw new MobileInternalAuthError();
    const timestamp = Number(timestampHeader);
    const authorization = request.headers.get("authorization") ?? "";
    const nonce = request.headers.get("x-dossier-internal-nonce") ?? "";
    const internalRequest = {
      method: request.method,
      path: url.pathname,
      timestamp,
      nonce,
      authorization,
      body,
    };
    const signature = request.headers.get("x-dossier-internal-signature") ?? "";
    // Reject an invalid signature before doing token database work.
    verifyMobileInternalRequest(internalRequest, signature, Date.now());
    if (url.pathname !== path || url.search) return error(401);

    // Cookies never participate in this identity. The exact Authorization
    // header was covered by the HMAC above; only its bearer token is verified.
    const bearer = /^Bearer\s+(\S.*)$/i.exec(authorization)?.[1];
    const verified = await verifyPersonalToken(bearer);
    if (!verified) return error(401);
    // Another request may purge tombstones while token verification is awaiting.
    // Revalidate at the fresh post-await instant and use that same instant for
    // nonce purge/check, so an expired signature cannot slip through a purge.
    const acceptanceTime = Date.now();
    verifyMobileInternalRequest(internalRequest, signature, acceptanceTime);
    acceptNonce(verified.id, nonce, timestamp, acceptanceTime);

    let json: unknown;
    try {
      json = JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(body));
    } catch {
      return error(400);
    }
    return { verified, json };
  } catch (cause: unknown) {
    if (cause instanceof MobileInternalAuthError) return error(401);
    if (cause instanceof NonceReplayError) return error(409);
    // Deliberately no error logging here: errors can contain request bodies,
    // credentials, provider details or document text.
    return error(500);
  }
}
