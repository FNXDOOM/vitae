import "server-only";
import { createHmac, randomUUID, timingSafeEqual } from "node:crypto";
import { z } from "zod";
import { setUpcomingInterview } from "@/lib/interviews";
import { authorizeAI, DocumentAIError } from "@/lib/jobs/document-ai-scope";
import { deriveKey } from "@/lib/keys";
import { prisma } from "@/lib/prisma";
import { loadSettings } from "@/lib/settings-data";
import { googleConnection } from "./account";
import { changeMarker, confirmCreation, eventFor, workingHours } from "./availability";
import { createEvent, deleteEvent, getEvent, moveEvent } from "./calendar";
import { GoogleError } from "./errors";

const id = z.string().regex(/^[a-zA-Z0-9_-]{1,100}$/);
export const interviewInput = z.strictObject({
  applicationId: id, profileId: id, revision: z.iso.datetime({ offset: true }),
  start: z.iso.datetime({ precision: 3 }), confirmation: z.string().regex(/^\d{13}\.[a-f0-9]{64}$/).optional(),
  operation: z.enum(["move", "delete"]).optional(), previous: z.iso.datetime({ precision: 3 }).optional(),
}).refine(({ operation, previous, start }) => operation ? !!previous && (operation === "delete") === (previous === start) : !previous);

export async function mobileInterview(input: z.infer<typeof interviewInput>, tokenId: string) {
  const { applicationId, profileId, revision, confirmation, operation } = input;
  const previous = input.previous ? new Date(input.previous) : null;
  const scope = { applicationId, profileId, tokenId };
  const start = new Date(input.start);
  const expires = confirmation ? Number(confirmation.split(".")[0]) : Date.now() + 300_000;
  const checkTime = () => {
    if (expires <= Date.now() || start.getTime() <= Date.now() || (previous && previous.getTime() <= Date.now()) || start.getUTCSeconds() || start.getUTCMilliseconds()) {
      throw new DocumentAIError(409);
    }
  };
  checkTime();
  const app = await prisma.$transaction(async (tx) => {
    await authorizeAI(tx, scope, true);
    return tx.application.findFirst({
      where: { id: applicationId, updatedAt: new Date(revision), nextInterviewAt: previous },
      select: { id: true, company: true, role: true, title: true, interviewEventId: true, interviewCalendarId: true },
    });
  });
  if (!app) throw new DocumentAIError(409);
  const linked = app.interviewEventId;
  if (operation ? !linked || linked.startsWith("pending:") || !app.interviewCalendarId :
    linked !== null || app.interviewCalendarId !== null) throw new DocumentAIError(409);
  const [connection, settings, hours] = await Promise.all([googleConnection(), loadSettings(), workingHours()]);
  if (connection.status !== "connected" || connection.signInProblem || !connection.canUseCalendar || !settings.calendarEvents) {
    throw new DocumentAIError(403);
  }
  const event = eventFor(app);
  const review = { account: connection.email, calendar: settings.calendarId, minutes: hours.slotMinutes, summary: event.summary };
  let etag: string | undefined;
  if (operation && linked) {
    if (app.interviewCalendarId !== review.calendar) throw new DocumentAIError(409);
    const current = await getEvent(review.calendar, linked, AbortSignal.timeout(8000), {
      email: review.account, reserve: async () => { checkTime(); },
    });
    if (!current?.editableVersion || current.id !== linked || current.applicationId !== applicationId ||
        !previous || current.start?.getTime() !== previous.getTime() || !current.end) throw new DocumentAIError(409);
    etag = current.editableVersion;
    review.minutes = (current.end.getTime() - previous.getTime()) / 60_000;
    if (!Number.isInteger(review.minutes) || review.minutes < 1 || review.minutes > 1440) throw new DocumentAIError(409);
    review.summary = current.title || event.summary;
    await prisma.$transaction(async (tx) => {
      const fresh = await authorizeAI(tx, scope, true);
      if (fresh.updatedAt.getTime() !== Date.parse(revision)) throw new DocumentAIError(409);
    });
  }
  const signature = createHmac("sha256", deriveKey("mobile-internal"))
    .update(JSON.stringify(["interview-review-v1", scope, revision, input.start, review, event.description, hours.timeZone, expires,
      operation, linked, input.previous, etag])).digest("hex");
  const proof = `${expires}.${signature}`;
  if (!confirmation) return { ...review, confirmation: proof };
  if (confirmation.length !== proof.length || !timingSafeEqual(Buffer.from(confirmation), Buffer.from(proof))) throw new DocumentAIError(409);

  const eventId = linked ?? randomUUID().replaceAll("-", "");
  const end = new Date(start.getTime() + review.minutes * 60_000);
  const at = operation === "delete" ? null : start;
  const marker = operation ? changeMarker(operation === "delete"
    ? { operation, eventId, attempt: randomUUID() }
    : { operation, eventId, attempt: randomUUID(), start: start.getTime(), end: end.getTime() }) : `pending:${eventId}`;
  const approval = {
    email: review.account, etag,
    // Recheck after Google token refresh. The committed reservation consumes
    // this application revision before the only external insert is dispatched.
    reserve: () => prisma.$transaction(async (tx) => {
      await authorizeAI(tx, scope, true);
      const latest = await loadSettings(tx);
      const account = await tx.googleAccount.findUnique({ where: { id: "google" }, select: { email: true, refreshTokenEnc: true } });
      if (!account?.refreshTokenEnc || account.email !== review.account || !latest.calendarEvents ||
          latest.calendarId !== review.calendar || (!operation && latest.slotMinutes !== review.minutes) ||
          latest.workTimeZone !== settings.workTimeZone) throw new DocumentAIError(409);
      checkTime();
      const saved = await tx.application.updateMany({
        where: { id: applicationId, updatedAt: new Date(revision), nextInterviewAt: previous,
          interviewEventId: linked, interviewCalendarId: app.interviewCalendarId },
        data: {
          nextInterviewAt: at, interviewEventId: marker, interviewCalendarId: review.calendar,
          updatedAt: new Date(Math.max(Date.now(), Date.parse(revision) + 1)),
        },
      });
      if (!saved.count) throw new DocumentAIError(409);
      await setUpcomingInterview(applicationId, at, {}, new Date(), tx);
    }),
  };
  if (operation) {
    const where = { id: applicationId, profileId, interviewCalendarId: review.calendar, interviewEventId: marker, nextInterviewAt: at };
    try {
      if (operation === "delete") await deleteEvent(review.calendar, eventId, approval);
      else {
        const moved = await moveEvent(review.calendar, eventId, { start, end, timeZone: hours.timeZone }, approval);
        if (moved.id !== eventId || moved.applicationId !== applicationId || moved.cancelled ||
            moved.start?.getTime() !== start.getTime() || moved.end?.getTime() !== end.getTime()) throw new DocumentAIError(502);
      }
    } catch (cause) {
      // If-Match failed: Google explicitly declined the edit. Other failures
      // retain the marker for the web reconciliation path.
      if (!(cause instanceof GoogleError && cause.status === 412)) throw cause;
      await prisma.$transaction(async (tx) => {
        const restored = await tx.application.updateMany({ where, data: { nextInterviewAt: previous, interviewEventId: eventId } });
        if (restored.count) await setUpcomingInterview(applicationId, previous, {}, new Date(), tx);
      });
      throw new DocumentAIError(409);
    }
    const saved = await prisma.application.updateMany({ where, data: {
      interviewEventId: at ? eventId : null, interviewCalendarId: at ? review.calendar : null,
    } });
    if (!saved.count) throw new DocumentAIError(502);
    return { applied: true };
  }
  const created = await createEvent(review.calendar, { ...event, id: eventId, start, end, timeZone: hours.timeZone }, approval);
  if (created.end?.getTime() !== end.getTime()) throw new DocumentAIError(502);
  await confirmCreation(applicationId, review.calendar, eventId, start, created);
  return { applied: true };
}
