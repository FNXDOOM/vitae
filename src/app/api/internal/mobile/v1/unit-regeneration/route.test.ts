import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { DocumentKind, JobStatus } from "@/generated/prisma/enums";
import { StartUnitRegenerationError } from "@/lib/jobs/regenerate-command";
import { UnitRegenerationStatusError } from "@/lib/jobs/regenerate-status";
import {
  MOBILE_INTERNAL_PATH,
  signMobileInternalRequest,
} from "@/lib/mobile-internal-auth";

const mocks = vi.hoisted(() => ({
  verifyHmac: vi.fn(),
  verifyToken: vi.fn(),
  start: vi.fn(),
  status: vi.fn(),
  provider: vi.fn(),
}));

vi.mock("@/lib/env", () => ({
  env: {
    DOSSIER_SECRET: "a".repeat(32),
    DOSSIER_PASSWORD: "argon2id:m=19456,t=2,p=1:c2FsdA:aGFzaA",
    DATABASE_URL: "file:/tmp/dossier-route-test.db",
  },
}));
vi.mock("@/lib/mobile-internal-auth", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/mobile-internal-auth")>();
  mocks.verifyHmac.mockImplementation(actual.verifyMobileInternalRequest);
  return { ...actual, verifyMobileInternalRequest: mocks.verifyHmac };
});
vi.mock("@/lib/connector/personal-tokens", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/connector/personal-tokens")>()),
  verifyPersonalToken: mocks.verifyToken,
}));
vi.mock("@/lib/jobs/regenerate-command", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/jobs/regenerate-command")>()),
  startUnitRegeneration: mocks.start,
}));
vi.mock("@/lib/jobs/regenerate-status", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/jobs/regenerate-status")>()),
  getUnitRegenerationStatus: mocks.status,
}));
vi.mock("@/lib/ai", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/ai")>()),
  getAiProvider: mocks.provider,
}));

const { POST } = await import("./route");

const SECRET = "a".repeat(32);
const NOW = 1_790_510_400_000;
const TOKEN = `dossier_pat_${"a".repeat(43)}`;
const OTHER_TOKEN = `dossier_pat_${"b".repeat(43)}`;
const REVISION = "2026-12-20T10:15:30.123Z";
const PROJECTION = {
  jobId: "job-1",
  status: JobStatus.QUEUED,
  step: null,
  error: null,
  jobRevision: "2026-12-20T10:16:30.123Z",
  retryable: false,
  outcomeUnknown: false,
  documentRevision: REVISION,
  currentLatestVersion: null,
  outcome: null,
};

let nonceCounter = 0;
function nextNonce(): string {
  const value = Buffer.alloc(18);
  value.writeUInt32BE(++nonceCounter, 14);
  return value.toString("base64url");
}

function nonceCache(): Map<string, number> {
  return (globalThis as unknown as {
    dossierMobileInternalNonceReplay: Map<string, number>;
  }).dossierMobileInternalNonceReplay;
}

function startBody(overrides: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    operation: "start",
    profileId: "first",
    applicationId: "app-1",
    kind: DocumentKind.RESUME,
    unitId: "summary",
    expectedDocumentRevision: REVISION,
    idempotencyKey: "request-00000001",
    ...overrides,
  };
}

function statusBody(overrides: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    operation: "status",
    profileId: "first",
    applicationId: "app-1",
    kind: DocumentKind.RESUME,
    unitId: "summary",
    jobId: "job-1",
    ...overrides,
  };
}

type RequestOptions = {
  body?: unknown;
  path?: string;
  token?: string;
  authorization?: string;
  timestamp?: number;
  nonce?: string;
  signature?: string;
  contentType?: string | null;
  method?: string;
  cookie?: string;
};

function signedRequest(options: RequestOptions = {}): Request {
  const body = options.body === undefined
    ? Buffer.from(JSON.stringify(startBody()))
    : options.body instanceof Uint8Array
      ? Buffer.from(options.body)
      : Buffer.from(typeof options.body === "string" ? options.body : JSON.stringify(options.body));
  const method = options.method ?? "POST";
  const path = options.path ?? MOBILE_INTERNAL_PATH;
  const timestamp = options.timestamp ?? Math.floor(Date.now() / 1000);
  const nonce = options.nonce ?? nextNonce();
  const authorization = options.authorization ?? `Bearer ${options.token ?? TOKEN}`;
  const signature = options.signature ?? signMobileInternalRequest(
    { method, path, timestamp, nonce, authorization, body },
    SECRET,
  );
  const headers = new Headers({
    "content-type": options.contentType === undefined ? "application/json; charset=utf-8" : options.contentType ?? "",
    authorization,
    "x-dossier-internal-timestamp": String(timestamp),
    "x-dossier-internal-nonce": nonce,
    "x-dossier-internal-signature": signature,
  });
  if (options.contentType === null) headers.delete("content-type");
  if (options.cookie) headers.set("cookie", options.cookie);
  return new Request(`http://localhost${path}`, { method, headers, body });
}

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(NOW);
  vi.stubEnv("DOSSIER_MOBILE_INTERNAL", "true");
  nonceCounter = 0;
  nonceCache().clear();
  mocks.verifyHmac.mockClear();
  mocks.verifyToken.mockReset().mockResolvedValue({ id: "token-1", name: "Mobile", readOnly: false });
  mocks.start.mockReset().mockResolvedValue({ jobId: "job-1", created: true, replayed: false });
  mocks.status.mockReset().mockResolvedValue(PROJECTION);
  mocks.provider.mockReset();
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllEnvs();
});

describe("POST internal unit regeneration gate and authentication", () => {
  it("is absent unless the environment value is exactly true and does no work while disabled", async () => {
    for (const value of [undefined, "", "false", "TRUE", " true", "1"]) {
      vi.stubEnv("DOSSIER_MOBILE_INTERNAL", value);
      mocks.verifyHmac.mockClear();
      mocks.verifyToken.mockClear();
      mocks.start.mockClear();
      mocks.status.mockClear();
      mocks.provider.mockClear();
      const response = await POST(signedRequest({ contentType: "text/plain" }));
      expect(response.status).toBe(404);
      expect(await response.text()).toBe("");
      expect(mocks.verifyHmac).not.toHaveBeenCalled();
      expect(mocks.verifyToken).not.toHaveBeenCalled();
      expect(mocks.start).not.toHaveBeenCalled();
      expect(mocks.status).not.toHaveBeenCalled();
      expect(mocks.provider).not.toHaveBeenCalled();
    }
  });

  it("rejects an altered raw body, path, credential, timestamp, nonce and signature", async () => {
    const body = Buffer.from(JSON.stringify(startBody()));
    const timestamp = Math.floor(NOW / 1000);
    const nonce = nextNonce();
    const authorization = `Bearer ${TOKEN}`;
    const signature = signMobileInternalRequest(
      { method: "POST", path: MOBILE_INTERNAL_PATH, timestamp, nonce, authorization, body },
      SECRET,
    );
    const alteredSignature = `${signature[0] === "A" ? "B" : "A"}${signature.slice(1)}`;
    const requests = [
      signedRequest({ body: Buffer.from(JSON.stringify(startBody({ unitId: "experience:e1" }))), timestamp, nonce, signature }),
      signedRequest({ body, path: "/api/internal/mobile/v1/other", timestamp, nonce, signature }),
      signedRequest({ body, token: OTHER_TOKEN, timestamp, nonce, signature }),
      signedRequest({ body, timestamp: timestamp + 1, nonce, signature }),
      signedRequest({ body, timestamp, nonce: nextNonce(), signature }),
      signedRequest({ body, timestamp, nonce, signature: alteredSignature }),
    ];

    for (const request of requests) {
      const response = await POST(request);
      expect(response.status).toBe(401);
      expect(await response.json()).toEqual({ error: "The regeneration request could not be completed." });
    }
    expect(mocks.verifyHmac).toHaveBeenCalledTimes(requests.length);
    expect(mocks.verifyToken).not.toHaveBeenCalled();
    expect(mocks.start).not.toHaveBeenCalled();
    expect(mocks.status).not.toHaveBeenCalled();
  });

  it("rejects stale timestamps and never substitutes a browser cookie for the bearer", async () => {
    const stale = await POST(signedRequest({ timestamp: Math.floor(NOW / 1000) - 31 }));
    expect(stale.status).toBe(401);

    mocks.verifyToken.mockResolvedValue(null);
    const cookieOnly = await POST(signedRequest({
      authorization: "Basic browser-cookie",
      cookie: "dossier_session=valid-looking-browser-session",
    }));
    expect(cookieOnly.status).toBe(401);
    expect(mocks.verifyToken).toHaveBeenCalledWith(undefined);
    expect(mocks.start).not.toHaveBeenCalled();
    expect(mocks.status).not.toHaveBeenCalled();
  });

  it("maps an unverified, revoked, expired or wrong-fingerprint token to generic auth failure", async () => {
    mocks.verifyToken.mockResolvedValue(null);
    const response = await POST(signedRequest());
    expect(response.status).toBe(401);
    expect(mocks.start).not.toHaveBeenCalled();
    expect(mocks.status).not.toHaveBeenCalled();
    expect(mocks.provider).not.toHaveBeenCalled();
  });

  it("replays a credential+nonce only once, while the same nonce for another credential is independent", async () => {
    const nonce = nextNonce();
    const first = await POST(signedRequest({ nonce }));
    const replay = await POST(signedRequest({ nonce }));
    expect(first.status).toBe(202);
    expect(replay.status).toBe(409);
    expect(mocks.start).toHaveBeenCalledTimes(1);

    mocks.verifyToken.mockImplementation(async (token: string) => ({
      id: token === TOKEN ? "token-1" : "token-2",
      name: "Mobile",
      readOnly: false,
    }));
    const other = await POST(signedRequest({ nonce, token: OTHER_TOKEN }));
    expect(other.status).toBe(202);
    expect(mocks.start).toHaveBeenCalledTimes(2);
  });

  it("retains a nonce through the signature's full validity window, including second rounding", async () => {
    const nonce = nextNonce();
    const timestamp = Math.floor(NOW / 1000) + 30;
    const first = await POST(signedRequest({ nonce, timestamp }));
    expect(first.status).toBe(202);

    vi.setSystemTime(NOW + 60_000);
    const boundary = await POST(signedRequest({ nonce, timestamp }));
    expect(boundary.status).toBe(409);

    vi.setSystemTime(NOW + 60_999);
    const rounded = await POST(signedRequest({ nonce, timestamp }));
    expect(rounded.status).toBe(409);

    vi.setSystemTime(NOW + 61_000);
    const expired = await POST(signedRequest({ nonce, timestamp }));
    expect(expired.status).toBe(401);
    expect(mocks.start).toHaveBeenCalledTimes(1);
  });

  it("revalidates after token verification crosses the nonce expiry", async () => {
    const nonce = nextNonce();
    const timestamp = Math.floor(NOW / 1000) + 30;
    const first = await POST(signedRequest({ nonce, timestamp }));
    expect(first.status).toBe(202);

    vi.setSystemTime(NOW + 60_999);
    let markTokenStarted!: () => void;
    const tokenStarted = new Promise<void>((resolve) => { markTokenStarted = resolve; });
    let releaseToken!: () => void;
    const tokenGate = new Promise<void>((resolve) => { releaseToken = resolve; });
    mocks.verifyToken.mockImplementationOnce(async () => {
      markTokenStarted();
      await tokenGate;
      return { id: "token-1", name: "Mobile", readOnly: false };
    });

    const pending = POST(signedRequest({ nonce, timestamp }));
    await tokenStarted;
    vi.setSystemTime(NOW + 61_001);
    releaseToken();
    const replay = await pending;
    expect(replay.status).toBe(401);
    expect(mocks.start).toHaveBeenCalledTimes(1);
  });

  it("revalidates when a concurrent request purges the tombstone", async () => {
    const nonce = nextNonce();
    const timestamp = Math.floor(NOW / 1000) + 30;
    const first = await POST(signedRequest({ nonce, timestamp }));
    expect(first.status).toBe(202);

    vi.setSystemTime(NOW + 60_999);
    let markTokenStarted!: () => void;
    const tokenStarted = new Promise<void>((resolve) => { markTokenStarted = resolve; });
    let releaseToken!: () => void;
    const tokenGate = new Promise<void>((resolve) => { releaseToken = resolve; });
    mocks.verifyToken.mockImplementationOnce(async () => {
      markTokenStarted();
      await tokenGate;
      return { id: "token-1", name: "Mobile", readOnly: false };
    });

    const pending = POST(signedRequest({ nonce, timestamp }));
    await tokenStarted;
    vi.setSystemTime(NOW + 61_001);
    const purging = await POST(signedRequest({
      nonce: nextNonce(),
      timestamp: Math.floor((NOW + 61_001) / 1000),
    }));
    expect(purging.status).toBe(202);

    releaseToken();
    const replay = await pending;
    expect(replay.status).toBe(401);
    expect(mocks.start).toHaveBeenCalledTimes(2);
  });

  it("purges 60-second nonce entries and fails closed at 1024 entries", async () => {
    const cache = nonceCache();
    for (let index = 0; index < 1024; index++) {
      cache.set(JSON.stringify(["another-token", `nonce-${index}`]), NOW + 60_000);
    }
    const full = await POST(signedRequest({ body: "{" }));
    expect(full.status).toBe(409);
    expect(cache.size).toBe(1024);
    expect(mocks.start).not.toHaveBeenCalled();

    vi.setSystemTime(NOW + 60_001);
    const purged = await POST(signedRequest({ body: "{" }));
    expect(purged.status).toBe(400);
    expect(cache.size).toBe(1);
  });
});

describe("POST internal unit regeneration validation and commands", () => {
  it("starts with the verified token scope and returns a scoped projection and Location", async () => {
    const response = await POST(signedRequest());
    expect(response.status).toBe(202);
    expect(await response.json()).toEqual(PROJECTION);
    expect(response.headers.get("location")).toBe(`${MOBILE_INTERNAL_PATH}?jobId=job-1`);
    expect(response.headers.get("idempotency-replayed")).toBeNull();
    expect(response.headers.get("cache-control")).toBe("no-store");
    expect(mocks.verifyToken).toHaveBeenCalledWith(TOKEN);
    expect(mocks.start).toHaveBeenCalledWith({
      applicationId: "app-1",
      document: DocumentKind.RESUME,
      unitId: "summary",
      mobileScope: { profileId: "first", tokenId: "token-1", documentRevision: REVISION },
      idempotencyKey: "request-00000001",
      operationName: undefined,
    });
    expect(mocks.status).toHaveBeenCalledWith({
      profileId: "first",
      applicationId: "app-1",
      kind: DocumentKind.RESUME,
      unitId: "summary",
      jobId: "job-1",
      tokenId: "token-1",
    });
    expect(mocks.provider).not.toHaveBeenCalled();
  });

  it("uses 200 for replay and compatible dedup, marking only a durable replay", async () => {
    mocks.start
      .mockResolvedValueOnce({ jobId: "job-1", created: false, replayed: true })
      .mockResolvedValueOnce({ jobId: "job-1", created: false, replayed: false });
    const replay = await POST(signedRequest());
    const compatible = await POST(signedRequest());
    expect(replay.status).toBe(200);
    expect(replay.headers.get("idempotency-replayed")).toBe("true");
    expect(compatible.status).toBe(200);
    expect(compatible.headers.get("idempotency-replayed")).toBeNull();
  });

  it("allows read-only status but denies read-only start before command or provider work", async () => {
    mocks.verifyToken.mockResolvedValue({ id: "token-1", name: "Read only", readOnly: true });
    const status = await POST(signedRequest({ body: statusBody() }));
    expect(status.status).toBe(200);
    expect(await status.json()).toEqual(PROJECTION);
    expect(mocks.status).toHaveBeenCalledTimes(1);
    expect(mocks.start).not.toHaveBeenCalled();

    const start = await POST(signedRequest());
    expect(start.status).toBe(401);
    expect(mocks.start).not.toHaveBeenCalled();
    expect(mocks.provider).not.toHaveBeenCalled();
  });

  it("rejects malformed JSON, wrong media types, unknown fields and oversize bodies", async () => {
    for (const request of [
      signedRequest({ body: "{" }),
      signedRequest({ body: startBody({ jobId: "not-allowed" }) }),
      signedRequest({ body: statusBody({ expectedDocumentRevision: REVISION }) }),
      signedRequest({ body: startBody({ attemptRevision: 1 }) }),
      signedRequest({ body: startBody({ operationName: "another-operation" }) }),
      signedRequest({ body: { operation: "retry" } }),
    ]) {
      expect((await POST(request)).status).toBe(400);
    }
    expect((await POST(signedRequest({ contentType: "text/plain" }))).status).toBe(400);
    expect((await POST(signedRequest({ contentType: null }))).status).toBe(400);

    mocks.verifyHmac.mockClear();
    const oversize = new Request(`http://localhost${MOBILE_INTERNAL_PATH}`, {
      method: "POST",
      headers: {
        "content-type": "application/json",
        authorization: `Bearer ${TOKEN}`,
        "x-dossier-internal-timestamp": String(Math.floor(NOW / 1000)),
        "x-dossier-internal-nonce": nextNonce(),
        "x-dossier-internal-signature": "A".repeat(43),
      },
      body: new Uint8Array(64 * 1024 + 1),
    });
    expect((await POST(oversize)).status).toBe(400);
    expect(mocks.verifyHmac).not.toHaveBeenCalled();
    expect(mocks.start).not.toHaveBeenCalled();
    expect(mocks.status).not.toHaveBeenCalled();
  });

  it("maps expected command, status and unexpected failures without exposing their messages", async () => {
    const commandCases = [
      ["invalid", 400],
      ["unauthorized", 401],
      ["not-found", 404],
      ["conflict", 409],
      ["expired", 410],
    ] as const;
    for (const [code, status] of commandCases) {
      mocks.start.mockRejectedValueOnce(new StartUnitRegenerationError(code, "sensitive command detail"));
      const response = await POST(signedRequest());
      expect(response.status).toBe(status);
      expect(await response.json()).toEqual({ error: "The regeneration request could not be completed." });
    }

    mocks.status.mockRejectedValueOnce(new UnitRegenerationStatusError("not-found"));
    expect((await POST(signedRequest({ body: statusBody() }))).status).toBe(404);
    mocks.status.mockRejectedValueOnce(new UnitRegenerationStatusError("malformed-result"));
    expect((await POST(signedRequest({ body: statusBody() }))).status).toBe(500);
    mocks.status.mockRejectedValueOnce(new Error("raw result and unit text"));
    const unexpected = await POST(signedRequest({ body: statusBody() }));
    expect(unexpected.status).toBe(500);
    expect(await unexpected.json()).toEqual({ error: "The regeneration request could not be completed." });
  });
});
