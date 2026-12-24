import "server-only";
import { createHmac, timingSafeEqual } from "node:crypto";
import { z } from "zod";
import { authorizeAI, DocumentAIError } from "@/lib/jobs/document-ai-scope";
import { deriveKey } from "@/lib/keys";
import { prisma } from "@/lib/prisma";
import type { MobileDelivery } from "./application-delivery";
import { hasScopes } from "./oauth";
import { draftRevision } from "./reply-draft";
import { reviewApplicationEmail, reviewApplicationMessage, sendApplicationEmail, sendApplicationMessage } from "./send";

const id = z.string().regex(/^[a-zA-Z0-9_-]{1,100}$/);
const scopeFields = { applicationId: id, profileId: id };
export const deliveryInput = z.discriminatedUnion("operation", [
  z.strictObject({ ...scopeFields, operation: z.literal("deliveryStatus"), receipt: z.string().regex(/^[a-f0-9]{64}$/) }),
  z.strictObject({ ...scopeFields, operation: z.literal("delivery"), kind: z.enum(["application", "follow-up"]),
    confirmation: z.string().regex(/^\d{13}\.[a-f0-9]{64}$/).optional() }),
]);

export async function mobileDelivery(input: z.infer<typeof deliveryInput>, tokenId: string) {
  const { applicationId, profileId } = input;
  const scope = { applicationId, profileId, tokenId };
  const receiptKey = (value: string) => draftRevision(JSON.stringify(["delivery", scope, value]));
  if (input.operation === "deliveryStatus") {
    return prisma.$transaction(async (tx) => {
      await authorizeAI(tx, scope, true);
      const row = await tx.gmailReplyDelivery.findUnique({ where: { mobileReceipt: receiptKey(input.receipt) } });
      return { status: row?.sentId ? "SENT" : "UNKNOWN" };
    });
  }
  const { kind, confirmation } = input;
  const expires = confirmation ? Number(confirmation.split(".")[0]) : Date.now() + 300_000;
  const check = async (tx: Parameters<typeof authorizeAI>[0]) => {
    const app = await authorizeAI(tx, scope, true);
    const account = await tx.googleAccount.findUnique({ where: { id: "google" } });
    if (!account?.refreshTokenEnc || !hasScopes(account.scopes, "send")) throw new DocumentAIError(403);
    const incomingHash = `${kind}:${draftRevision(applicationId)}`;
    if (expires <= Date.now() || await tx.gmailReplyDelivery.count({ where: { incomingHash, ...(kind === "follow-up" && { sentId: null }) } })) {
      throw new DocumentAIError(409);
    }
    return { updatedAt: app.updatedAt.getTime(), account: account.email };
  };
  const before = await prisma.$transaction(check);
  const initial = kind === "application" ? await reviewApplicationEmail(applicationId) : null;
  const review = initial ?? await reviewApplicationMessage(applicationId);
  const { from, to, subject, body } = review;
  const attachments = initial?.attachments ?? [];
  // Require one unambiguous mailbox. Display names in incoming Gmail headers
  // are allowed only when they contain no list separators or extra addresses.
  const mailbox = /^[^<>,;@\r\n]*<([^<>]+)>$/.exec(to)?.[1] ?? to;
  if (from !== before.account || ![from, mailbox].every((address) => address.length <= 320 && z.email().safeParse(address).success) ||
      !subject.trim() || subject.length > 1000 || to.length > 500 || body.length > 20000 || /\0|\[…\]|\[\.\.\.\]/.test(body) ||
      [to, subject, ...attachments].some((v) => !v.trim() || /[\r\n\0]/.test(v))) throw new DocumentAIError(409);
  const signature = createHmac("sha256", deriveKey("mobile-internal"))
    .update(JSON.stringify(["delivery-v1", scope, kind, before, review, expires])).digest("hex");
  const proof = `${expires}.${signature}`;
  const receipt = draftRevision(proof);
  const verify: MobileDelivery["verify"] = async (tx) => {
    const current = await check(tx);
    if (current.updatedAt !== before.updatedAt || current.account !== before.account) throw new DocumentAIError(409);
  };
  if (!confirmation) {
    await prisma.$transaction(verify);
    return { account: from, to, subject, body, attachments, confirmation: proof, receipt };
  }
  if (!timingSafeEqual(Buffer.from(proof), Buffer.from(confirmation))) throw new DocumentAIError(409);
  const mobile = { receipt: receiptKey(receipt), verify };
  if (initial) await sendApplicationEmail(applicationId, initial, mobile);
  else await sendApplicationMessage(applicationId, body, review, mobile);
  return { status: "SENT" };
}
