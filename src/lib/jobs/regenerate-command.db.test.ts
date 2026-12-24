import { createHash } from "node:crypto";

import { afterAll, beforeEach, describe, expect, it, vi } from "vitest";

import { DocumentKind } from "@/generated/prisma/enums";
import { updateDocuments } from "@/lib/document-units";
import { installAttempts } from "@/test/mobile-attempts";
import { createTestClient, resetDatabase, TEST_PROFILE_ID, testsUseSqlite } from "@/test/db";

import {
  StartUnitRegenerationConflictError,
  StartUnitRegenerationExpiredError,
  startUnitRegeneration,
  type StartUnitRegenerationInput,
} from "./regenerate-command";
import { regenerateUnitJob } from "./regenerate-unit";
import { claimMobile, completeMobile, fenceDocument, markProviderStarted, stopMobile } from "./mobile-attempt";
import { OUTCOME_UNKNOWN, recoverInterruptedJobs, retryJob } from "./runner";
import { sweepFinishedJobs } from "./retention";
import { aiRequest, documentAI } from "./document-ai-command";

vi.mock("./zip-pdfs", () => ({ removeOldZips: async () => {} }));

const db = vi.hoisted(() => ({ client: undefined as ReturnType<typeof createTestClient> | undefined }));
vi.mock("@/lib/prisma", async () => {
  const { createTestClient } = await import("@/test/db");
  db.client = createTestClient();
  return { prisma: db.client };
});
const queue = vi.hoisted(() => ({ enqueueJob: vi.fn() }));
vi.mock("./runner", async (importOriginal) => ({
  ...(await importOriginal<typeof import("./runner")>()),
  enqueueJob: queue.enqueueJob,
}));

const prisma = () => db.client!;
const revisedAt = new Date("2026-12-20T10:15:30.123Z");
const revision = revisedAt.toISOString();
const units = [
  { id: "summary", label: "Summary", text: "Calm tools for complex work." },
  { id: "experience:e1", label: "Northwind role", text: "Led the portal" },
];
const where = { applicationId_kind: { applicationId: "app-1", kind: DocumentKind.RESUME } };

const sha256 = (value: string) => createHash("sha256").update(value, "utf8").digest("hex");
const browserInput = (): StartUnitRegenerationInput => ({
  applicationId: "app-1",
  document: DocumentKind.RESUME,
  unitId: "summary",
});
const mobileInput = (overrides: Partial<StartUnitRegenerationInput> = {}): StartUnitRegenerationInput => ({
  ...browserInput(),
  mobileScope: { profileId: TEST_PROFILE_ID, tokenId: "token-1", documentRevision: revision },
  idempotencyKey: "request-00000001",
  operationName: "regenerate-unit",
  ...overrides,
});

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

const requests = () => prisma().$queryRaw<{ key: string; tokenId: string; operation: string; resourceId: string }[]>`
  SELECT "key", "tokenId", "operation", "resourceId" FROM "MobileRequest" ORDER BY "key"
`;

beforeEach(async () => {
  queue.enqueueJob.mockReset();
  await resetDatabase(prisma());
  await createMobileRequestTable();
  await installAttempts(prisma());
  await prisma().personalToken.createMany({
    data: ["token-1", "token-2"].map((id) => ({ id, name: id, hash: sha256(id), passwordFingerprint: "test" })),
  });
  await prisma().application.create({
    data: {
      id: "app-1",
      profileId: TEST_PROFILE_ID,
      documents: { create: [{ kind: DocumentKind.RESUME, units, updatedAt: revisedAt }] },
    },
  });
});

describe("mobile document AI", () => {
  async function generate() {
    const app = await prisma().application.findUniqueOrThrow({ where: { id: "app-1" } });
    return aiRequest.parse({
      operation: "generate", original: null, kind: "COVER_LETTER", profileId: TEST_PROFILE_ID,
      applicationId: app.id, expectedApplicationRevision: app.updatedAt.toISOString(), idempotencyKey: "whole-document-001",
    });
  }

  it("serializes identical starts and keeps status private to the original device", async () => {
    const input = await generate();
    const results = await Promise.all([documentAI(input, "token-1"), documentAI(input, "token-1")]);
    expect(results[0].body).toEqual(results[1].body);
    expect(results.filter((r) => r.created)).toHaveLength(1);
    expect(queue.enqueueJob).toHaveBeenCalledTimes(1);
    const status = aiRequest.parse({ applicationId: input.applicationId, profileId: TEST_PROFILE_ID,
      kind: input.kind, operation: "status", jobId: results[0].jobId });
    await expect(documentAI(status, "token-2")).rejects.toMatchObject({ status: 404 });
    await expect(documentAI({ ...status, kind: "RESUME" }, "token-1")).rejects.toMatchObject({ status: 404 });
    await expect(documentAI({ ...input, kind: "RESUME" }, "token-1")).rejects.toMatchObject({ status: 409 });
    await expect(startUnitRegeneration(mobileInput())).rejects.toBeInstanceOf(StartUnitRegenerationConflictError);
    await prisma().personalToken.update({ where: { id: "token-1" }, data: { readOnly: true } });
    await expect(documentAI(status, "token-1")).resolves.toMatchObject({ body: results[0].body });
    await expect(documentAI(input, "token-1")).rejects.toMatchObject({ status: 401 });
    await prisma().personalToken.update({ where: { id: "token-1" }, data: { expiresAt: new Date(0) } });
    await expect(documentAI(status, "token-1")).rejects.toMatchObject({ status: 401 });
    await prisma().personalToken.delete({ where: { id: "token-1" } });
    await expect(documentAI(status, "token-1")).rejects.toMatchObject({ status: 401 });
  });

  it.each([false, true])("preserves interrupted work across recovery and sweeping (started=%s)", async (started) => {
    const input = await generate();
    const { jobId } = await documentAI(input, "token-1");
    const job = await prisma().job.findUniqueOrThrow({ where: { id: jobId } });
    const attempt = await claimMobile(job);
    expect(attempt).toEqual({ jobId, attemptRevision: 1 });
    if (started) await markProviderStarted(attempt!);
    expect(await recoverInterruptedJobs()).toBe(1);
    expect(await retryJob(jobId)).toBe(false);
    expect((await documentAI(input, "token-1")).body).toEqual({ jobId, status: started ? "UNKNOWN" : "FAILED" });
    const later = new Date(Date.now() + 48 * 3600_000);
    expect(await sweepFinishedJobs(later, 24)).toBe(1);
    await expect(documentAI(input, "token-1")).rejects.toMatchObject({ status: 410 });
    expect(await requests()).toHaveLength(1);
    await prisma().personalToken.delete({ where: { id: "token-1" } });
    await sweepFinishedJobs(later, 24);
    expect(await requests()).toEqual([]);
    await expect(documentAI(input, "token-2")).rejects.toMatchObject({ status: 409 });
    expect(queue.enqueueJob).toHaveBeenCalledTimes(1);
  });

  it("rejects stale, hidden and already written targets before allocating work", async () => {
    const input = await generate();
    await expect(documentAI({ ...input, profileId: "other" }, "token-1")).rejects.toMatchObject({ status: 404 });
    await expect(documentAI({ ...input, kind: "RESUME" }, "token-1")).rejects.toMatchObject({ status: 409 });
    await prisma().application.update({ where: { id: "app-1" }, data: { updatedAt: revisedAt } });
    await expect(documentAI(input, "token-1")).rejects.toMatchObject({ status: 409 });
    expect(await requests()).toEqual([]);
    expect(queue.enqueueJob).not.toHaveBeenCalled();
  });
});

afterAll(async () => {
  await prisma().$executeRawUnsafe(`DROP TABLE IF EXISTS "MobileRegenerationAttempt"`);
  await prisma().$executeRawUnsafe(`DROP TABLE IF EXISTS "MobileRequest"`);
  await prisma().$disconnect();
});

it.skipIf(process.env.DOSSIER_TEST_RETENTION_SCALE !== "1")("measures sweeps with 100,000 synthetic mobile bindings", async () => {
  const db = prisma();
  await db.$executeRaw`CREATE INDEX IF NOT EXISTS "MobileRequest_tokenId_idx" ON "MobileRequest"("tokenId")`;
  // 75k retained rewrites, 20k unrelated requests, 5k rewrites for a
  // token revoked between the steady-state and backlog measurements.
  await db.$executeRaw`
    WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM n WHERE i<99),
    seq(j) AS (SELECT a.i*1000+b.i*10+c.i FROM n a CROSS JOIN n b CROSS JOIN n c WHERE c.i<10)
    INSERT INTO "MobileRequest" ("key","tokenId","operation","resourceId","createdAt")
    SELECT ${"b".repeat(58)} || CAST(100000+j AS TEXT),
      CASE WHEN j%20=0 THEN 'token-2' WHEN j%5=1 THEN 'other' ELSE 'token-1' END,
      CASE WHEN j%5=1 THEN 'create-application' ELSE ${"regenerate-unit:" + "a".repeat(64)} END,
      'synthetic-resource-' || j, ${new Date()} FROM seq`;
  await db.$executeRaw`ANALYZE "MobileRequest"`;
  const counts = async () => (await db.$queryRaw<{ tokenId: string; total: bigint | number }[]>`
    SELECT "tokenId", COUNT(*) AS total FROM "MobileRequest" GROUP BY "tokenId" ORDER BY "tokenId"
  `).map(({ tokenId, total }) => [tokenId, Number(total)]);
  const now = new Date();
  const measure = async (phase: string) => {
    const samples = [];
    for (let i = 0; i < 10; i++) {
      const start = performance.now();
      const deletedJobs = await sweepFinishedJobs(now, 24);
      samples.push(performance.now() - start);
      expect(deletedJobs).toBe(0);
    }
    samples.sort((a, b) => a - b);
    process.stdout.write(`${testsUseSqlite() ? "SQLite" : "PostgreSQL"} ${phase}: median ${((samples[4] + samples[5]) / 2).toFixed(1)}ms, max ${samples[9].toFixed(1)}ms\n`);
  };
  await sweepFinishedJobs(now, 24);
  await measure("retained");
  expect(await counts()).toEqual([["other", 20000], ["token-1", 75000], ["token-2", 5000]]);
  await db.personalToken.delete({ where: { id: "token-2" } });
  await measure("revoked");
  expect(await counts()).toEqual([["other", 20000], ["token-1", 75000]]);
}, 60_000);

describe("startUnitRegeneration", () => {
  async function claim() {
    const { jobId } = await startUnitRegeneration(mobileInput());
    const job = await prisma().job.findUniqueOrThrow({ where: { id: jobId } });
    const attempt = await claimMobile(job);
    expect(attempt).toEqual({ jobId, attemptRevision: 1 });
    return { job, attempt: attempt! };
  }

  const phases = () => prisma().$queryRaw`
    SELECT "phase" FROM "MobileRegenerationAttempt" ORDER BY "attemptRevision"`;
  const fresh = () => startUnitRegeneration(mobileInput({ idempotencyKey: "request-00000002" }));

  it("reserves all swept keys until revocation and keeps quarantine after binding cleanup", async () => {
    const { job, attempt } = await claim();
    expect((await fresh()).jobId).toBe(job.id);
    await markProviderStarted(attempt);
    await stopMobile(job, "RUNNING", attempt);
    const later = new Date(Date.now() + 48 * 3600_000);
    expect(await sweepFinishedJobs(later, 24)).toBe(1);
    expect(await requests()).toHaveLength(2);
    await expect(startUnitRegeneration(mobileInput())).rejects.toMatchObject({ code: "expired" });
    await expect(fresh()).rejects.toMatchObject({ code: "expired" });
    await expect(startUnitRegeneration(mobileInput({ unitId: "experience:e1" }))).rejects.toMatchObject({ code: "conflict" });
    await prisma().personalToken.delete({ where: { id: "token-1" } });
    expect(await sweepFinishedJobs(later, 24)).toBe(0);
    expect(await requests()).toEqual([]);
    expect(await phases()).toEqual([{ phase: "QUARANTINED" }]);
    await expect(startUnitRegeneration(mobileInput({
      mobileScope: { profileId: TEST_PROFILE_ID, tokenId: "token-2", documentRevision: revision },
    }))).rejects.toMatchObject({ message: OUTCOME_UNKNOWN });
    expect(queue.enqueueJob).toHaveBeenCalledTimes(1);
  });

  it("retains revoked bindings for live jobs and never sweeps unrelated operations", async () => {
    const { jobId } = await startUnitRegeneration(mobileInput());
    await prisma().personalToken.delete({ where: { id: "token-1" } });
    await prisma().$executeRaw`INSERT INTO "MobileRequest" ("key","tokenId","operation","resourceId","createdAt")
      VALUES ('other','token-1','create-application','gone',${new Date()})`;
    expect(await sweepFinishedJobs(new Date(), 24)).toBe(0);
    expect(await requests()).toHaveLength(2);
    await prisma().job.delete({ where: { id: jobId } });
    await sweepFinishedJobs(new Date(), 24);
    await sweepFinishedJobs(new Date(), 24);
    expect(await requests()).toEqual([expect.objectContaining({ key: "other" })]);
  });

  it("rejects a previously authenticated command after the token disappears", async () => {
    await prisma().personalToken.delete({ where: { id: "token-1" } });
    await expect(startUnitRegeneration(mobileInput())).rejects.toMatchObject({ code: "unauthorized" });
    expect(await requests()).toEqual([]);
    expect(await phases()).toEqual([]);
    expect(queue.enqueueJob).not.toHaveBeenCalled();
  });

  it("keeps expired token bindings reserved and rechecks write access at execution", async () => {
    const token = { id: "token-1" };
    await prisma().personalToken.update({ where: token, data: { expiresAt: new Date(Date.now() + 3600_000) } });
    const { jobId } = await startUnitRegeneration(mobileInput());
    await prisma().job.delete({ where: { id: jobId } });
    await prisma().personalToken.update({ where: token, data: { expiresAt: new Date(Date.now() - 3600_000) } });
    await sweepFinishedJobs(new Date(), 24);
    expect(await requests()).toHaveLength(1);
    await expect(startUnitRegeneration(mobileInput())).rejects.toMatchObject({ code: "unauthorized" });
    await prisma().personalToken.update({ where: token, data: { expiresAt: null, readOnly: true } });
    await expect(startUnitRegeneration(mobileInput())).rejects.toMatchObject({ code: "unauthorized" });
    await prisma().personalToken.update({ where: token, data: { readOnly: false } });
    await expect(startUnitRegeneration(mobileInput())).rejects.toMatchObject({ code: "expired" });
    expect(queue.enqueueJob).toHaveBeenCalledTimes(1);
  });

  it("drains legacy orphan bindings in bounded batches", async () => {
    await prisma().$executeRaw`
      WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<501)
      INSERT INTO "MobileRequest" ("key","tokenId","operation","resourceId","createdAt")
      SELECT 'legacy-' || i, 'gone', ${"regenerate-unit:" + "a".repeat(64)}, 'old-job', ${new Date()} FROM n`;
    await sweepFinishedJobs(new Date(), 24);
    expect(await requests()).toHaveLength(1);
    await sweepFinishedJobs(new Date(), 24);
    expect(await requests()).toHaveLength(0);
  });

  it("shares one revision across concurrent starts and resumes only an explicitly queued attempt", async () => {
    const results = await Promise.all([startUnitRegeneration(mobileInput()), startUnitRegeneration(mobileInput()), fresh()]);
    expect(new Set(results.map((r) => r.jobId)).size).toBe(1);
    expect(await phases()).toEqual([{ phase: "QUEUED" }]);
    expect(await requests()).toHaveLength(2);
    const job = await prisma().job.findUniqueOrThrow({ where: { id: results[0].jobId } });
    expect(await stopMobile(job, "QUEUED", undefined, true)).toBe("enqueue");
    await stopMobile(job, "QUEUED");
    expect(await phases()).toEqual([{ phase: "FAILED_PRE_PROVIDER" }]);
    expect(await retryJob(job.id)).toBe(false);
  });

  it("keeps legacy recovery unknown across a job sweep without manufacturing a provider marker", async () => {
    const { jobId } = await startUnitRegeneration(mobileInput());
    await prisma().$executeRaw`DELETE FROM "MobileRegenerationAttempt"`;
    expect(await recoverInterruptedJobs()).toBe(1);
    expect(await prisma().$queryRaw`SELECT "phase","providerStarted","attemptRevision" FROM "MobileRegenerationAttempt"`)
      .toEqual([{ phase: "LEGACY_UNKNOWN", providerStarted: null, attemptRevision: null }]);
    await prisma().job.delete({ where: { id: jobId } });
    await expect(fresh()).rejects.toMatchObject({ message: OUTCOME_UNKNOWN });
    await expect(startUnitRegeneration(browserInput())).rejects.toMatchObject({ message: OUTCOME_UNKNOWN });
    await prisma().application.delete({ where: { id: "app-1" } });
    expect(await phases()).toEqual([]);
  });

  it("distinguishes interrupted preparation from provider execution and blocks both retry paths", async () => {
    const { job, attempt } = await claim();
    expect(await recoverInterruptedJobs()).toBe(1);
    expect(await phases()).toEqual([{ phase: "FAILED_PRE_PROVIDER" }]);
    await expect(markProviderStarted(attempt)).rejects.toThrow(/fence/);
    expect(await retryJob(job.id)).toBe(false);
    await expect(fresh()).rejects.toMatchObject({ code: "conflict" });
  });

  it("quarantines a lost acknowledgment after document commit and refuses a late finish", async () => {
    const { job, attempt } = await claim();
    await markProviderStarted(attempt);
    await expect(markProviderStarted(attempt)).rejects.toThrow(/fence/);
    const guard = (tx: Parameters<typeof fenceDocument>[0]) => fenceDocument(tx, attempt);
    await expect(updateDocuments("app-1", async () => { throw new Error("rollback"); }, { guard })).rejects.toThrow("rollback");
    expect(await phases()).toEqual([{ phase: "PROVIDER_STARTED" }]);
    await updateDocuments("app-1", async (documents) => {
      documents.RESUME![0].text = "Committed once";
    }, { guard, version: { cause: "REGENERATED", detail: "Summary" } });
    expect(await phases()).toEqual([{ phase: "COMMITTED" }]);
    expect(await recoverInterruptedJobs()).toBe(1);
    expect(await phases()).toEqual([{ phase: "QUARANTINED" }]);
    await expect(completeMobile(attempt, { outcome: "changed" })).rejects.toThrow(/fence/);
    expect(await retryJob(job.id)).toBe(false);
    await prisma().job.delete({ where: { id: job.id } });
    await expect(fresh()).rejects.toMatchObject({ message: OUTCOME_UNKNOWN });
    expect(await prisma().documentVersion.count()).toBe(1);
    expect((await prisma().document.findUniqueOrThrow({ where })).units).toMatchObject([{ text: "Committed once" }, {}]);
  });

  it("rejects an obsolete document writer even with identical source text", async () => {
    const { job, attempt } = await claim();
    await completeMobile(attempt, { outcome: "changed" });
    const second = await fresh();
    const newer = await claimMobile(await prisma().job.findUniqueOrThrow({ where: { id: second.jobId } }));
    expect(newer?.attemptRevision).toBe(2);
    await markProviderStarted(newer!);
    const change = vi.fn(async () => {});
    for (const stale of [attempt, { ...attempt, jobId: second.jobId }]) {
      await expect(updateDocuments("app-1", change, { guard: (tx) => fenceDocument(tx, stale) })).rejects.toThrow(/fence/);
    }
    expect(change).not.toHaveBeenCalled();
    expect(await stopMobile(job, "RUNNING", attempt)).toBe("stale");
    expect(await phases()).toEqual([{ phase: "SUCCEEDED" }, { phase: "PROVIDER_STARTED" }]);
    expect(await prisma().documentVersion.count()).toBe(0);
  });

  it("replays the same mobile key and payload without freshness checks or another enqueue", async () => {
    const first = await startUnitRegeneration(mobileInput());
    expect(first).toEqual({ jobId: expect.any(String), created: true, replayed: false });
    expect(queue.enqueueJob).toHaveBeenCalledTimes(1);
    expect(queue.enqueueJob).toHaveBeenCalledWith(regenerateUnitJob, first.jobId);

    const payload = JSON.stringify({
      profile: TEST_PROFILE_ID,
      application: "app-1",
      kind: DocumentKind.RESUME,
      unit: "summary",
      expectedDocumentRevision: revision,
    });
    expect(await requests()).toEqual([
      {
        key: sha256(`token-1\nregenerate-unit\nrequest-00000001`),
        tokenId: "token-1",
        operation: `regenerate-unit:${sha256(payload)}`,
        resourceId: first.jobId,
      },
    ]);

    // A replay is answered by its durable request mapping, even if the document has since moved on.
    await prisma().document.update({ where, data: { units: [{ ...units[0], text: "Changed" }, units[1]] } });
    expect(await startUnitRegeneration(mobileInput())).toEqual({ jobId: first.jobId, created: false, replayed: true });
    expect(queue.enqueueJob).toHaveBeenCalledTimes(1);
    expect(await prisma().job.count()).toBe(1);
    expect(await requests()).toHaveLength(1);
  });

  it("rejects a changed payload for the same mobile key before freshness or active checks", async () => {
    await startUnitRegeneration(mobileInput());
    await expect(
      startUnitRegeneration(
        mobileInput({
          mobileScope: {
            profileId: TEST_PROFILE_ID,
            tokenId: "token-1",
            documentRevision: new Date(revisedAt.getTime() - 1000).toISOString(),
          },
        }),
      ),
    ).rejects.toMatchObject({
      code: "conflict",
      message: "This idempotency key was already used for a different regeneration request.",
    });
    expect(await prisma().job.count()).toBe(1);
    expect(await requests()).toHaveLength(1);
    expect(queue.enqueueJob).toHaveBeenCalledTimes(1);
  });

  it("expires a mobile mapping whose job no longer exists and creates nothing", async () => {
    const first = await startUnitRegeneration(mobileInput());
    await prisma().job.delete({ where: { id: first.jobId } });

    await expect(startUnitRegeneration(mobileInput())).rejects.toBeInstanceOf(StartUnitRegenerationExpiredError);
    expect(await prisma().job.count()).toBe(0);
    expect(await requests()).toHaveLength(1);
    expect(queue.enqueueJob).toHaveBeenCalledTimes(1);
  });

  it("attaches compatible mobile work to the active job without enqueueing it", async () => {
    const first = await startUnitRegeneration(mobileInput());
    const attached = await startUnitRegeneration(mobileInput({ idempotencyKey: "request-00000002" }));

    expect(attached).toEqual({ jobId: first.jobId, created: false, replayed: false });
    expect(await prisma().job.count()).toBe(1);
    expect(await requests()).toHaveLength(2);
    expect((await requests()).every((request) => request.resourceId === first.jobId)).toBe(true);
    expect(queue.enqueueJob).toHaveBeenCalledTimes(1);
  });

  it("conflicts when active mobile work has a different token", async () => {
    await startUnitRegeneration(mobileInput());
    await expect(
      startUnitRegeneration(
        mobileInput({
          idempotencyKey: "request-00000002",
          mobileScope: { profileId: TEST_PROFILE_ID, tokenId: "token-2", documentRevision: revision },
        }),
      ),
    ).rejects.toBeInstanceOf(StartUnitRegenerationConflictError);
    expect(await prisma().job.count()).toBe(1);
    expect(await requests()).toHaveLength(1);
    expect(queue.enqueueJob).toHaveBeenCalledTimes(1);
  });

  it("does not adopt a legacy browser job for mobile work", async () => {
    await startUnitRegeneration(browserInput());
    await expect(startUnitRegeneration(mobileInput())).rejects.toBeInstanceOf(StartUnitRegenerationConflictError);
    expect(await prisma().job.count()).toBe(1);
    expect(await requests()).toHaveLength(0);
    expect(queue.enqueueJob).toHaveBeenCalledTimes(1);
  });

  it("quarantines an unknown mobile outcome for mobile and browser starts, but not its idempotent replay", async () => {
    const first = await startUnitRegeneration(mobileInput());
    await prisma().job.update({
      where: { id: first.jobId },
      data: { status: "FAILED", error: OUTCOME_UNKNOWN, finishedAt: new Date() },
    });

    expect(await startUnitRegeneration(mobileInput())).toEqual({ jobId: first.jobId, created: false, replayed: true });
    await expect(startUnitRegeneration(mobileInput({ idempotencyKey: "request-00000002" }))).rejects.toMatchObject({
      code: "conflict",
      message: OUTCOME_UNKNOWN,
    });
    await expect(startUnitRegeneration(browserInput())).rejects.toMatchObject({ code: "conflict", message: OUTCOME_UNKNOWN });
    expect(await prisma().job.count()).toBe(1);
    expect(await requests()).toHaveLength(1);
    expect(queue.enqueueJob).toHaveBeenCalledTimes(1);
  });

  it("refuses a stale mobile document revision before creating work", async () => {
    await expect(
      startUnitRegeneration(
        mobileInput({
          mobileScope: {
            profileId: TEST_PROFILE_ID,
            tokenId: "token-1",
            documentRevision: new Date(revisedAt.getTime() - 1000).toISOString(),
          },
        }),
      ),
    ).rejects.toBeInstanceOf(StartUnitRegenerationConflictError);
    expect(await prisma().job.count()).toBe(0);
    expect(await requests()).toHaveLength(0);
    expect(queue.enqueueJob).not.toHaveBeenCalled();
  });

  it("runs browser regeneration without the MobileRequest table", async () => {
    await prisma().$executeRawUnsafe(`DROP TABLE IF EXISTS "MobileRequest"`);

    const first = await startUnitRegeneration(browserInput());
    expect(first).toEqual({ jobId: expect.any(String), created: true, replayed: false });
    expect(await startUnitRegeneration(browserInput())).toEqual({ jobId: first.jobId, created: false, replayed: false });
    expect(await prisma().job.count()).toBe(1);
    expect(await prisma().job.findUniqueOrThrow({ where: { id: first.jobId } })).toMatchObject({
      input: { applicationId: "app-1", document: DocumentKind.RESUME, unitId: "summary", from: units[0].text },
    });
    expect(queue.enqueueJob).toHaveBeenCalledTimes(1);
  });

  it("rejects every mobile email rewrite but keeps browser email rewrites", async () => {
    await prisma().document.create({
      data: {
        applicationId: "app-1",
        kind: DocumentKind.EMAIL,
        units: [{ id: "subject", label: "Subject", text: "A subject" }],
        updatedAt: revisedAt,
      },
    });

    await expect(startUnitRegeneration(mobileInput({ document: DocumentKind.EMAIL, unitId: "subject" }))).rejects.toMatchObject({
      code: "invalid",
      message: "Email regeneration isn't available on mobile.",
    });
    expect(await prisma().job.count()).toBe(0);

    const browser = await startUnitRegeneration({ applicationId: "app-1", document: DocumentKind.EMAIL, unitId: "subject" });
    expect(browser).toEqual({ jobId: expect.any(String), created: true, replayed: false });
  });

  it("rejects archived, awaiting-review, and cross-profile applications on new mobile commands", async () => {
    await prisma().application.update({ where: { id: "app-1" }, data: { archivedAt: new Date() } });
    await expect(startUnitRegeneration(mobileInput())).rejects.toBeInstanceOf(StartUnitRegenerationConflictError);

    await prisma().application.update({ where: { id: "app-1" }, data: { archivedAt: null, awaitingReview: true } });
    await expect(startUnitRegeneration(mobileInput())).rejects.toBeInstanceOf(StartUnitRegenerationConflictError);

    await prisma().application.update({ where: { id: "app-1" }, data: { awaitingReview: false, profileId: null } });
    await expect(startUnitRegeneration(mobileInput())).rejects.toBeInstanceOf(StartUnitRegenerationConflictError);
    expect(await prisma().job.count()).toBe(0);
    expect(await requests()).toHaveLength(0);
    expect(queue.enqueueJob).not.toHaveBeenCalled();
  });

  it("checks current visibility before replay while preserving operation-conflict ordering", async () => {
    const first = await startUnitRegeneration(mobileInput());
    await prisma().application.update({ where: { id: "app-1" }, data: { archivedAt: new Date() } });

    await expect(
      startUnitRegeneration(
        mobileInput({
          mobileScope: {
            profileId: TEST_PROFILE_ID,
            tokenId: "token-1",
            documentRevision: new Date(revisedAt.getTime() - 1000).toISOString(),
          },
        }),
      ),
    ).rejects.toMatchObject({
      code: "conflict",
      message: "This idempotency key was already used for a different regeneration request.",
    });
    await expect(startUnitRegeneration(mobileInput())).rejects.toBeInstanceOf(StartUnitRegenerationConflictError);

    await prisma().application.update({ where: { id: "app-1" }, data: { archivedAt: null, awaitingReview: true } });
    await expect(startUnitRegeneration(mobileInput())).rejects.toBeInstanceOf(StartUnitRegenerationConflictError);

    await prisma().application.update({ where: { id: "app-1" }, data: { awaitingReview: false, profileId: null } });
    await expect(startUnitRegeneration(mobileInput())).rejects.toBeInstanceOf(StartUnitRegenerationConflictError);

    await prisma().application.update({ where: { id: "app-1" }, data: { profileId: TEST_PROFILE_ID } });
    expect(await startUnitRegeneration(mobileInput())).toEqual({ jobId: first.jobId, created: false, replayed: true });
    expect(queue.enqueueJob).toHaveBeenCalledTimes(1);
    expect(await prisma().job.count()).toBe(1);
    expect(await requests()).toHaveLength(1);
  });

  it("expires a replay when its application is missing even if a job row still exists", async () => {
    const first = await startUnitRegeneration(mobileInput());
    await prisma().application.delete({ where: { id: "app-1" } });
    await prisma().job.create({
      data: {
        id: first.jobId,
        type: regenerateUnitJob.type,
        status: "QUEUED",
        input: {
          applicationId: "app-1",
          document: DocumentKind.RESUME,
          unitId: "summary",
          from: units[0].text,
          mobileScope: { profileId: TEST_PROFILE_ID, tokenId: "token-1", documentRevision: revision },
        },
      },
    });

    await expect(startUnitRegeneration(mobileInput())).rejects.toBeInstanceOf(StartUnitRegenerationExpiredError);
    expect(queue.enqueueJob).toHaveBeenCalledTimes(1);
  });

  it("lets a browser follow the oldest active unit job even when it has a legacy mobile scope", async () => {
    const older = await prisma().job.create({
      data: {
        type: regenerateUnitJob.type,
        applicationId: "app-1",
        status: "RUNNING",
        createdAt: new Date("2026-12-20T10:00:00.000Z"),
        input: {
          applicationId: "app-1",
          document: DocumentKind.RESUME,
          unitId: "summary",
          from: units[0].text,
          mobileScope: { profileId: TEST_PROFILE_ID, tokenId: "token-1", documentRevision: "legacy-revision" },
        },
      },
    });
    await prisma().job.create({
      data: {
        type: regenerateUnitJob.type,
        applicationId: "app-1",
        status: "QUEUED",
        createdAt: new Date("2026-12-20T10:01:00.000Z"),
        input: { applicationId: "app-1", document: DocumentKind.RESUME, unitId: "summary", from: units[0].text },
      },
    });

    expect(await startUnitRegeneration(browserInput())).toEqual({ jobId: older.id, created: false, replayed: false });
    expect(await prisma().job.count()).toBe(2);
    expect(queue.enqueueJob).not.toHaveBeenCalled();
  });

  it("enforces mobile key, operation, id, and revision validation", async () => {
    const invalid: Partial<StartUnitRegenerationInput>[] = [
      { idempotencyKey: "short" },
      { idempotencyKey: "a".repeat(15) },
      { idempotencyKey: "a".repeat(129) },
      { idempotencyKey: `${"a".repeat(15)} ` },
      { idempotencyKey: `${"a".repeat(15)}\n` },
      { idempotencyKey: `${"a".repeat(15)}é` },
      { operationName: "" },
      { operationName: "a".repeat(101) },
      { operationName: "bad operation" },
      { operationName: "é" },
      { applicationId: "a".repeat(101) },
      { unitId: "u".repeat(201) },
      { mobileScope: { profileId: "p".repeat(101), tokenId: "token-1", documentRevision: revision } },
      { mobileScope: { profileId: TEST_PROFILE_ID, tokenId: "t".repeat(101), documentRevision: revision } },
      { mobileScope: { profileId: TEST_PROFILE_ID, tokenId: "token-1", documentRevision: "not-a-datetime" } },
      { mobileScope: { profileId: TEST_PROFILE_ID, tokenId: "token-1", documentRevision: "2026-12-20" } },
    ];

    for (const override of invalid) {
      await expect(startUnitRegeneration(mobileInput(override))).rejects.toMatchObject({ code: "invalid" });
    }
    expect(await prisma().job.count()).toBe(0);
    expect(await requests()).toHaveLength(0);
    expect(queue.enqueueJob).not.toHaveBeenCalled();
  });

  it("accepts boundary-length mobile fields and an ISO datetime with an offset", async () => {
    const result = await startUnitRegeneration(
      mobileInput({
        idempotencyKey: "a".repeat(128),
        operationName: "o".repeat(100),
        mobileScope: {
          profileId: TEST_PROFILE_ID,
          tokenId: "token-1",
          documentRevision: "2026-12-20T11:15:30.123+01:00",
        },
      }),
    );
    expect(result).toEqual({ jobId: expect.any(String), created: true, replayed: false });
  });
});
