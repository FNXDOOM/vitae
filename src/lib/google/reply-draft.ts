import "server-only";
import { createHash } from "node:crypto";
import type { Prisma } from "@/generated/prisma/client";

export const draftRevision = (text: string) => createHash("sha256").update(text).digest("hex");

export async function saveAnswer(tx: Prisma.TransactionClient, emailId: string, applicationId: string | null, expected: string, body: string) {
  const { count } = await tx.emailMessage.updateMany({
    where: { id: emailId, applicationId, replyDraft: expected, direction: "INCOMING", dismissedAt: null, handledAt: null },
    data: { replyDraft: body },
  });
  return count === 1;
}
