import "server-only";
import { z } from "zod";
import { Prisma } from "@/generated/prisma/client";
import { usesSqlite } from "@/lib/database";
import { prisma } from "@/lib/prisma";
import { markProviderStarted, type Attempt } from "./mobile-attempt";

const id = z.string().min(1).max(100);
export const documentScope = z.strictObject({
  tokenId: id, profileId: id, applicationId: id,
  kind: z.enum(["RESUME", "COVER_LETTER"]),
  expectedApplicationRevision: z.iso.datetime({ offset: true }),
  original: z.strictObject({ id, revision: z.iso.datetime({ offset: true }) }).nullable(),
});
export type DocumentScope = z.infer<typeof documentScope>;
export class DocumentAIError extends Error {
  constructor(readonly status: number) { super("Document AI request unavailable."); }
}

export async function authorizeAI(tx: Prisma.TransactionClient, scope: Pick<DocumentScope, "applicationId" | "profileId" | "tokenId">, write: boolean) {
  const { tokenId, applicationId, profileId } = scope;
  await tx.$executeRaw`UPDATE "Application" SET id=id WHERE id=${applicationId}`;
  const tokens = await tx.$queryRaw<{ readOnly: boolean }[]>`
    SELECT "readOnly" FROM "PersonalToken" WHERE id=${tokenId}
      AND ("expiresAt" IS NULL OR "expiresAt" > ${new Date()})
      ${usesSqlite() ? Prisma.empty : Prisma.sql`FOR SHARE`}`;
  if (!tokens.length || (write && tokens[0].readOnly)) throw new DocumentAIError(401);
  const app = await tx.application.findFirst({
    where: { id: applicationId, profileId, archivedAt: null, awaitingReview: false },
    select: { updatedAt: true, profileId: true },
  });
  if (!app) throw new DocumentAIError(404);
  return app;
}

export async function checkAI(tx: Prisma.TransactionClient, scope: DocumentScope) {
  const { applicationId, kind, original } = scope;
  const app = await authorizeAI(tx, scope, true);
  if (app.updatedAt.getTime() !== Date.parse(scope.expectedApplicationRevision)) throw new DocumentAIError(409);
  if (original) await tx.$executeRaw`UPDATE "Document" SET id=id WHERE id=${original.id} AND "applicationId"=${applicationId}`;
  const doc = await tx.document.findUnique({
    where: { applicationId_kind: { applicationId, kind } }, select: { id: true, updatedAt: true },
  });
  if (original ? doc?.id !== original.id || doc.updatedAt.getTime() !== Date.parse(original.revision) : !!doc) {
    throw new DocumentAIError(409);
  }
  return app;
}

export async function beginAI(scope: DocumentScope, attempt: Attempt, signal: AbortSignal) {
  signal.throwIfAborted();
  await prisma.$transaction(async (tx) => {
    await checkAI(tx, scope);
    await markProviderStarted(attempt, tx);
  });
  signal.throwIfAborted();
}
