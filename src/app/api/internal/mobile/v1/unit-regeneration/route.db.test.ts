import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { Prisma } from "@/generated/prisma/client";
import { installAttempts } from "@/test/mobile-attempts";
import { DocumentKind, JobStatus, VersionCause } from "@/generated/prisma/enums";
import {
  createPersonalToken,
  revokePersonalToken,
} from "@/lib/connector/personal-tokens";
import { mobileOperationHash, startUnitRegeneration } from "@/lib/jobs/regenerate-command";
import { regenerateUnitJob } from "@/lib/jobs/regenerate-unit";
import { OUTCOME_UNKNOWN } from "@/lib/jobs/runner";
import {
  createMobileInternalNonce,
  MOBILE_DOCUMENT_PATH,
  MOBILE_INTERNAL_PATH,
  signMobileInternalRequest,
} from "@/lib/mobile-internal-auth";
import {
  createTestClient,
  resetDatabase,
  TEST_PROFILE_ID,
  testDatabaseUrl,
  testsUseSqlite,
} from "@/test/db";

const db = vi.hoisted(() => ({ client: undefined as ReturnType<typeof createTestClient> | undefined }));
vi.mock("@/lib/prisma", async () => {
  const { createTestClient } = await import("@/test/db");
  db.client = createTestClient();
  return { prisma: db.client };
});
const queue = vi.hoisted(() => ({ enqueueJob: vi.fn() }));
vi.mock("@/lib/jobs/runner", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/jobs/runner")>()),
  enqueueJob: queue.enqueueJob,
}));
const secrets = vi.hoisted(() => ({
  password: "argon2id:m=19456,t=2,p=1:c2FsdA:aGFzaA",
}));
vi.mock("@/lib/env", () => ({
  env: {
    DOSSIER_SECRET: "s".repeat(40),
    get DOSSIER_PASSWORD() { return secrets.password; },
    DATABASE_URL: process.env.DATABASE_URL,
  },
}));

vi.mock("@/lib/jobs/zip-pdfs", () => ({ removeOldZips: async () => {} }));
const { sweepFinishedJobs } = await import("@/lib/jobs/retention");
const { POST } = await import("./route");
const { POST: change } = await import("../document-change/route");

const prisma = () => db.client!;
const SECRET = "s".repeat(40);
const DEFAULT_PASSWORD = "argon2id:m=19456,t=2,p=1:c2FsdA:aGFzaA";
const DATABASE_URL = testDatabaseUrl();
const REVISED_AT = new Date("2026-12-20T10:15:30.123Z");
const REVISION = REVISED_AT.toISOString();
const UNITS = [
  { id: "summary", label: "Summary", text: "UNIT_TEXT_SECRET" },
  { id: "experience:e1", label: "Northwind role", text: "EXPERIENCE_TEXT_SECRET" },
];
const WHERE_DOCUMENT = {
  applicationId_kind: { applicationId: "app-1", kind: DocumentKind.RESUME },
};
const GENERIC_ERROR = { error: "The regeneration request could not be completed." };

type TokenFixture = Awaited<ReturnType<typeof createPersonalToken>>;
let writer!: TokenFixture;
let reader!: TokenFixture;

function nonceCache(): Map<string, number> {
  return (globalThis as unknown as {
    dossierMobileInternalNonceReplay: Map<string, number>;
  }).dossierMobileInternalNonceReplay;
}

async function createMobileRequestTable(): Promise<void> {
  const timestamp = testsUseSqlite() ? "DATETIME" : "TIMESTAMP(3)";
  await prisma().$executeRawUnsafe(`CREATE TABLE IF NOT EXISTS "MobileRequest" (
    "key" TEXT PRIMARY KEY,
    "tokenId" TEXT NOT NULL,
    "operation" TEXT NOT NULL,
    "resourceId" TEXT NOT NULL,
    "createdAt" ${timestamp} NOT NULL
  )`);
}

function mobileRequests() {
  return prisma().$queryRaw<{ key: string; tokenId: string; operation: string; resourceId: string }[]>`
    SELECT "key", "tokenId", "operation", "resourceId" FROM "MobileRequest"
  `;
}

function startBody(overrides: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    operation: "start",
    profileId: TEST_PROFILE_ID,
    applicationId: "app-1",
    kind: DocumentKind.RESUME,
    unitId: "summary",
    expectedDocumentRevision: REVISION,
    idempotencyKey: "request-00000001",
    ...overrides,
  };
}

function statusBody(jobId: string, overrides: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    operation: "status",
    profileId: TEST_PROFILE_ID,
    applicationId: "app-1",
    kind: DocumentKind.RESUME,
    unitId: "summary",
    jobId,
    ...overrides,
  };
}

function signedRawRequest(
  raw: string | Uint8Array,
  token = writer.token,
  nonce = createMobileInternalNonce(),
  path = MOBILE_INTERNAL_PATH,
): Request {
  const body = typeof raw === "string" ? Buffer.from(raw) : Buffer.from(raw);
  const timestamp = Math.floor(Date.now() / 1000);
  const authorization = `Bearer ${token}`;
  const signature = signMobileInternalRequest(
    { method: "POST", path, timestamp, nonce, authorization, body },
    SECRET,
  );
  return new Request(`http://localhost${path}`, {
    method: "POST",
    headers: {
      "content-type": "application/json",
      authorization,
      "x-dossier-internal-timestamp": String(timestamp),
      "x-dossier-internal-nonce": nonce,
      "x-dossier-internal-signature": signature,
    },
    body,
  });
}

function signedRequest(
  body: unknown,
  token = writer.token,
  nonce = createMobileInternalNonce(),
): Request {
  return signedRawRequest(JSON.stringify(body), token, nonce);
}

async function createJob(): Promise<string> {
  const response = await POST(signedRequest(startBody()));
  expect(response.status).toBe(202);
  const projection = await response.json() as { jobId: string };
  return projection.jobId;
}

async function expectGeneric(response: Response, status: number): Promise<void> {
  expect(response.status).toBe(status);
  expect(await response.json()).toEqual(GENERIC_ERROR);
}

beforeEach(async () => {
  secrets.password = DEFAULT_PASSWORD;
  vi.stubEnv("DOSSIER_MOBILE_INTERNAL", "true");
  vi.stubEnv("DATABASE_URL", DATABASE_URL);
  queue.enqueueJob.mockReset();
  nonceCache().clear();
  await resetDatabase(prisma());
  await createMobileRequestTable();
  await installAttempts(prisma());
  await prisma().application.create({
    data: {
      id: "app-1",
      profileId: TEST_PROFILE_ID,
      documents: {
        create: [{ kind: DocumentKind.RESUME, units: UNITS, updatedAt: REVISED_AT }],
      },
    },
  });
  writer = await createPersonalToken({ name: "Mobile writer", readOnly: false, expiry: null });
  reader = await createPersonalToken({ name: "Mobile reader", readOnly: true, expiry: null });
});

afterEach(() => {
  vi.unstubAllEnvs();
  secrets.password = DEFAULT_PASSWORD;
});

afterAll(async () => {
  await prisma().$executeRawUnsafe(`DROP TABLE IF EXISTS "MobileRegenerationAttempt"`);
  await prisma().$executeRawUnsafe(`DROP TABLE IF EXISTS "MobileRequest"`);
  await prisma().$disconnect();
});

describe("signed document changes", () => {
  const request = (body: unknown, token = writer.token) =>
    signedRawRequest(JSON.stringify(body), token, createMobileInternalNonce(), MOBILE_DOCUMENT_PATH);
  async function payload() {
    const doc = await prisma().document.findUniqueOrThrow({
      where: WHERE_DOCUMENT, include: { application: true, versions: { orderBy: { createdAt: "desc" } } },
    });
    return {
      profileId: TEST_PROFILE_ID, applicationId: "app-1", documentId: doc.id, kind: "RESUME",
      expectedApplicationRevision: doc.application.updatedAt.toISOString(), expectedDocumentRevision: doc.updatedAt.toISOString(),
      expectedLatestVersionId: doc.versions[0]?.id ?? null, idempotencyKey: "document-change-01",
      change: { operation: "edit", unitId: "summary", expected: UNITS[0].text, text: "Private edit" },
    };
  }
  it("requires explicit enablement, the exact signed path and a writable bearer", async () => {
    const body = await payload();
    vi.stubEnv("DOSSIER_MOBILE_DOCUMENT_WRITES", "false");
    expect((await change(request(body))).status).toBe(404);
    vi.stubEnv("DOSSIER_MOBILE_DOCUMENT_WRITES", "true");
    expect((await change(signedRequest(body))).status).toBe(401);
    expect((await POST(request(body))).status).toBe(401);
    expect((await change(request(body, reader.token))).status).toBe(401);
    expect((await change(request({ ...body, tokenId: writer.view.id }))).status).toBe(400);
    expect(await mobileRequests()).toEqual([]);
  });
  it("commits one edit and one restore across retries and rejects key reuse", async () => {
    vi.stubEnv("DOSSIER_MOBILE_DOCUMENT_WRITES", "true");
    const body = await payload();
    const responses = await Promise.all([change(request(body)), change(request(body))]);
    expect(responses.map((r) => r.status)).toEqual([200, 200]);
    expect(responses.filter((r) => r.headers.get("idempotency-replayed") === "true")).toHaveLength(1);
    for (const response of responses) {
      expect(await response.json()).toStrictEqual({ applied: true });
      expect(response.headers.get("cache-control")).toBe("no-store");
    }
    const versions = await prisma().documentVersion.findMany({ orderBy: { createdAt: "asc" } });
    expect(versions).toHaveLength(2);
    expect((await change(request({ ...body, change: { ...body.change, text: "Different" } }))).status).toBe(409);
    const restore = { ...await payload(), idempotencyKey: "document-change-02", change: { operation: "restore", versionId: versions[0].id } };
    expect((await change(request(restore))).status).toBe(200);
    nonceCache().clear();
    for (const old of [body, restore]) expect((await change(request(old))).headers.get("idempotency-replayed")).toBe("true");
    expect(await prisma().documentVersion.count()).toBe(3);
    expect((await prisma().document.findUniqueOrThrow({ where: WHERE_DOCUMENT })).units).toEqual(UNITS);
    const receipts = await mobileRequests();
    expect(receipts).toHaveLength(2);
    expect(JSON.stringify(receipts)).not.toMatch(/Private edit|UNIT_TEXT_SECRET|document-change-0/);
    await sweepFinishedJobs(new Date(), 24);
    expect(await mobileRequests()).toHaveLength(2);
    await revokePersonalToken(writer.view.id);
    expect((await change(request(body))).status).toBe(401);
    await sweepFinishedJobs(new Date(), 24);
    expect(await mobileRequests()).toHaveLength(0);
  });
  it("rolls back a failed edit and rejects reuse of an accepted nonce", async () => {
    vi.stubEnv("DOSSIER_MOBILE_DOCUMENT_WRITES", "true");
    const body = await payload();
    const invalid = request({ ...body, change: { ...body.change, expected: "stale" } });
    const replay = invalid.clone();
    expect((await change(invalid)).status).toBe(409);
    expect((await change(replay)).status).toBe(409);
    expect(await mobileRequests()).toEqual([]);
    expect((await change(request(body))).status).toBe(200);
  });
});

describe("internal unit regeneration with SQLite/PostgreSQL rows", () => {
  it("returns 410 for an expired key and 409 for a changed payload after the job sweep", async () => {
    const jobId = await createJob();
    await prisma().job.update({
      where: { id: jobId },
      data: { status: "FAILED", finishedAt: new Date(Date.now() - 48 * 3600_000) },
    });
    expect(await sweepFinishedJobs(new Date(), 24)).toBe(1);
    await expectGeneric(await POST(signedRequest(startBody())), 410);
    await expectGeneric(await POST(signedRequest(startBody({ unitId: "experience:e1" }))), 409);
    await expectGeneric(await POST(signedRequest(statusBody(jobId))), 404);
    expect(await mobileRequests()).toHaveLength(1);
    expect(queue.enqueueJob).toHaveBeenCalledTimes(1);
  });

  it("starts and reads a real scoped job with the verified token id", async () => {
    const started = await POST(signedRequest(startBody()));
    expect(started.status).toBe(202);
    const projection = await started.json() as Record<string, unknown>;
    expect(projection).toMatchObject({
      jobId: expect.any(String),
      status: JobStatus.QUEUED,
      step: null,
      error: null,
      retryable: false,
      outcomeUnknown: false,
      documentRevision: REVISION,
      currentLatestVersion: null,
      outcome: null,
    });
    expect(started.headers.get("location")).toBe(
      `${MOBILE_INTERNAL_PATH}?jobId=${encodeURIComponent(String(projection.jobId))}`,
    );
    expect(started.headers.get("idempotency-replayed")).toBeNull();
    const jobId = String(projection.jobId);
    const job = await prisma().job.findUniqueOrThrow({ where: { id: jobId } });
    expect(job.input).toMatchObject({
      applicationId: "app-1",
      document: DocumentKind.RESUME,
      unitId: "summary",
      from: UNITS[0].text,
      mobileScope: { profileId: TEST_PROFILE_ID, tokenId: writer.view.id, documentRevision: REVISION },
    });
    expect(await mobileRequests()).toEqual([
      {
        key: expect.any(String),
        tokenId: writer.view.id,
        operation: expect.any(String),
        resourceId: jobId,
      },
    ]);
    expect(queue.enqueueJob).toHaveBeenCalledTimes(1);
    expect(queue.enqueueJob).toHaveBeenCalledWith(regenerateUnitJob, jobId);

    const status = await POST(signedRequest(statusBody(jobId)));
    expect(status.status).toBe(200);
    expect(await status.json()).toEqual(projection);
  });

  it("rejects HMAC nonce replay and uses MobileRequest as the durable write-replay backstop", async () => {
    const raw = JSON.stringify(startBody());
    const nonce = createMobileInternalNonce();
    const first = await POST(signedRawRequest(raw, writer.token, nonce));
    expect(first.status).toBe(202);
    const replayedNonce = await POST(signedRawRequest(raw, writer.token, nonce));
    await expectGeneric(replayedNonce, 409);
    expect(await prisma().job.count()).toBe(1);

    // Simulate a restarted process and a document that has since moved on.
    nonceCache().clear();
    await prisma().document.update({
      where: WHERE_DOCUMENT,
      data: { units: [{ ...UNITS[0], text: "Changed while away" }, UNITS[1]] },
    });
    const durable = await POST(signedRawRequest(raw));
    expect(durable.status).toBe(200);
    expect(durable.headers.get("idempotency-replayed")).toBe("true");
    expect(await prisma().job.count()).toBe(1);
    expect(await mobileRequests()).toHaveLength(1);
    expect(queue.enqueueJob).toHaveBeenCalledTimes(1);
  });

  it("denies a read-only start but allows status for the same previously writable token", async () => {
    const jobId = await createJob();
    await prisma().personalToken.update({
      where: { id: writer.view.id },
      data: { readOnly: true },
    });

    await expectGeneric(
      await POST(signedRequest(startBody({ idempotencyKey: "request-00000002" }))),
      401,
    );
    const status = await POST(signedRequest(statusBody(jobId)));
    expect(status.status).toBe(200);
    expect(await prisma().job.count()).toBe(1);
    expect(queue.enqueueJob).toHaveBeenCalledTimes(1);
  });

  it("rejects revoked, expired and wrong-fingerprint personal tokens", async () => {
    const revoked = await createPersonalToken({ name: "Revoked", readOnly: false, expiry: null });
    await revokePersonalToken(revoked.view.id);
    await expectGeneric(await POST(signedRequest(startBody(), revoked.token)), 401);

    const expired = await createPersonalToken({ name: "Expired", readOnly: false, expiry: 30 });
    await prisma().personalToken.update({
      where: { id: expired.view.id },
      data: { expiresAt: new Date(Date.now() - 1000) },
    });
    await expectGeneric(await POST(signedRequest(startBody(), expired.token)), 401);

    const wrongFingerprint = await createPersonalToken({ name: "Old password", readOnly: false, expiry: null });
    secrets.password = "argon2id:m=19456,t=2,p=1:c2FsdA:bmV3";
    await expectGeneric(await POST(signedRequest(startBody(), wrongFingerprint.token)), 401);
    expect(await prisma().job.count()).toBe(0);
    expect(queue.enqueueJob).not.toHaveBeenCalled();
  });

  it("returns the same 404 for missing, cross-profile, kind, unit, application and token scope", async () => {
    const jobId = await createJob();
    const bodies = [
      statusBody("missing-job"),
      statusBody(jobId, { profileId: "another-profile" }),
      statusBody(jobId, { applicationId: "app-2" }),
      statusBody(jobId, { kind: DocumentKind.COVER_LETTER }),
      statusBody(jobId, { unitId: "experience:e1" }),
    ];
    for (const body of bodies) {
      await expectGeneric(await POST(signedRequest(body)), 404);
    }
    await expectGeneric(await POST(signedRequest(statusBody(jobId), reader.token)), 404);
  });

  it("rechecks current archive, review and profile visibility on every status read", async () => {
    const jobId = await createJob();
    await prisma().application.update({
      where: { id: "app-1" },
      data: { archivedAt: new Date() },
    });
    await expectGeneric(await POST(signedRequest(statusBody(jobId))), 404);

    await prisma().application.update({
      where: { id: "app-1" },
      data: { archivedAt: null, awaitingReview: true },
    });
    await expectGeneric(await POST(signedRequest(statusBody(jobId))), 404);

    await prisma().application.update({
      where: { id: "app-1" },
      data: { awaitingReview: false, profileId: null },
    });
    await expectGeneric(await POST(signedRequest(statusBody(jobId))), 404);
  });

  it("requires exact stored job type, key, application, input scope and MobileRequest binding", async () => {
    const jobId = await createJob();
    const original = await prisma().job.findUniqueOrThrow({ where: { id: jobId } });
    const originalInput = original.input as Record<string, unknown>;
    const scope = originalInput.mobileScope as Record<string, unknown>;

    await prisma().job.update({ where: { id: jobId }, data: { type: "another-job" } });
    await expectGeneric(await POST(signedRequest(statusBody(jobId))), 404);
    await prisma().job.update({ where: { id: jobId }, data: { type: regenerateUnitJob.type } });

    await prisma().job.update({ where: { id: jobId }, data: { key: "another-key" } });
    await expectGeneric(await POST(signedRequest(statusBody(jobId))), 404);
    await prisma().job.update({ where: { id: jobId }, data: { key: "units:app-1" } });

    await prisma().job.update({ where: { id: jobId }, data: { applicationId: null } });
    await expectGeneric(await POST(signedRequest(statusBody(jobId))), 404);
    await prisma().job.update({ where: { id: jobId }, data: { applicationId: "app-1" } });

    await prisma().job.update({
      where: { id: jobId },
      data: { input: { ...originalInput, unitId: "experience:e1" } as Prisma.InputJsonValue },
    });
    await expectGeneric(await POST(signedRequest(statusBody(jobId))), 404);
    await prisma().job.update({
      where: { id: jobId },
      data: {
        input: {
          ...originalInput,
          mobileScope: { ...scope, tokenId: "another-token" },
        } as Prisma.InputJsonValue,
      },
    });
    await expectGeneric(await POST(signedRequest(statusBody(jobId))), 404);
    await prisma().job.update({
      where: { id: jobId },
      data: { input: originalInput as Prisma.InputJsonValue },
    });

    const operationHash = mobileOperationHash({
      profileId: TEST_PROFILE_ID,
      applicationId: "app-1",
      kind: DocumentKind.RESUME,
      unitId: "summary",
      expectedDocumentRevision: String(scope.documentRevision),
    });
    await prisma().$executeRaw`
      UPDATE "MobileRequest" SET "operation" = ${`other:${operationHash}`}
      WHERE "resourceId" = ${jobId}
    `;
    await expectGeneric(await POST(signedRequest(statusBody(jobId))), 404);
  });

  it("does not adopt a legacy browser job", async () => {
    const browser = await startUnitRegeneration({
      applicationId: "app-1",
      document: DocumentKind.RESUME,
      unitId: "summary",
    });
    expect(browser.created).toBe(true);
    expect(await mobileRequests()).toHaveLength(0);
    await expectGeneric(await POST(signedRequest(statusBody(browser.jobId))), 404);
  });

  it("does not expose a legacy mobile EMAIL job even with a matching operation hash", async () => {
    const jobId = await createJob();
    const original = await prisma().job.findUniqueOrThrow({ where: { id: jobId } });
    const originalInput = original.input as Record<string, unknown>;
    const scope = originalInput.mobileScope as Record<string, unknown>;
    await prisma().document.create({
      data: { applicationId: "app-1", kind: DocumentKind.EMAIL, units: UNITS },
    });
    await prisma().job.update({
      where: { id: jobId },
      data: {
        input: { ...originalInput, document: DocumentKind.EMAIL } as Prisma.InputJsonValue,
      },
    });
    const operationHash = mobileOperationHash({
      profileId: TEST_PROFILE_ID,
      applicationId: "app-1",
      kind: DocumentKind.EMAIL,
      unitId: "summary",
      expectedDocumentRevision: String(scope.documentRevision),
    });
    await prisma().$executeRaw`
      UPDATE "MobileRequest" SET "operation" = ${`regenerate-unit:${operationHash}`}
      WHERE "resourceId" = ${jobId}
    `;

    await expectGeneric(await POST(signedRequest(statusBody(jobId, { kind: DocumentKind.EMAIL }))), 404);
  });

  it("projects only safe metadata and parses rewritten/changed outcomes", async () => {
    const jobId = await createJob();
    const document = await prisma().document.findUniqueOrThrow({ where: WHERE_DOCUMENT });
    await prisma().documentVersion.create({
      data: {
        id: "version-old",
        documentId: document.id,
        units: UNITS,
        cause: VersionCause.WRITTEN,
        createdAt: new Date("2026-12-20T10:00:00.000Z"),
      },
    });
    await prisma().documentVersion.create({
      data: {
        id: "version-new",
        documentId: document.id,
        units: UNITS,
        cause: VersionCause.REGENERATED,
        createdAt: new Date("2026-12-20T11:00:00.000Z"),
      },
    });
    await prisma().application.update({
      where: { id: "app-1" },
      data: { postingText: "POSTING_TEXT_SECRET" },
    });
    await prisma().profile.update({
      where: { id: TEST_PROFILE_ID },
      data: { name: "PROFILE_NAME_SECRET" },
    });
    await prisma().job.update({
      where: { id: jobId },
      data: {
        status: JobStatus.DONE,
        step: "Rewriting",
        result: {
          outcome: "rewritten",
          previous: { ...UNITS[0], text: "PREVIOUS_UNIT_TEXT_SECRET" },
          unit: { ...UNITS[0], text: "NEW_UNIT_TEXT_SECRET" },
        },
      },
    });
    await prisma().document.update({
      where: WHERE_DOCUMENT,
      data: { units: [{ ...UNITS[0], text: "CURRENT_UNIT_TEXT_SECRET" }, UNITS[1]] },
    });

    const response = await POST(signedRequest(statusBody(jobId)));
    expect(response.status).toBe(200);
    const projection = await response.json() as Record<string, unknown>;
    expect(Object.keys(projection).sort()).toEqual([
      "currentLatestVersion",
      "documentRevision",
      "error",
      "jobId",
      "jobRevision",
      "outcome",
      "outcomeUnknown",
      "retryable",
      "status",
      "step",
    ]);
    expect(projection).toMatchObject({
      jobId,
      status: JobStatus.DONE,
      step: "Rewriting",
      error: null,
      retryable: false,
      outcomeUnknown: false,
      outcome: "rewritten",
      currentLatestVersion: {
        id: "version-new",
        createdAt: "2026-12-20T11:00:00.000Z",
      },
    });
    const currentDocument = await prisma().document.findUniqueOrThrow({ where: WHERE_DOCUMENT });
    const currentJob = await prisma().job.findUniqueOrThrow({ where: { id: jobId } });
    expect(projection.documentRevision).toBe(currentDocument.updatedAt.toISOString());
    expect(projection.jobRevision).toBe(currentJob.updatedAt.toISOString());
    expect(Object.keys(projection.currentLatestVersion as Record<string, unknown>).sort()).toEqual(["createdAt", "id"]);

    const [request] = await mobileRequests();
    const serialized = JSON.stringify(projection);
    for (const secret of [
      UNITS[0].text,
      UNITS[1].text,
      "PREVIOUS_UNIT_TEXT_SECRET",
      "NEW_UNIT_TEXT_SECRET",
      "CURRENT_UNIT_TEXT_SECRET",
      "POSTING_TEXT_SECRET",
      "PROFILE_NAME_SECRET",
      writer.token,
      writer.view.id,
      request.key,
      request.operation,
    ]) {
      expect(serialized).not.toContain(secret);
    }
    for (const field of ['"input"', '"result"', '"from"', '"previous"', '"unit"', '"mobileScope"', '"tokenId"']) {
      expect(serialized).not.toContain(field);
    }

    await prisma().job.update({
      where: { id: jobId },
      data: { result: { outcome: "changed" } },
    });
    const changed = await POST(signedRequest(statusBody(jobId)));
    expect(changed.status).toBe(200);
    expect(await changed.json()).toMatchObject({ outcome: "changed" });
  });

  it("uses static safe errors and never exposes raw provider error text", async () => {
    const jobId = await createJob();
    await prisma().job.update({
      where: { id: jobId },
      data: {
        status: JobStatus.FAILED,
        error: "raw provider SECRET_ERROR_TEXT",
        result: Prisma.DbNull,
      },
    });
    const failed = await POST(signedRequest(statusBody(jobId)));
    expect(failed.status).toBe(200);
    const failedProjection = await failed.json() as Record<string, unknown>;
    expect(failedProjection).toMatchObject({
      error: "The regeneration failed.",
      outcomeUnknown: false,
      retryable: false,
    });
    expect(JSON.stringify(failedProjection)).not.toContain("SECRET_ERROR_TEXT");

    await prisma().job.update({
      where: { id: jobId },
      data: { error: OUTCOME_UNKNOWN },
    });
    const unknown = await POST(signedRequest(statusBody(jobId)));
    expect(unknown.status).toBe(200);
    expect(await unknown.json()).toMatchObject({
      error: OUTCOME_UNKNOWN,
      outcomeUnknown: true,
      retryable: false,
    });
  });

  it("returns a generic 500 for malformed or missing done results", async () => {
    const jobId = await createJob();
    await prisma().job.update({
      where: { id: jobId },
      data: {
        status: JobStatus.DONE,
        result: { outcome: "rewritten", previous: { ...UNITS[0], text: "MALFORMED_SECRET" } },
      },
    });
    const malformed = await POST(signedRequest(statusBody(jobId)));
    expect(malformed.status).toBe(500);
    const malformedBody = await malformed.json();
    expect(malformedBody).toEqual(GENERIC_ERROR);
    expect(JSON.stringify(malformedBody)).not.toContain("MALFORMED_SECRET");

    await prisma().job.update({
      where: { id: jobId },
      data: { result: Prisma.DbNull },
    });
    await expectGeneric(await POST(signedRequest(statusBody(jobId))), 500);
  });
});
