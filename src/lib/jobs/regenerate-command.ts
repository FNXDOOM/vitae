import "server-only";

import { createHash } from "node:crypto";

import { z } from "zod";

import { Prisma } from "@/generated/prisma/client";
import { DocumentKind, JobStatus } from "@/generated/prisma/enums";
import { WRITTEN_EMAIL_UNITS } from "@/lib/application-email";
import { unitsSchema } from "@/lib/application-data";
import { usesSqlite } from "@/lib/database";
import { updateDocuments } from "@/lib/document-units";
import { isFrameUnit, withFrame, WRITTEN_FRAME_UNITS } from "@/lib/letter-frame";
import { prisma } from "@/lib/prisma";
import { isPublicationUnit, isVerbatimUnit } from "@/lib/unit-text";

import { allocateAttempt, lockCurrent, wholeDocumentBlocked } from "./mobile-attempt";
import { applicationIdSchema, mobileScopeSchema, regenerateUnitInputSchema, regenerateUnitJob, unitIdSchema, unitJobKey } from "./regenerate-unit";
import { enqueueJob, OUTCOME_UNKNOWN } from "./runner";

const PART_GONE = "That part of the document no longer exists. Reload the page to see what's there now.";
const ACTIVE_CONFLICT = "This part is already being rewritten. Reload the document before trying again.";
const PAYLOAD_CONFLICT = "This idempotency key was already used for a different regeneration request.";
const PROFILE_CONFLICT = "This application is not in that profile. Reload the document and try again.";
const VISIBILITY_CONFLICT = "This application isn't available for mobile regeneration. Reload it and try again.";
const STALE_DOCUMENT = "This document changed since it was opened. Reload it and try again.";
const EXPIRED_REQUEST = "This regeneration request no longer has a job. Start a new request.";

export type StartUnitRegenerationResult = { jobId: string; created: boolean; replayed: boolean };
export type StartUnitRegenerationErrorCode = "invalid" | "unauthorized" | "not-found" | "conflict" | "expired";

/** An expected command failure that a browser or mobile adapter can map to its own error contract. */
export class StartUnitRegenerationError extends Error {
  constructor(
    readonly code: StartUnitRegenerationErrorCode,
    message: string,
  ) {
    super(message);
    this.name = "StartUnitRegenerationError";
  }
}

export class StartUnitRegenerationConflictError extends StartUnitRegenerationError {
  constructor(message: string) {
    super("conflict", message);
    this.name = "StartUnitRegenerationConflictError";
  }
}

export class StartUnitRegenerationExpiredError extends StartUnitRegenerationError {
  constructor(message: string) {
    super("expired", message);
    this.name = "StartUnitRegenerationExpiredError";
  }
}

const VISIBLE_ASCII = /^[\x21-\x7E]+$/;
const idempotencyKeySchema = z.string().min(16).max(128).regex(VISIBLE_ASCII);
const operationNameSchema = z.string().min(1).max(100).regex(VISIBLE_ASCII);

const commandSchema = z.object({
  applicationId: applicationIdSchema,
  document: z.enum(DocumentKind),
  unitId: unitIdSchema,
  /** Browser compatibility for a frame an older letter only showed. */
  shown: z.string().trim().min(1).max(2000).optional(),
  mobileScope: mobileScopeSchema.optional(),
  /** Command-only mobile idempotency data; neither is stored in the job input. */
  idempotencyKey: idempotencyKeySchema.optional(),
  operationName: operationNameSchema.optional(),
});

export type StartUnitRegenerationInput = z.input<typeof commandSchema>;
type Command = z.output<typeof commandSchema>;
type MobileScope = z.infer<typeof mobileScopeSchema>;
type MobileCommand = { scope: MobileScope; key: string; operation: string };
type MobileRequestRow = { operation: string; resourceId: string };
type MobileApplication = { profileId: string | null; archivedAt: Date | null; awaitingReview: boolean };

// Stored rows predate the stricter mobile validation. Read their identity leniently so
// browser deduplication and quarantine still see every previously valid active job.
const storedUnitJobInputSchema = regenerateUnitInputSchema.extend({
  applicationId: z.string().min(1),
  unitId: z.string().min(1),
  mobileScope: z.object({ profileId: z.string().min(1), tokenId: z.string().min(1), documentRevision: z.string().min(1) }).optional(),
});

function assertMobileApplication(application: MobileApplication, mobile: MobileCommand): void {
  if (application.profileId !== mobile.scope.profileId) throw new StartUnitRegenerationConflictError(PROFILE_CONFLICT);
  if (application.archivedAt !== null || application.awaitingReview) throw new StartUnitRegenerationConflictError(VISIBILITY_CONFLICT);
}

const sha256 = (value: string) => createHash("sha256").update(value, "utf8").digest("hex");

/** The fixed property order is the canonical logical-payload format shared by retries and status reads. */
export function mobileOperationHash(input: {
  profileId: string;
  applicationId: string;
  kind: DocumentKind;
  unitId: string;
  expectedDocumentRevision: string;
}): string {
  return sha256(JSON.stringify({
    profile: input.profileId,
    application: input.applicationId,
    kind: input.kind,
    unit: input.unitId,
    expectedDocumentRevision: input.expectedDocumentRevision,
  }));
}

function mobileCommand(command: Command, idempotencyKey: string): MobileCommand {
  const scope = command.mobileScope!;
  const operationName = command.operationName ?? regenerateUnitJob.type;
  const operationHash = mobileOperationHash({
    profileId: scope.profileId,
    applicationId: command.applicationId,
    kind: command.document,
    unitId: command.unitId,
    expectedDocumentRevision: scope.documentRevision,
  });
  return {
    scope,
    key: sha256(`${scope.tokenId}\n${operationName}\n${idempotencyKey}`),
    operation: `${operationName}:${operationHash}`,
  };
}

async function insertMobileRequest(tx: Prisma.TransactionClient, mobile: MobileCommand, jobId: string): Promise<void> {
  await tx.$executeRaw`
    INSERT INTO "MobileRequest" ("key", "tokenId", "operation", "resourceId", "createdAt")
    VALUES (${mobile.key}, ${mobile.scope.tokenId}, ${mobile.operation}, ${jobId}, ${new Date()})
  `;
}

const invalid = (message: string) => new StartUnitRegenerationError("invalid", message);
const notFound = () => new StartUnitRegenerationError("not-found", PART_GONE);

/**
 * Starts one unit rewrite, or follows compatible work already under way.
 * Mobile idempotency is checked before document freshness and active-job
 * rules. The job and its MobileRequest mapping commit together; only a newly
 * created job is enqueued, after that commit.
 */
export async function startUnitRegeneration(input: StartUnitRegenerationInput): Promise<StartUnitRegenerationResult> {
  const parsed = commandSchema.safeParse(input);
  if (!parsed.success) throw invalid("Choose a valid regeneration request.");
  const command = parsed.data;
  const frame = command.document === DocumentKind.COVER_LETTER && isFrameUnit(command.unitId);

  if (command.mobileScope && command.document === DocumentKind.EMAIL) {
    throw invalid("Email regeneration isn't available on mobile.");
  }
  // The sender, date and signature come from the profile and the day, not the AI (E8-11).
  if ((frame && !WRITTEN_FRAME_UNITS.has(command.unitId)) || (command.document === DocumentKind.EMAIL && !WRITTEN_EMAIL_UNITS.has(command.unitId))) {
    throw invalid("This part isn't written by the AI. Edit it instead.");
  }
  // A certification or publication is the user's own (#293, #218).
  if (command.document === DocumentKind.RESUME && isVerbatimUnit(command.unitId)) {
    throw invalid(`A ${isPublicationUnit(command.unitId) ? "publication" : "certification"} stays as you wrote it. Edit it instead.`);
  }
  if (command.mobileScope && !command.idempotencyKey) throw invalid("A mobile regeneration needs an idempotency key.");
  // `shown` is the browser's compatibility path for older letters. Mobile requests use the stored document revision.
  if (command.mobileScope && command.shown !== undefined) throw invalid("Mobile regeneration uses the stored document frame.");
  const mobile = command.mobileScope ? mobileCommand(command, command.idempotencyKey!) : null;

  // Preserve the browser's existing frame materialization, including when it follows an active job.
  if (!mobile && frame && command.shown) {
    await updateDocuments(command.applicationId, async (documents) => {
      const units = documents[command.document];
      if (units && !units.some((entry) => entry.id === command.unitId)) {
        documents[command.document] = withFrame(units, { [command.unitId]: command.shown! });
      }
    });
  }

  const result = await prisma.$transaction(async (tx): Promise<StartUnitRegenerationResult> => {
    // Lock ordering is identical for every mobile command: request key, then application row.
    if (mobile && !usesSqlite()) {
      await tx.$queryRaw`SELECT pg_advisory_xact_lock(hashtext(${mobile.key})) IS NULL AS "locked"`;
    }
    // A no-op write takes the application row lock on PostgreSQL. SQLite's adapter serializes this write transaction.
    const applicationLocked = await tx.$executeRaw`UPDATE "Application" SET id = id WHERE id = ${command.applicationId}`;

    let request: MobileRequestRow | undefined;
    if (mobile) {
      // The RPC may have authenticated before revocation and key cleanup.
      // Hold the token through commit; SQLite already holds the write lock.
      const tokens = await tx.$queryRaw<unknown[]>`
        SELECT 1 FROM "PersonalToken"
        WHERE id = ${mobile.scope.tokenId} AND "readOnly" = FALSE
          AND ("expiresAt" IS NULL OR "expiresAt" > ${new Date()})
        ${usesSqlite() ? Prisma.empty : Prisma.sql`FOR SHARE`}`;
      if (!tokens.length) throw new StartUnitRegenerationError("unauthorized", "Device authorization expired.");
      [request] = await tx.$queryRaw<MobileRequestRow[]>`
        SELECT "operation", "resourceId" FROM "MobileRequest" WHERE "key" = ${mobile.key}
      `;
      // A key reused for another payload conflicts before any current-state validation.
      if (request && request.operation !== mobile.operation) throw new StartUnitRegenerationConflictError(PAYLOAD_CONFLICT);
    }

    // One current application read serves both new commands and idempotent replays.
    const application = applicationLocked === 0
      ? null
      : await tx.application.findUnique({
          where: { id: command.applicationId },
          select: { profileId: true, archivedAt: true, awaitingReview: true },
        });
    if (request && mobile) {
      if (!application) throw new StartUnitRegenerationExpiredError(EXPIRED_REQUEST);
      assertMobileApplication(application, mobile);
      const job = await tx.job.findUnique({ where: { id: request.resourceId }, select: { id: true } });
      if (!job) throw new StartUnitRegenerationExpiredError(EXPIRED_REQUEST);
      return { jobId: job.id, created: false, replayed: true };
    }

    // Freshness and active checks still come after idempotency and current visibility.
    if (!application) throw notFound();
    if (mobile) assertMobileApplication(application, mobile);
    if (await wholeDocumentBlocked(tx, command.applicationId)) throw new StartUnitRegenerationConflictError(ACTIVE_CONFLICT);
    const current = await lockCurrent(tx, command, !!mobile);
    if (current?.phase === "QUARANTINED" || current?.phase === "LEGACY_UNKNOWN") {
      throw new StartUnitRegenerationConflictError(OUTCOME_UNKNOWN);
    }

    const row = await tx.document.findUnique({
      where: { applicationId_kind: { applicationId: command.applicationId, kind: command.document } },
      select: { units: true, updatedAt: true },
    });
    if (!row) throw notFound();
    if (mobile) {
      const expected = Date.parse(mobile.scope.documentRevision);
      if (!Number.isFinite(expected) || expected !== row.updatedAt.getTime()) {
        throw new StartUnitRegenerationConflictError(STALE_DOCUMENT);
      }
    }
    const unit = unitsSchema.parse(row.units).find((entry) => entry.id === command.unitId);
    if (!unit) throw notFound();
    const from = unit.text;

    const jobs = await tx.job.findMany({
      where: {
        applicationId: command.applicationId,
        type: regenerateUnitJob.type,
        OR: [{ status: { in: [JobStatus.QUEUED, JobStatus.RUNNING] } }, { error: OUTCOME_UNKNOWN }],
      },
      orderBy: { createdAt: "asc" },
      select: { id: true, status: true, error: true, input: true },
    });
    const matching = jobs.flatMap((job) => {
      const parsedInput = storedUnitJobInputSchema.safeParse(job.input);
      if (
        !parsedInput.success ||
        parsedInput.data.applicationId !== command.applicationId ||
        parsedInput.data.document !== command.document ||
        parsedInput.data.unitId !== command.unitId
      ) {
        return [];
      }
      return [{ job, input: parsedInput.data }];
    });

    // An interrupted mobile provider call quarantines this unit for both kinds of caller.
    for (const candidate of matching) {
      if (candidate.job.error === OUTCOME_UNKNOWN && candidate.input.mobileScope) {
        throw new StartUnitRegenerationConflictError(OUTCOME_UNKNOWN);
      }
    }

    const active = matching.filter(({ job }) => job.status === JobStatus.QUEUED || job.status === JobStatus.RUNNING);
    if (active.length > 0) {
      if (!mobile) {
        // Browser callers follow any active unit job, oldest first, whatever its scope.
        return { jobId: active[0].job.id, created: false, replayed: false };
      }

      if (active.length !== 1) throw new StartUnitRegenerationConflictError(ACTIVE_CONFLICT);
      const existing = active[0];
      const scope = existing.input.mobileScope;
      const compatible =
        scope &&
        scope.tokenId === mobile.scope.tokenId &&
        scope.profileId === mobile.scope.profileId &&
        scope.documentRevision === mobile.scope.documentRevision &&
        existing.input.from === from;
      // In particular, never adopt a legacy/browser active job for mobile status or retry.
      if (!compatible || current?.jobId !== existing.job.id ||
          !["QUEUED", "PREPARING", "PROVIDER_STARTED", "COMMITTED"].includes(current.phase)) {
        throw new StartUnitRegenerationConflictError(ACTIVE_CONFLICT);
      }
      await insertMobileRequest(tx, mobile, existing.job.id);
      return { jobId: existing.job.id, created: false, replayed: false };
    }

    if (current && current.phase !== "SUCCEEDED" && (mobile || current.phase !== "FAILED_PRE_PROVIDER")) {
      throw new StartUnitRegenerationConflictError(ACTIVE_CONFLICT);
    }
    const jobInput = regenerateUnitJob.input.parse({
      applicationId: command.applicationId,
      document: command.document,
      unitId: command.unitId,
      from,
      ...(mobile ? { mobileScope: mobile.scope } : {}),
    });
    const job = await tx.job.create({
      data: {
        type: regenerateUnitJob.type,
        key: unitJobKey(command.applicationId),
        applicationId: command.applicationId,
        input: jobInput as Prisma.InputJsonValue,
      },
      select: { id: true },
    });
    if (mobile) {
      await allocateAttempt(tx, command, job.id, current);
      await insertMobileRequest(tx, mobile, job.id);
    }
    return { jobId: job.id, created: true, replayed: false };
  });

  if (result.created) enqueueJob(regenerateUnitJob, result.jobId);
  return result;
}
