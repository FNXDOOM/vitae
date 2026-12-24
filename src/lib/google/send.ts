import "server-only";

import { Prisma } from "@/generated/prisma/client";
import { ApplicationStatus, DocumentKind, EmailDirection, SentVia } from "@/generated/prisma/enums";
import { unitsSchema } from "@/lib/application-data";
import { emailAddresses, emailParts } from "@/lib/application-email";
import { messageDraftSchema } from "@/lib/message-draft";
import { resolveFileName } from "@/lib/file-name";
import { renderPdf } from "@/lib/pdf/render";
import { prisma } from "@/lib/prisma";
import { loadProfileName } from "@/lib/profile-data";
import { loadSettings } from "@/lib/settings-data";
import { applyStatusInTransaction } from "@/lib/status-changes";
import { deliverApplicationMail, staleMail, type MobileDelivery } from "./application-delivery";

import { loadGoogleAccount } from "./account";
import { GoogleError } from "./errors";
import { sendMail } from "./gmail";
import { draftRevision } from "./reply-draft";
import { fromLine, type Attachment } from "./mime";

// Sending through Gmail (E15-2): the application's email with its PDFs, and
// answers to employers in their thread. Each send is asked for by the user;
// nothing goes out on its own.

const PRINTED = [
  { kind: DocumentKind.RESUME, path: "resume" },
  { kind: DocumentKind.COVER_LETTER, path: "letter" },
] as const;

export type SentApplication = { threadId: string; eventId: string | null; attachments: string[] };

/**
 * Sends the application's email from the connected account, with the
 * tailored resume and cover letter attached, keeps the thread to watch for
 * replies, and moves a draft to Sent.
 */
async function prepareApplicationEmail(applicationId: string) {
  const account = await loadGoogleAccount();
  if (!account) throw new GoogleError("not-connected", "Connect your Google account in Settings → Google first.");
  const documents = { select: { kind: true, units: true, id: true, updatedAt: true }, orderBy: { id: "asc" } } as const;
  const application = await prisma.application.findUnique({ where: { id: applicationId }, include: { documents } });
  if (!application) throw new GoogleError("unavailable", "That application no longer exists.");
  if (application.awaitingReview || application.archivedAt) throw staleMail();

  const units = unitsSchema.safeParse(application.documents.find((document) => document.kind === DocumentKind.EMAIL)?.units);
  if (!units.success) throw new GoogleError("unavailable", "Write the email first.");
  const { to, subject, body } = emailParts(units.data);
  if (emailAddresses(to).length === 0) throw new GoogleError("unavailable", "Add who it's to first: the posting doesn't give an address.");
  if (!subject.trim() || !body.trim()) throw new GoogleError("unavailable", "The email needs a subject and a message.");

  const [name, settings] = await Promise.all([loadProfileName(), loadSettings()]);
  const files = [];
  for (const { kind, path } of PRINTED) {
    if (!application.documents.some((document) => document.kind === kind)) continue;
    files.push({
      fileName: resolveFileName(settings.fileNamePattern, { name, company: application.company, role: application.role, doc: kind, date: new Date() }),
      path,
    });
  }
  const review = { from: account.email, to, subject, body, attachments: files.map((f) => f.fileName),
    previousThread: application.emailThreadId, revision: draftRevision(JSON.stringify([application, name, files])) };
  return { account, application, documents, name, files, review };
}

export async function reviewApplicationEmail(applicationId: string) {
  const { application, review } = await prepareApplicationEmail(applicationId);
  if (application.status !== ApplicationStatus.DRAFT || application.sentAt || application.emailThreadId) throw staleMail();
  return review;
}

export async function sendApplicationEmail(applicationId: string, review?: {
  from: string; to: string; subject: string; body: string; attachments: string[]; previousThread: string | null; revision?: string;
}, mobile?: MobileDelivery): Promise<SentApplication> {
  const { account, application, documents, name, files, review: currentReview } = await prepareApplicationEmail(applicationId);
  const { to, subject, body } = currentReview;
  if ((application.emailThreadId && !review) || (mobile && (review?.revision !== currentReview.revision ||
      application.status !== ApplicationStatus.DRAFT || application.sentAt || application.emailThreadId))) throw staleMail();
  if (review && (review.from !== account.email || review.to !== to || review.subject !== subject ||
      review.body !== body || review.previousThread !== application.emailThreadId ||
      JSON.stringify(review.attachments) !== JSON.stringify(currentReview.attachments))) throw staleMail();
  const attachments: Attachment[] = [];
  for (const { fileName, path } of files) {
    attachments.push({ fileName, contentType: "application/pdf", data: await renderPdf(`/print/${path}/${applicationId}`) });
  }

  const names = attachments.map((file) => file.fileName);
  if (review && JSON.stringify(names) !== JSON.stringify(review.attachments)) throw staleMail();
  const verify = async (tx: Prisma.TransactionClient) => {
    const current = await tx.application.findUnique({ where: { id: applicationId }, include: { documents } });
    if (!current || current.updatedAt.getTime() !== application.updatedAt.getTime() || current.emailThreadId !== application.emailThreadId ||
        current.awaitingReview || current.archivedAt || JSON.stringify(current.documents) !== JSON.stringify(application.documents)) throw staleMail();
  };
  return deliverApplicationMail({
    id: applicationId, account, fromName: name.trim(), previousThread: review?.previousThread, mobile,
    mail: { from: fromLine(name, account.email), to, subject, body, attachments }, verify,
    async complete(tx, sent) {
      await verify(tx);
      await tx.application.update({ where: { id: applicationId }, data: { emailThreadId: sent.threadId } });
      const change = application.status === ApplicationStatus.DRAFT
        ? await applyStatusInTransaction(tx, applicationId, ApplicationStatus.SENT, new Date(), SentVia.GMAIL) : null;
      return { threadId: sent.threadId, eventId: change?.outcome === "changed" ? change.event.id : null, attachments: names };
    },
  });
}

/** "Re: …", unless it already is. */
export const replySubject = (subject: string) => (/^\s*(re|aw|sv|antw)\s*:/i.test(subject) ? subject.trim() : `Re: ${subject.trim()}`);

type MobileApproval = {
  receipt: string;
  verify: (tx: Prisma.TransactionClient, account: string, email: {
    gmailId: string; threadId: string; messageId: string; fromAddress: string; subject: string;
  }) => Promise<void>;
};

/** Sends the answer to an employer's mail in its thread, and marks the mail as answered. */
export async function sendReply(emailId: string, body: string, expectedApplication?: string | null, mobile?: MobileApproval): Promise<{ applicationId: string | null }> {
  const account = await loadGoogleAccount();
  if (!account) throw new GoogleError("not-connected", "Connect your Google account in Settings → Google first.");
  const email = await prisma.emailMessage.findUnique({ where: { id: emailId } });
  if (!email) throw new GoogleError("unavailable", "That email is no longer in Vitae.");
  if (email.dismissedAt || email.handledAt || email.direction !== "INCOMING" ||
      (expectedApplication !== undefined && (email.applicationId !== expectedApplication || email.replyDraft !== body))) {
    throw new GoogleError("unavailable", "This reply changed. Reload the conversation before sending.");
  }
  if (!body.trim()) throw new GoogleError("unavailable", "Write the answer first.");
  if (/\[…\]|\[\.\.\.\]/.test(body)) throw new GoogleError("unavailable", "Fill in the parts marked […] first.");

  const to = !mobile && email.fromName ? `${email.fromName.replace(/[<>"]/g, "")} <${email.fromAddress}>` : email.fromAddress;
  const subject = replySubject(email.subject);
  const fromName = mobile ? "" : (await loadProfileName()).trim();
  if (!email.threadId.trim() || !email.gmailId.trim()) throw new GoogleError("unavailable", "Reload the Gmail conversation before sending.");
  const incomingHash = draftRevision(email.gmailId);
  const bodyHash = draftRevision(body.replace(/\r?\n/g, "\r\n"));
  const uncertain = () => new GoogleError("unavailable", "Reply delivery is unconfirmed. Check Gmail Sent before taking any further action.");
  const expected = {
    id: emailId, applicationId: email.applicationId, gmailId: email.gmailId, threadId: email.threadId,
    direction: EmailDirection.INCOMING, fromAddress: email.fromAddress, fromName: email.fromName,
    subject: email.subject, messageId: email.messageId, replyDraft: email.replyDraft, dismissedAt: null, handledAt: null,
  };
  let reserved = false;
  const reserve = async () => {
    await prisma.$transaction(async (tx) => {
      // Serialize different drafts as well as identical submissions. No lock spans Gmail I/O.
      await mobile?.verify(tx, account.email, email);
      await tx.$executeRaw`UPDATE "EmailMessage" SET "id" = "id" WHERE "id" = ${emailId}`;
      if (!await tx.emailMessage.findFirst({ where: expected, select: { id: true } })) {
        throw new GoogleError("unavailable", "This reply changed. Reload the conversation before sending.");
      }
      const current = await tx.googleAccount.findUnique({ where: { id: "google" } });
      if (!current?.refreshTokenEnc || current.email !== account.email ||
          current.refreshTokenEnc !== account.refreshTokenEnc || current.scopes !== account.scopes) {
        throw new GoogleError("unavailable", "The Google account changed. Review the reply again.");
      }
      const prior = await tx.gmailReplyDelivery.findFirst({
        where: { incomingHash, OR: [{ sentId: null }, { bodyHash }] },
      });
      if (prior) {
        if (!prior.sentId) throw uncertain();
        throw new GoogleError("unavailable", "This reply was already sent. Check Gmail Sent.");
      }
      await tx.gmailReplyDelivery.create({ data: { incomingHash, bodyHash, mobileReceipt: mobile?.receipt } });
    });
    reserved = true;
  };
  try {
    const sent = await sendMail(
      { from: fromLine(fromName, account.email), to, subject, body, inReplyTo: email.messageId || undefined },
      { threadId: email.threadId, approval: { email: account.email, reserve } },
    );
    if (typeof sent.id !== "string" || !sent.id.trim() || sent.id === email.gmailId ||
        sent.threadId !== email.threadId) throw uncertain();
    await prisma.$transaction([
      prisma.gmailReplyDelivery.update({
        where: { incomingHash_bodyHash: { incomingHash, bodyHash }, sentId: null },
        data: { sentId: sent.id },
      }),
      prisma.emailMessage.updateMany({
        where: expected,
        data: { handledAt: new Date(), replyDraft: "", replyGaps: [] },
      }),
      prisma.emailMessage.upsert({
        where: { gmailId: sent.id },
        create: {
          gmailId: sent.id,
          threadId: sent.threadId,
          applicationId: email.applicationId,
          direction: EmailDirection.OUTGOING,
          fromName,
          fromAddress: account.email.toLowerCase(),
          toAddress: to,
          subject,
          body,
          sentAt: new Date(),
          handledAt: new Date(),
        },
        update: {},
      }),
    ]);
  } catch (cause) {
    if (reserved) throw uncertain();
    throw cause;
  }
  return { applicationId: email.applicationId };
}

/**
 * "Send reply" on a drafted message (E30-7, E30-8): in the application's
 * Gmail thread, as an answer to its latest mail, after the confirmation.
 * It's kept as sent mail, which restarts "Quiet for", and the draft goes.
 */
async function prepareApplicationMessage(applicationId: string, reviewedBody?: string) {
  const account = await loadGoogleAccount();
  if (!account) throw new GoogleError("not-connected", "Connect your Google account in Settings → Google first.");
  const application = await prisma.application.findUnique({ where: { id: applicationId }, select: { emailThreadId: true, messageDraft: true, updatedAt: true, awaitingReview: true, archivedAt: true } });
  const draft = messageDraftSchema.safeParse(application?.messageDraft);
  if (!application || !draft.success) throw new GoogleError("unavailable", "There's no message to send. Draft it again.");
  if (!application.emailThreadId) throw new GoogleError("unavailable", "It went out without Gmail, so there's no thread to answer in. Copy it into your mail app instead.");
  const body = draft.data.body.trim();
  if (application.awaitingReview || application.archivedAt || (reviewedBody !== undefined && reviewedBody.trim() !== body)) throw staleMail();
  if (!body) throw new GoogleError("unavailable", "Write the message first.");
  if (/\[…\]|\[\.\.\.\]/.test(body)) throw new GoogleError("unavailable", "Fill in the parts marked […] first.");

  // Their latest mail, or else ours, in the thread.
  const threadId = application.emailThreadId;
  const query = { where: { threadId, applicationId, dismissedAt: null }, orderBy: [{ sentAt: "desc" as const }, { id: "desc" as const }] };
  const thread = await prisma.emailMessage.findMany(query);
  const latest = thread.find((email) => email.direction === EmailDirection.INCOMING) ?? thread[0];
  if (!latest) throw new GoogleError("unavailable", "The thread isn't in Vitae yet. Check for mail in the inbox first.");
  const to = latest.direction === EmailDirection.INCOMING ? (latest.fromName ? `${latest.fromName.replace(/[<>"]/g, "")} <${latest.fromAddress}>` : latest.fromAddress) : latest.toAddress;
  const subject = replySubject(latest.subject);
  if (!to.trim() || /[\r\n]/.test(to)) throw staleMail();
  const fromName = (await loadProfileName()).trim();
  const review = { from: account.email, to, subject, body,
    revision: draftRevision(JSON.stringify([applicationId, application, thread, fromName])) };
  return { review, account, application, threadId, query, thread, latest, fromName };
}

export async function reviewApplicationMessage(applicationId: string, body?: string) {
  return (await prepareApplicationMessage(applicationId, body)).review;
}

export async function sendApplicationMessage(applicationId: string, reviewedBody?: string,
  expected?: Awaited<ReturnType<typeof reviewApplicationMessage>>, mobile?: MobileDelivery): Promise<void> {
  const { review, account, application, threadId, query, thread, latest, fromName } =
    await prepareApplicationMessage(applicationId, reviewedBody);
  const { to, subject, body } = review;
  if (expected && (expected.from !== review.from || expected.to !== to || expected.subject !== subject ||
    expected.body !== body || expected.revision !== review.revision)) throw staleMail();
  await deliverApplicationMail({
    id: applicationId, account, threadId, fromName, mobile,
    mail: { from: fromLine(fromName, account.email), to, subject, body, inReplyTo: latest.messageId || undefined },
    async verify(tx) {
      const current = await tx.application.findUnique({ where: { id: applicationId } });
      if (!current || current.updatedAt.getTime() !== application.updatedAt.getTime() || current.emailThreadId !== threadId ||
          current.awaitingReview || current.archivedAt || JSON.stringify(current.messageDraft) !== JSON.stringify(application.messageDraft) ||
          JSON.stringify(await tx.emailMessage.findMany(query)) !== JSON.stringify(thread)) throw staleMail();
    },
    async complete(tx) {
      await tx.emailMessage.updateMany({ where: { ...query.where, id: { in: thread.map((row) => row.id) }, direction: EmailDirection.INCOMING, handledAt: null }, data: { handledAt: new Date() } });
      // The delivery transaction already holds the application lock. Equal
      // millisecond timestamps alone cannot distinguish a concurrent edit.
      const current = await tx.application.findUnique({ where: { id: applicationId }, select: { messageDraft: true } });
      if (JSON.stringify(current?.messageDraft) === JSON.stringify(application.messageDraft)) {
        await tx.application.updateMany({ where: { id: applicationId, updatedAt: application.updatedAt, emailThreadId: threadId }, data: { messageDraft: Prisma.DbNull } });
      }
    },
  });
}
