import "server-only";

import type { Prisma } from "@/generated/prisma/client";
import { usesSqlite } from "@/lib/database";
import { prisma } from "@/lib/prisma";

type Tx = Prisma.TransactionClient;
type Unit = { applicationId: string; document: string; unitId: string };
export type Attempt = { jobId: string; attemptRevision: number };
type Current = { jobId: string; attemptRevision: number | bigint | null; phase: string };
type Job = { id: string; input: unknown; applicationId: string | null; type: string };

// Separate from persisted unit IDs, including legacy arbitrary strings.
export function wholeDocument(applicationId: string): Unit {
  return { applicationId, document: "DOCUMENT_AI", unitId: "application" };
}

export async function wholeDocumentBlocked(tx: Tx, applicationId: string) {
  const current = await lockCurrent(tx, wholeDocument(applicationId), false);
  return !!current && current.phase !== "SUCCEEDED";
}

export const OUTCOME_UNKNOWN = "Vitae restarted while this mobile rewrite was running, so its outcome is unknown. Check the document before making another change.";
const PRE_PROVIDER_ERROR = "This mobile rewrite stopped before generation started.";

export function isMobile(input: unknown): boolean {
  return !!input && typeof input === "object" && "mobileScope" in input;
}

// Browser-only installations can run without the Go migrations.
async function installed(tx: Tx) {
  const rows = usesSqlite()
    ? await tx.$queryRaw<unknown[]>`SELECT 1 FROM sqlite_master WHERE type='table' AND name='MobileRegenerationAttempt'`
    : await tx.$queryRaw<unknown[]>`SELECT 1 WHERE to_regclass('"MobileRegenerationAttempt"') IS NOT NULL`;
  return rows.length !== 0;
}

// The caller already holds the application lock. Lock the current attempt
// before reading the document so a concurrent commit can't slip between reads.
export async function lockCurrent(tx: Tx, unit: Unit, mobile: boolean) {
  if (!mobile && !(await installed(tx))) return;
  const [row] = await tx.$queryRaw<Current[]>`
    UPDATE "MobileRegenerationAttempt" SET "phase"="phase"
    WHERE "applicationId"=${unit.applicationId} AND "kind"=${unit.document}
      AND "unitId"=${unit.unitId} AND "supersededAt" IS NULL
    RETURNING "jobId","attemptRevision","phase"`;
  return row;
}

function requireOne(count: number) {
  if (count !== 1) throw new Error("Mobile regeneration attempt lost its execution fence.");
}

export async function allocateAttempt(tx: Tx, unit: Unit, jobId: string, previous?: Current) {
  const now = new Date().toISOString();
  if (previous) {
    requireOne(await tx.$executeRaw`
      UPDATE "MobileRegenerationAttempt" SET "supersededAt"=${now}
      WHERE "jobId"=${previous.jobId} AND "attemptRevision"=${previous.attemptRevision}
        AND "phase"='SUCCEEDED' AND "supersededAt" IS NULL`);
  }
  const revision = Number(previous?.attemptRevision ?? 0) + 1;
  if (!Number.isSafeInteger(revision)) throw new Error("Invalid mobile attempt revision.");
  await tx.$executeRaw`
    INSERT INTO "MobileRegenerationAttempt"
      ("jobId","applicationId","kind","unitId","attemptRevision","phase","providerStarted","createdAt")
    VALUES (${jobId},${unit.applicationId},${unit.document},${unit.unitId},${revision},'QUEUED',FALSE,${now})`;
}

function unitOf(job: Job): Unit | null {
  const input = job.input as Partial<Unit>;
  if (job.applicationId && job.applicationId === input.applicationId &&
      (job.type === "write-document" || job.type === "refine") && isMobile(job.input)) {
    return wholeDocument(job.applicationId);
  }
  if (job.type !== "regenerate-unit" || !job.applicationId || job.applicationId !== input.applicationId ||
      typeof input.document !== "string" || typeof input.unitId !== "string") return null;
  return { applicationId: job.applicationId, document: input.document, unitId: input.unitId };
}

async function queuedAttempt(tx: Tx, job: Job): Promise<Attempt | null> {
  const unit = unitOf(job);
  if (!unit || !(await installed(tx))) return null;
  const [row] = await tx.$queryRaw<Current[]>`
    SELECT "attemptRevision" FROM "MobileRegenerationAttempt"
    WHERE "jobId"=${job.id} AND "applicationId"=${unit.applicationId}
      AND "unitId"=${unit.unitId} AND "kind"=${unit.document}
      AND "phase"='QUEUED' AND "providerStarted"=FALSE AND "supersededAt" IS NULL`;
  return row ? { jobId: job.id, attemptRevision: Number(row.attemptRevision) } : null;
}

// Keep a minimal tombstone even after the legacy Job is swept. Never invent
// a revision or a negative provider marker for a pre-migration execution.
async function quarantineLegacy(tx: Tx, job: Job) {
  const unit = unitOf(job);
  if (!unit || !(await installed(tx))) return;
  const now = new Date().toISOString();
  await tx.$executeRaw`
    INSERT INTO "MobileRegenerationAttempt"
      ("jobId","applicationId","kind","unitId","attemptRevision","phase","providerStarted","createdAt","finishedAt")
    VALUES (${job.id},${unit.applicationId},${unit.document},${unit.unitId},NULL,'LEGACY_UNKNOWN',NULL,${now},${now})
    ON CONFLICT DO NOTHING`;
}

// A legacy job may already have failed before migration 002. Preserve only
// its unit identity before deleting potentially sensitive job data.
export async function preserveUnknownOutcomes(tx: Tx, expired: Prisma.JobWhereInput) {
  const jobs = await tx.job.findMany({
    where: { AND: [expired, { type: { in: ["regenerate-unit", "write-document", "refine"] }, error: OUTCOME_UNKNOWN }] },
    select: { id: true, type: true, input: true, applicationId: true },
  });
  for (const job of jobs) {
    if (isMobile(job.input)) await quarantineLegacy(tx, job);
  }
}

export async function claimMobile(job: Job): Promise<Attempt | null> {
  return prisma.$transaction(async (tx) => {
    const attempt = await queuedAttempt(tx, job);
    const { count } = await tx.job.updateMany({
      where: { id: job.id, status: "QUEUED" },
      data: attempt ? { status: "RUNNING", startedAt: new Date() }
        : { status: "FAILED", error: OUTCOME_UNKNOWN, finishedAt: new Date() },
    });
    if (!count) return null;
    if (!attempt) {
      await quarantineLegacy(tx, job);
      return null;
    }
    requireOne(await tx.$executeRaw`
      UPDATE "MobileRegenerationAttempt" SET "phase"='PREPARING'
      WHERE "jobId"=${job.id} AND "attemptRevision"=${attempt.attemptRevision}
        AND "phase"='QUEUED' AND "providerStarted"=FALSE AND "supersededAt" IS NULL`);
    return attempt;
  });
}

export async function markProviderStarted(attempt: Attempt, tx: Tx = prisma) {
  // The caller must wait for commit before delegating to the provider.
  requireOne(await tx.$executeRaw`
    UPDATE "MobileRegenerationAttempt"
    SET "phase"='PROVIDER_STARTED',"providerStarted"=TRUE,"providerStartedAt"=${new Date().toISOString()}
    WHERE "jobId"=${attempt.jobId} AND "attemptRevision"=${attempt.attemptRevision}
      AND "phase"='PREPARING' AND "providerStarted"=FALSE AND "supersededAt" IS NULL`);
}

export async function fenceDocument(tx: Tx, attempt: Attempt) {
  requireOne(await tx.$executeRaw`
    UPDATE "MobileRegenerationAttempt" SET "phase"='COMMITTED'
    WHERE "jobId"=${attempt.jobId} AND "attemptRevision"=${attempt.attemptRevision}
      AND "phase"='PROVIDER_STARTED' AND "providerStarted"=TRUE AND "supersededAt" IS NULL`);
}

export async function completeMobile(attempt: Attempt, result: Prisma.InputJsonValue) {
  return prisma.$transaction((tx) => completeMobileIn(tx, attempt, result));
}

export async function completeMobileIn(tx: Tx, attempt: Attempt, result: Prisma.InputJsonValue) {
  const changed = typeof result === "object" && "outcome" in result && result.outcome === "changed";
  const now = new Date();
  requireOne((await tx.job.updateMany({
    where: { id: attempt.jobId, status: "RUNNING" },
    data: { status: "DONE", result, finishedAt: now },
  })).count);
  requireOne(await tx.$executeRaw`
    UPDATE "MobileRegenerationAttempt" SET "phase"='SUCCEEDED',"finishedAt"=${now.toISOString()}
    WHERE "jobId"=${attempt.jobId} AND "attemptRevision"=${attempt.attemptRevision}
      AND "supersededAt" IS NULL AND ("phase"='COMMITTED' OR ("phase"='PREPARING' AND ${changed}))`);
}

// Recovery and cancellation use the same CAS as a worker failure. A stale
// worker cannot finish a newer job or reverse a terminal decision.
export async function stopMobile(job: Job, status: "QUEUED" | "RUNNING", captured?: Attempt, recover = false) {
  return prisma.$transaction(async (tx) => {
    if (recover && status === "QUEUED" && await queuedAttempt(tx, job)) return "enqueue";
    const now = new Date();
    const { count } = await tx.job.updateMany({
      where: { id: job.id, status },
      data: { status: "FAILED", error: OUTCOME_UNKNOWN, finishedAt: now },
    });
    if (!count) return "stale";
    // Serialize classification with both marker commit and document commit.
    const [row] = await installed(tx) ? await tx.$queryRaw<Current[]>`
      UPDATE "MobileRegenerationAttempt" SET "phase"="phase"
      WHERE "jobId"=${job.id} AND "supersededAt" IS NULL
      RETURNING "attemptRevision","phase"` : [];
    if (!row && !captured) {
      await quarantineLegacy(tx, job);
      return "failed";
    }
    if (!row || !row.attemptRevision || (captured && captured.jobId !== job.id)) throw new Error("Invalid mobile execution.");
    const revision = captured?.attemptRevision ?? Number(row.attemptRevision);
    const before = row.phase === (status === "QUEUED" ? "QUEUED" : "PREPARING");
    requireOne(await tx.$executeRaw`
      UPDATE "MobileRegenerationAttempt"
      SET "phase"=${before ? "FAILED_PRE_PROVIDER" : "QUARANTINED"},"finishedAt"=${now.toISOString()}
      WHERE "jobId"=${job.id} AND "attemptRevision"=${revision} AND "supersededAt" IS NULL
        AND "phase"=${row.phase} AND "phase" IN ('QUEUED','PREPARING','PROVIDER_STARTED','COMMITTED')`);
    if (before) await tx.job.update({ where: { id: job.id }, data: { error: PRE_PROVIDER_ERROR } });
    return "failed";
  });
}
