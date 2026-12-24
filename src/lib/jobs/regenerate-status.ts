import "server-only";

import { DocumentKind, JobStatus } from "@/generated/prisma/enums";
import { prisma } from "@/lib/prisma";

import { mobileOperationHash } from "./regenerate-command";
import { regenerateUnitInputSchema, regenerateUnitJob, unitJobKey } from "./regenerate-unit";
import { OUTCOME_UNKNOWN } from "./runner";

const FAILED_MESSAGE = "The regeneration failed.";

export type UnitRegenerationStatusInput = {
  profileId: string;
  applicationId: string;
  kind: DocumentKind;
  unitId: string;
  jobId: string;
  /** The independently verified personal-token row, never a browser identity. */
  tokenId: string;
};

/** Only metadata that is safe for the internal mobile adapter to return. */
export type UnitRegenerationStatus = {
  jobId: string;
  status: JobStatus;
  step: string | null;
  error: string | null;
  jobRevision: string;
  retryable: false;
  outcomeUnknown: boolean;
  documentRevision: string;
  currentLatestVersion: { id: string; createdAt: string } | null;
  outcome: "rewritten" | "changed" | null;
};

export type UnitRegenerationStatusErrorCode = "not-found" | "malformed-result";

export class UnitRegenerationStatusError extends Error {
  constructor(readonly code: UnitRegenerationStatusErrorCode) {
    super("The regeneration status is unavailable.");
    this.name = "UnitRegenerationStatusError";
  }
}

function notFound(): never {
  throw new UnitRegenerationStatusError("not-found");
}

/**
 * Reads one mobile job only inside its verified token, application, document,
 * unit and durable MobileRequest scope. In particular, this never falls back
 * to the runner's unscoped getJob and never adopts a browser/legacy job.
 */
export async function getUnitRegenerationStatus(
  input: UnitRegenerationStatusInput,
): Promise<UnitRegenerationStatus> {
  const job = await prisma.job.findUnique({
    where: { id: input.jobId },
    select: {
      id: true,
      type: true,
      key: true,
      applicationId: true,
      status: true,
      step: true,
      error: true,
      input: true,
      result: true,
      updatedAt: true,
      application: {
        select: {
          profileId: true,
          archivedAt: true,
          awaitingReview: true,
          documents: {
            where: { kind: input.kind },
            select: {
              updatedAt: true,
              versions: {
                orderBy: { createdAt: "desc" },
                take: 1,
                select: { id: true, createdAt: true },
              },
            },
          },
        },
      },
    },
  });
  if (!job || !job.application) notFound();

  const application = job.application;
  const document = application.documents[0];
  if (
    input.kind === DocumentKind.EMAIL ||
    job.type !== regenerateUnitJob.type ||
    job.key !== unitJobKey(input.applicationId) ||
    job.applicationId !== input.applicationId ||
    application.profileId !== input.profileId ||
    application.archivedAt !== null ||
    application.awaitingReview ||
    !document
  ) {
    notFound();
  }

  const stored = regenerateUnitInputSchema.safeParse(job.input);
  const scope = stored.success ? stored.data.mobileScope : undefined;
  if (
    !stored.success ||
    !scope ||
    stored.data.applicationId !== input.applicationId ||
    stored.data.document !== input.kind ||
    stored.data.unitId !== input.unitId ||
    scope.profileId !== input.profileId ||
    scope.tokenId !== input.tokenId
  ) {
    notFound();
  }

  // MobileRequest has no Prisma model in this spike. Its operation commits
  // with the job in startUnitRegeneration and binds this exact logical payload.
  const bindings = await prisma.$queryRaw<{ operation: string }[]>`
    SELECT "operation" FROM "MobileRequest"
    WHERE "resourceId" = ${job.id} AND "tokenId" = ${input.tokenId}
  `;
  const expectedOperation = `${regenerateUnitJob.type}:${mobileOperationHash({
    profileId: input.profileId,
    applicationId: input.applicationId,
    kind: input.kind,
    unitId: input.unitId,
    expectedDocumentRevision: scope.documentRevision,
  })}`;
  if (!bindings.some(({ operation }) => operation === expectedOperation)) notFound();

  let outcome: UnitRegenerationStatus["outcome"] = null;
  if (job.result !== null) {
    const result = regenerateUnitJob.result.safeParse(job.result);
    if (!result.success) throw new UnitRegenerationStatusError("malformed-result");
    outcome = result.data.outcome;
  } else if (job.status === JobStatus.DONE) {
    throw new UnitRegenerationStatusError("malformed-result");
  }

  const outcomeUnknown = job.error === OUTCOME_UNKNOWN;
  const latest = document.versions[0];
  return {
    jobId: job.id,
    status: job.status,
    step: job.step,
    // Job errors can contain provider or document details. Only these fixed
    // mobile-safe messages cross the internal boundary.
    error: outcomeUnknown ? OUTCOME_UNKNOWN : job.status === JobStatus.FAILED ? FAILED_MESSAGE : null,
    jobRevision: job.updatedAt.toISOString(),
    retryable: false,
    outcomeUnknown,
    documentRevision: document.updatedAt.toISOString(),
    currentLatestVersion: latest
      ? { id: latest.id, createdAt: latest.createdAt.toISOString() }
      : null,
    outcome,
  };
}
