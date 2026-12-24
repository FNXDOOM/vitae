import "server-only";
import { createHmac, timingSafeEqual } from "node:crypto";
import { z } from "zod";
import { authorizeAI, DocumentAIError } from "@/lib/jobs/document-ai-scope";
import { deriveKey } from "@/lib/keys";
import { prisma } from "@/lib/prisma";
import { hasScopes } from "./oauth";
import { draftRevision } from "./reply-draft";
import { replySubject, sendReply } from "./send";

const id = z.string().regex(/^[a-zA-Z0-9_-]{1,100}$/);
const digest = z.string().regex(/^[a-f0-9]{64}$/);
const scopeFields = { applicationId: id, profileId: id };
export const replyInput = z.discriminatedUnion("operation", [
  z.strictObject({ ...scopeFields, operation: z.literal("status"), receipt: digest }),
  z.strictObject({ ...scopeFields, operation: z.literal("reply"), emailId: id, revision: digest,
    confirmation: z.string().regex(/^\d{13}\.[a-f0-9]{64}$/).optional() }),
]);

export async function mobileReply(input: z.infer<typeof replyInput>, tokenId: string) {
  const { applicationId, profileId } = input;
  const scope = { applicationId, profileId, tokenId };
  const receiptKey = (receipt: string) => draftRevision(JSON.stringify([scope, receipt]));
  if (input.operation === "status") {
    return prisma.$transaction(async (tx) => {
      await authorizeAI(tx, scope, true);
      const delivery = await tx.gmailReplyDelivery.findUnique({ where: { mobileReceipt: receiptKey(input.receipt) } });
      return { status: delivery?.sentId ? "SENT" : "UNKNOWN" };
    });
  }
  const { emailId, revision, confirmation } = input;
  const expires = confirmation ? Number(confirmation.split(".")[0]) : Date.now() + 300_000;
  const latest = {
    where: { applicationId, direction: "INCOMING" as const, dismissedAt: null, handledAt: null },
    orderBy: [{ sentAt: "desc" as const }, { id: "desc" as const }],
  };
  const { email, account, updatedAt } = await prisma.$transaction(async (tx) => {
    const app = await authorizeAI(tx, scope, true);
    const email = await tx.emailMessage.findFirst(latest);
    if (!email || email.id !== emailId || draftRevision(email.replyDraft) !== revision) throw new DocumentAIError(409);
    const account = await tx.googleAccount.findUnique({ where: { id: "google" } });
    if (!account?.refreshTokenEnc || !hasScopes(account.scopes, "send")) throw new DocumentAIError(403);
    const existing = await tx.gmailReplyDelivery.findFirst({ where: { incomingHash: draftRevision(email.gmailId),
      OR: [{ sentId: null }, { bodyHash: draftRevision(email.replyDraft.replace(/\r?\n/g, "\r\n")) }] } });
    if (existing) throw new DocumentAIError(409);
    return { email, account: account.email, updatedAt: app.updatedAt };
  });
  const to = email.fromAddress;
  const subject = replySubject(email.subject);
  const body = email.replyDraft;
  // Only bare mailboxes; no display names or lists in the outgoing address headers.
  if (![account, to].every((address) => address.length <= 320 && z.email().safeParse(address).success) ||
      !email.gmailId.trim() || !email.threadId.trim() || /[\r\n\0]/.test(email.messageId) ||
      /[\r\n\0]/.test(subject) || subject.length > 1000 || !body.trim() || body.length > 20000 ||
      /\0|\[…\]|\[\.\.\.\]/.test(body) || expires <= Date.now()) throw new DocumentAIError(409);
  const review = { account, to, subject, body };
  const context = (source: Pick<typeof email, "gmailId" | "threadId" | "messageId" | "subject" | "fromAddress">) =>
    [source.gmailId, source.threadId, source.messageId, source.subject, source.fromAddress];
  const signature = createHmac("sha256", deriveKey("mobile-internal"))
    .update(JSON.stringify(["gmail-reply-v1", scope, updatedAt, emailId, revision, context(email), review, expires])).digest("hex");
  const proof = `${expires}.${signature}`;
  const receipt = draftRevision(proof);
  if (!confirmation) return { ...review, confirmation: proof, receipt };
  if (!timingSafeEqual(Buffer.from(proof), Buffer.from(confirmation))) throw new DocumentAIError(409);
  await sendReply(emailId, body, applicationId, {
    receipt: receiptKey(receipt),
    async verify(tx, sender, source) {
      const app = await authorizeAI(tx, scope, true);
      const current = await tx.emailMessage.findFirst({ ...latest, select: { id: true } });
      if (expires <= Date.now() || current?.id !== emailId || app.updatedAt.getTime() !== updatedAt.getTime() ||
          sender !== account || JSON.stringify(context(source)) !== JSON.stringify(context(email))) throw new DocumentAIError(409);
    },
  });
  return { status: "SENT" };
}
