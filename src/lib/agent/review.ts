import "server-only";
import { createHash } from "node:crypto";
import { Prisma } from "@/generated/prisma/client";
import { ActionError } from "@/lib/action";
import { usesSqlite } from "@/lib/database";
import { storePostingInTransaction } from "@/lib/postings";
import { prisma } from "@/lib/prisma";
import { DISMISSED_TRIM } from "./candidates";
import { lockAgentSearches } from "./searches";

type ReviewScope = {
  tokenId: string; profileId: string; applicationId: string;
  revision: string; applicationRevision: string; idempotencyKey: string;
};
export class ReviewAccessError extends Error {
  constructor(readonly status: 401 | 404 | 409) { super("Review unavailable."); }
}
const digest = (value: unknown) => createHash("sha256").update(JSON.stringify(value)).digest("hex");

// Serialize with attribution and the opposing decision. A replay after dismissal
// has only its device-bound receipt left; never recreate the deleted draft.
export function decidePreparedDraft(candidateId: string, decision: "approve" | "dismiss", scope?: ReviewScope) {
  return prisma.$transaction(async (tx) => {
    await lockAgentSearches(tx);
    await tx.$executeRaw`UPDATE "AgentCandidate" SET id=id WHERE id=${candidateId}`;
    if (scope) {
      const { tokenId, profileId, applicationId, revision, applicationRevision, idempotencyKey } = scope;
      const tokens = await tx.$queryRaw<{ expiresAt: Date | string | null }[]>`
        SELECT "expiresAt" FROM "PersonalToken" WHERE id=${tokenId} AND "readOnly"=FALSE
        ${usesSqlite() ? Prisma.empty : Prisma.sql`FOR SHARE`}`;
      const token = tokens[0];
      if (!token || (token.expiresAt != null && !(new Date(token.expiresAt).getTime() > Date.now()))) throw new ReviewAccessError(401);
      const key = digest(["agent-review", tokenId, idempotencyKey]);
      const operation = "agent-review:" + digest([profileId, candidateId, applicationId, revision, applicationRevision, decision]);
      const inserted = await tx.$executeRaw`
        INSERT INTO "MobileRequest" ("key","tokenId","operation","resourceId","createdAt")
        VALUES (${key},${tokenId},${operation},${applicationId},${new Date()}) ON CONFLICT ("key") DO NOTHING`;
      if (!inserted) {
        const receipt = await tx.$queryRaw<unknown[]>`SELECT 1 FROM "MobileRequest"
          WHERE "key"=${key} AND "tokenId"=${tokenId} AND operation=${operation} AND "resourceId"=${applicationId}`;
        if (!receipt.length) throw new ReviewAccessError(409);
        return { applicationId, replayed: true };
      }
    }
    const candidate = await tx.agentCandidate.findUnique({ where: { id: candidateId } });
    if (!candidate?.applicationId || candidate.status !== "DRAFTED") {
      throw new ActionError("That draft isn't ready to approve.");
    }
    const applicationId = candidate.applicationId;
    await tx.$executeRaw`UPDATE "Application" SET id=id WHERE id=${applicationId}`;
    const app = await tx.application.findUnique({ where: { id: applicationId },
      select: { profileId: true, updatedAt: true, status: true, awaitingReview: true, archivedAt: true, origin: true, sentAt: true } });
    if (!app || (scope && (applicationId !== scope.applicationId || app.profileId !== scope.profileId))) throw new ReviewAccessError(404);
    // Older connector drafts can carry manual origin or a previous sent date.
    // Only the existing non-destructive approval path accepts those records.
    const strict = scope !== undefined || decision === "dismiss";
    if (!app.awaitingReview || app.status !== "DRAFT" || app.archivedAt || (strict && (app.sentAt || app.origin !== "AGENT")) ||
      (scope && (Date.parse(scope.revision) !== candidate.updatedAt.getTime() || Date.parse(scope.applicationRevision) !== app.updatedAt.getTime()))) {
      throw new ActionError("The draft changed. Reopen it before deciding.");
    }
    const found = { ...candidate, postedAt: candidate.postedAt?.toISOString() ?? null };
    if (decision === "approve") {
      const posting = await storePostingInTransaction(tx, found);
      await tx.agentCandidate.update({ where: { id: candidateId }, data: { status: "APPROVED" } });
      await tx.application.update({ where: { id: applicationId }, data: { awaitingReview: false,
        updatedAt: new Date(Math.max(Date.now(), app.updatedAt.getTime() + 1)) } });
      await tx.posting.updateMany({ where: { id: posting.id, applicationId: null }, data: { applicationId } });
    } else {
      const now = new Date();
      const posting = await storePostingInTransaction(tx, found, { dismissedAt: now, dismissReason: "", savedAt: null, seenAt: now, archivedAt: null });
      if (scope && posting.applicationId && posting.applicationId !== applicationId) throw new ReviewAccessError(409);
      await tx.posting.update({ where: { id: posting.id }, data: { description: "", complete: false } });
      await tx.agentCandidate.update({ where: { id: candidateId }, data: { status: "DISMISSED", ...DISMISSED_TRIM } });
      await tx.agentCandidateSearch.deleteMany({ where: { candidateId } });
      await tx.application.delete({ where: { id: applicationId } });
    }
    return { applicationId, replayed: false };
  });
}
