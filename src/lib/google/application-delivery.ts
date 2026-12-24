import "server-only";
import type { Prisma } from "@/generated/prisma/client";
import { prisma } from "@/lib/prisma";
import { usesSqlite } from "@/lib/database";
import type { loadGoogleAccount } from "./account";
import { GoogleError } from "./errors";
import { sendMail } from "./gmail";
import type { OutgoingMail } from "./mime";
import { draftRevision } from "./reply-draft";

const uncertain = () => new GoogleError("unavailable", "Delivery is unconfirmed. Check Gmail Sent before taking any further action.");
export const staleMail = () => new GoogleError("unavailable", "The message or account changed. Review it again before sending.");
type Tx = Prisma.TransactionClient;
type Sent = { id: string; threadId: string };
export type MobileDelivery = {
  receipt: string;
  verify: (tx: Tx) => Promise<void>;
};

// Inbox replies use bare hex digests. These separate namespaces survive
// application deletion and deliberately cannot collide with inbox receipts.
export async function deliverApplicationMail<T>(input: {
  id: string;
  account: NonNullable<Awaited<ReturnType<typeof loadGoogleAccount>>>;
  mail: OutgoingMail;
  fromName: string;
  previousThread?: string | null;
  threadId?: string;
  mobile?: MobileDelivery;
  verify: (tx: Tx) => Promise<void>;
  complete: (tx: Tx, sent: Sent) => Promise<T>;
}): Promise<T> {
  const { id, account, mail, threadId, verify, complete } = input;
  const incomingHash = (threadId ? "follow-up:" : "application:") + draftRevision(id);
  const bodyHash = draftRevision(JSON.stringify([input.previousThread ?? null, mail.to, mail.subject, mail.body.replace(/\r?\n/g, "\r\n")]));
  const lock = async (tx: Tx) => {
    if (await tx.$executeRaw`UPDATE "Application" SET id=id WHERE id=${id}` !== 1) throw staleMail();
  };
  let reserved = false;
  const reserve = async () => {
    await prisma.$transaction(async (tx) => {
      await lock(tx);
      await input.mobile?.verify(tx);
      await verify(tx);
      const current = await tx.googleAccount.findUnique({ where: { id: "google" } });
      if (!current?.refreshTokenEnc || current.email !== account.email ||
          current.scopes !== account.scopes || current.refreshTokenEnc !== account.refreshTokenEnc) throw staleMail();
      const prior = await tx.gmailReplyDelivery.findFirst({ where: { incomingHash, OR: [{ sentId: null }, { bodyHash }] } });
      if (prior) {
        if (!prior.sentId) throw uncertain();
        throw new GoogleError("unavailable", "This message was already sent. Check Gmail Sent.");
      }
      await tx.gmailReplyDelivery.create({ data: { incomingHash, bodyHash, mobileReceipt: input.mobile?.receipt } });
    });
    reserved = true;
  };
  try {
    const sent = await sendMail(mail, { threadId, approval: { email: account.email, reserve } });
    if (!reserved || !sent.id?.trim() || !sent.threadId?.trim() || (threadId && sent.threadId !== threadId)) throw uncertain();
    const commit = async (tx: Tx) => {
      await lock(tx);
      await tx.gmailReplyDelivery.update({ where: { incomingHash_bodyHash: { incomingHash, bodyHash }, sentId: null }, data: { sentId: sent.id } });
      await tx.emailMessage.create({ data: {
        applicationId: id, gmailId: sent.id, threadId: sent.threadId, direction: "OUTGOING",
        fromAddress: account.email.toLowerCase(), fromName: input.fromName,
        toAddress: mail.to, subject: mail.subject, body: mail.body, sentAt: new Date(), handledAt: new Date(),
      } });
      return complete(tx, sent);
    };
    return await (usesSqlite() ? prisma.$transaction(commit) : prisma.$transaction(commit, { isolationLevel: "RepeatableRead" }));
  } catch (cause) {
    if (reserved) throw uncertain();
    throw cause;
  }
}
