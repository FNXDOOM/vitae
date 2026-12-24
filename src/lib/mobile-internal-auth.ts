import "server-only";

import {
  createHash,
  createHmac,
  randomBytes,
  timingSafeEqual,
} from "node:crypto";

import { deriveKey } from "@/lib/keys";

export const MOBILE_INTERNAL_PATH = "/api/internal/mobile/v1/unit-regeneration";
export const MOBILE_DOCUMENT_PATH = "/api/internal/mobile/v1/document-change";
export const MOBILE_AI_PATH = "/api/internal/mobile/v1/document-ai";
export const MOBILE_READ_PATH = "/api/internal/mobile/v1/application-read";
export const MOBILE_DRAFT_PATH = "/api/internal/mobile/v1/reply-draft";
export const MOBILE_REPLY_PATH = "/api/internal/mobile/v1/reply";
export const MOBILE_INTERVIEW_PATH = "/api/internal/mobile/v1/interview";
export const MOBILE_REVIEW_PATH = "/api/internal/mobile/v1/agent-review";
export const MOBILE_SEARCH_PATH = "/api/internal/mobile/v1/position-search";
const MAX_BODY_BYTES = 64 * 1024;
export const MOBILE_INTERNAL_SKEW_SECONDS = 30;
const ERROR_MESSAGE = "Invalid mobile internal authentication";

export class MobileInternalAuthError extends Error {
  constructor() {
    super(ERROR_MESSAGE);
    this.name = "MobileInternalAuthError";
  }
}

export type MobileInternalRequest = {
  method: string;
  path: string;
  timestamp: number;
  nonce: string;
  authorization: string;
  body: Uint8Array;
};

export function createMobileInternalNonce(): string {
  return randomBytes(18).toString("base64url");
}

export function signMobileInternalRequest(
  request: MobileInternalRequest,
  secret?: string,
): string {
  validateRequest(request);
  return signatureFor(request, secret);
}

export function verifyMobileInternalRequest(
  request: MobileInternalRequest,
  signature: string,
  now = Date.now(),
  secret?: string,
): void {
  validateRequest(request);
  const skew = Math.abs(Math.floor(now / 1000) - request.timestamp);
  if (skew > MOBILE_INTERNAL_SKEW_SECONDS) throw new MobileInternalAuthError();
  if (!/^[A-Za-z0-9_-]{43}$/.test(signature)) {
    throw new MobileInternalAuthError();
  }
  const actual = Buffer.from(signature, "base64url");
  const expected = Buffer.from(signatureFor(request, secret), "base64url");
  if (actual.length !== 32 || !timingSafeEqual(actual, expected)) {
    throw new MobileInternalAuthError();
  }
}

function signatureFor(request: MobileInternalRequest, secret?: string): string {
  return createHmac("sha256", deriveKey("mobile-internal", secret))
    .update(canonicalRequest(request))
    .digest("base64url");
}

function canonicalRequest(request: MobileInternalRequest): string {
  return [
    "dossier-mobile-internal-v1",
    "dossier-go",
    "dossier-next",
    request.method,
    request.path,
    String(request.timestamp),
    request.nonce,
    sha256(request.body),
    sha256(Buffer.from(request.authorization, "utf8")),
  ].join("\n");
}

function sha256(value: Uint8Array): string {
  return createHash("sha256").update(value).digest("hex");
}

function validateRequest(request: MobileInternalRequest): void {
  if (request.method !== "POST" || ![MOBILE_INTERNAL_PATH, MOBILE_DOCUMENT_PATH, MOBILE_AI_PATH, MOBILE_READ_PATH, MOBILE_DRAFT_PATH, MOBILE_REPLY_PATH, MOBILE_INTERVIEW_PATH, MOBILE_REVIEW_PATH, MOBILE_SEARCH_PATH].includes(request.path)) {
    throw new MobileInternalAuthError();
  }
  if (!Number.isSafeInteger(request.timestamp) || request.timestamp <= 0) {
    throw new MobileInternalAuthError();
  }
  if (!/^[A-Za-z0-9_-]{24}$/.test(request.nonce)) {
    throw new MobileInternalAuthError();
  }
  if (Buffer.from(request.nonce, "base64url").length !== 18) {
    throw new MobileInternalAuthError();
  }
  if (
    request.authorization.length === 0 ||
    request.authorization.length > 4096 ||
    request.body.length > MAX_BODY_BYTES
  ) {
    throw new MobileInternalAuthError();
  }
}
