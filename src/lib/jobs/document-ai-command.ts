import "server-only";
import { createHash } from "node:crypto";
import { z } from "zod";
import type { Prisma } from "@/generated/prisma/client";
import { usesSqlite } from "@/lib/database";
import { prisma } from "@/lib/prisma";
import { authorizeAI, checkAI, DocumentAIError, documentScope } from "./document-ai-scope";
import { sourceOf } from "./document-guard";
import { allocateAttempt, lockCurrent, wholeDocument } from "./mobile-attempt";
import { refineJob, refineJobKey } from "./refine";
import { enqueueJob } from "./runner";
import { writeDocumentJob, writeDocumentJobKey } from "./write-document";

const common = documentScope.pick({ applicationId: true, profileId: true, kind: true });
const start = documentScope.omit({ tokenId: true }).extend({
  idempotencyKey: z.string().min(16).max(128).regex(/^[\x21-\x7E]+$/),
});
export const aiRequest = z.discriminatedUnion("operation", [
  start.extend({ operation: z.literal("generate"), original: z.null() }),
  start.extend({ operation: z.literal("refine"), original: documentScope.shape.original.unwrap(),
    request: z.string().trim().min(1).max(2000).regex(/^[^\0]+$/) }),
  common.extend({ operation: z.literal("status"), jobId: z.string().min(1).max(100) }),
]);
type Request = z.infer<typeof aiRequest>;
const digest = (value: unknown) => createHash("sha256").update(JSON.stringify(value)).digest("hex");

export async function documentAI(input: Request, tokenId: string) {
  const { applicationId, profileId, kind } = input;
  const identity = { applicationId, profileId, tokenId, kind };
  const result = await prisma.$transaction(async (tx) => {
    if (input.operation === "status") {
      await authorizeAI(tx, identity, false);
      return { jobId: input.jobId, created: false, replayed: false };
    }
    const { idempotencyKey, ...payload } = input;
    const key = digest(["document-ai", tokenId, idempotencyKey]);
    const operation = `document-ai:${digest(payload)}`;
    if (!usesSqlite()) await tx.$queryRaw`SELECT pg_advisory_xact_lock(hashtext(${key})) IS NULL AS "locked"`;
    await authorizeAI(tx, identity, true);
    const [receipt] = await tx.$queryRaw<{ operation: string; resourceId: string }[]>`
      SELECT "operation","resourceId" FROM "MobileRequest" WHERE "key"=${key} AND "tokenId"=${tokenId}`;
    if (receipt) {
      if (receipt.operation !== operation) throw new DocumentAIError(409);
      return { jobId: receipt.resourceId, created: false, replayed: true };
    }
    const mobileScope = documentScope.parse({ ...identity, expectedApplicationRevision: input.expectedApplicationRevision, original: input.original });
    const source = sourceOf(await checkAI(tx, mobileScope));
    const slot = wholeDocument(applicationId);
    const current = await lockCurrent(tx, slot, true);
    const blocked = await tx.$queryRaw<unknown[]>`
      SELECT 1 FROM "MobileRegenerationAttempt" WHERE "applicationId"=${applicationId}
        AND "supersededAt" IS NULL AND "phase" <> 'SUCCEEDED' LIMIT 1`;
    if (blocked.length || await tx.job.count({ where: {
      applicationId, type: { in: ["write-document", "refine", "regenerate-unit"] }, status: { in: ["QUEUED", "RUNNING"] },
    } })) throw new DocumentAIError(409);
    const base = { applicationId, source, mobileScope };
    const data = input.operation === "generate" ? {
      type: writeDocumentJob.type, key: writeDocumentJobKey(applicationId, kind),
      input: writeDocumentJob.input.parse({ ...base, kind }),
    } : {
      type: refineJob.type, key: refineJobKey(applicationId),
      input: refineJob.input.parse({ ...base, request: input.request, viewing: kind, target: null, mode: "change",
        messageId: (await tx.chatMessage.create({ data: { applicationId, role: "USER", text: input.request } })).id }),
    };
    const job = await tx.job.create({ data: { ...data, applicationId, input: data.input as Prisma.InputJsonValue } });
    await allocateAttempt(tx, slot, job.id, current);
    await tx.$executeRaw`INSERT INTO "MobileRequest" ("key","tokenId","operation","resourceId","createdAt")
      VALUES (${key},${tokenId},${operation},${job.id},${new Date()})`;
    return { jobId: job.id, created: true, replayed: false };
  });
  if (result.created) {
    if (input.operation === "generate") enqueueJob(writeDocumentJob, result.jobId);
    else enqueueJob(refineJob, result.jobId);
  }
  const body = await prisma.$transaction(async (tx) => {
    await authorizeAI(tx, identity, false);
    const job = await tx.job.findFirst({ where: { id: result.jobId, applicationId, type: { in: ["write-document", "refine"] } },
      select: { status: true, input: true } });
    if (!job) throw new DocumentAIError(result.replayed ? 410 : 404);
    const scope = documentScope.safeParse((job.input as { mobileScope?: unknown } | null)?.mobileScope);
    if (!scope.success || scope.data.tokenId !== tokenId || scope.data.profileId !== profileId ||
        scope.data.applicationId !== applicationId || scope.data.kind !== kind) throw new DocumentAIError(404);
    const [attempt] = await tx.$queryRaw<{ phase: string }[]>`
      SELECT "phase" FROM "MobileRegenerationAttempt" WHERE "jobId"=${result.jobId}
      AND "applicationId"=${applicationId} AND "kind"='DOCUMENT_AI' AND "unitId"='application'`;
    const phase = attempt?.phase;
    const status = phase === "SUCCEEDED" ? "DONE" : phase === "FAILED_PRE_PROVIDER" ? "FAILED" :
      phase === "QUEUED" ? "QUEUED" : ["PREPARING", "PROVIDER_STARTED"].includes(phase) ? "RUNNING" : "UNKNOWN";
    return { jobId: result.jobId, status };
  });
  return { ...result, body };
}
