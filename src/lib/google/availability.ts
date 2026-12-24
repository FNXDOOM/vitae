import "server-only";
import { randomUUID } from "node:crypto";
import { z } from "zod";

import { saveInterviewDate } from "@/lib/interviews";
import { prisma } from "@/lib/prisma";
import { loadSettings } from "@/lib/settings-data";
import { lastKnownTimeZone } from "@/lib/time-zone";

import { googleConnection } from "./account";
import { busyTimes, createEvent, deleteEvent, deletionConfirmed, getEvent, moveEvent, type CalendarEvent } from "./calendar";
import { GoogleError } from "./errors";
import { freeSlots, type Interval, type WorkingHours } from "./slots";

// The calendar side (E15-5): free times to offer an employer, and agreed
// interviews added to the calendar and the dashboard.

/** The working hours in Settings → Google, in the saved time zone or else the browser's. */
export async function workingHours(): Promise<WorkingHours> {
  const settings = await loadSettings();
  const timeZone = settings.workTimeZone ?? (await lastKnownTimeZone());
  return {
    days: settings.workDays,
    start: settings.workStart,
    end: settings.workEnd,
    timeZone,
    slotMinutes: settings.slotMinutes,
    bufferMinutes: settings.bufferMinutes,
  };
}

/** Free times over the next two weeks; empty while the calendar isn't in use. */
export async function proposeSlots(now = new Date()): Promise<{ slots: Interval[]; timeZone: string; fromCalendar: boolean }> {
  const [hours, settings, connection] = await Promise.all([workingHours(), loadSettings(), googleConnection()]);
  const useCalendar = connection.status === "connected" && connection.canUseCalendar && settings.calendarAvailability;
  if (!useCalendar) return { slots: [], timeZone: hours.timeZone, fromCalendar: false };
  const until = new Date(now.getTime() + 14 * 86_400_000);
  const busy = await busyTimes(settings.calendarId, now, until);
  return { slots: freeSlots(busy, hours, { from: now, days: 14 }), timeZone: hours.timeZone, fromCalendar: true };
}

/**
 * Puts an agreed interview on the dashboard (the application's next
 * interview) and, when allowed, in the calendar. Returns the event's link.
 */
export async function scheduleInterview(applicationId: string, start: Date): Promise<CalendarSync> {
  if (!(await saveInterviewDate(applicationId, start))) throw new GoogleError("unavailable", "That application no longer exists.");
  try {
    return await syncInterviewToCalendar(applicationId, start);
  } catch (error) {
    if (!(error instanceof GoogleError)) throw error;
    throw new GoogleError("unavailable", "Interview date saved in Vitae. Calendar sync unconfirmed. Check Google Calendar before trying again.");
  }
}

/** What happened in the calendar: nothing while it isn't in use, else the event's link while there is one. */
export type CalendarSync = { inCalendar: boolean; eventLink: string | null };

/** Whether Vitae keeps interviews in the calendar: connected, allowed, and switched on in Settings → Google. */
export async function calendarInUse(): Promise<{ calendarId: string } | null> {
  const [connection, settings] = await Promise.all([googleConnection(), loadSettings()]);
  if (connection.status !== "connected" || !connection.canUseCalendar || !settings.calendarEvents) return null;
  return { calendarId: settings.calendarId };
}

export const eventFor = (application: { id: string; company: string; role: string; title: string }) => {
  const what = [application.role || application.title, application.company].filter(Boolean).join(" · ");
  return {
    applicationId: application.id,
    summary: `Interview · ${what || "application"}`,
    description: `Added by Vitae for your application${application.company ? ` to ${application.company}` : ""}.`,
  };
};

// The colon distinguishes a local reservation from a Google event ID.
// A missing event cannot disprove an outstanding insert. Never re-POST it.
const pendingPrefix = "pending:";
const conflict = () => new GoogleError("unavailable", "Calendar sync unconfirmed. Check Google Calendar before trying again.");
const changePrefix = "pending:change:";
const source = { eventId: z.string().min(1), attempt: z.string().min(1) };
const changeSchema = z.discriminatedUnion("operation", [
  z.strictObject({ ...source, operation: z.literal("move"), start: z.number(), end: z.number() }),
  z.strictObject({ ...source, operation: z.literal("delete") }),
  z.strictObject({ ...source, operation: z.literal("replace"), start: z.number(), destination: z.string().min(1) }),
]);

export function changeMarker(change: z.infer<typeof changeSchema>) {
  return changePrefix + JSON.stringify(change);
}

function readChange(marker: string) {
  try {
    return changeSchema.parse(JSON.parse(marker.slice(changePrefix.length)));
  } catch {
    throw conflict();
  }
}

export async function confirmCreation(
  applicationId: string, calendarId: string, eventId: string, start: Date | null, event: CalendarEvent | null,
): Promise<CalendarSync> {
  if (!start || !event || event.cancelled || event.id !== eventId || event.applicationId !== applicationId ||
      event.start?.getTime() !== start.getTime() || !event.end) throw conflict();
  const minutes = Math.round((event.end.getTime() - start.getTime()) / 60_000);
  if (!Number.isFinite(minutes) || minutes <= 0) throw conflict();
  await prisma.$transaction(async (tx) => {
    const saved = await tx.application.updateMany({
      where: { id: applicationId, nextInterviewAt: start, interviewCalendarId: calendarId, interviewEventId: pendingPrefix + eventId },
      data: { interviewEventId: eventId },
    });
    if (!saved.count) throw conflict();
    await tx.interview.updateMany({ where: { applicationId, at: start, minutes: null }, data: { minutes } });
  });
  return { inCalendar: true, eventLink: event.link || null };
}

/**
 * Brings the calendar in step with the application's next interview: adds
 * the event, moves it (keeping its length), or deletes it when the date is
 * gone. An event deleted in Google is added again. Does nothing while
 * Vitae doesn't keep interviews in the calendar.
 */
export async function syncInterviewToCalendar(applicationId: string, expected?: Date | null): Promise<CalendarSync> {
  const inUse = await calendarInUse();
  if (!inUse) return { inCalendar: false, eventLink: null };
  const application = await prisma.application.findUnique({
    where: { id: applicationId },
    select: { id: true, company: true, role: true, title: true, updatedAt: true, nextInterviewAt: true, interviewEventId: true, interviewCalendarId: true },
  });
  if (!application) return { inCalendar: false, eventLink: null };
  const { calendarId } = inUse;
  const linked = application.interviewEventId && application.interviewCalendarId ? { eventId: application.interviewEventId, calendarId: application.interviewCalendarId } : null;
  const { id, updatedAt, nextInterviewAt, interviewEventId, interviewCalendarId } = application;
  let where = { id, updatedAt, nextInterviewAt, interviewEventId, interviewCalendarId };
  if (expected !== undefined && expected?.getTime() !== nextInterviewAt?.getTime()) throw conflict();
  const checkLink = async () => {
    if (!(await prisma.application.findFirst({ where, select: { id: true } }))) throw conflict();
  };
  if (!linked && (interviewCalendarId !== null || interviewEventId !== null)) throw conflict();
  const pending = linked?.eventId.startsWith(changePrefix) ? readChange(linked.eventId) : null;
  if (!pending && linked?.eventId.startsWith(pendingPrefix)) {
    const eventId = linked.eventId.slice(pendingPrefix.length);
    if (!/^[a-f0-9]{32}$/.test(eventId) || calendarId !== linked.calendarId) throw conflict();
    return confirmCreation(id, calendarId, eventId, nextInterviewAt, await getEvent(calendarId, eventId));
  }
  // Only the caller that acquired the marker may dispatch the mutation.
  // A later invocation can check the result but never repeat PATCH or DELETE.
  const reserve = async (change: z.infer<typeof changeSchema>) => {
    const marker = changeMarker(change);
    const revision = new Date(Math.max(Date.now(), updatedAt.getTime() + 1));
    const reserved = await prisma.application.updateMany({
      where, data: { interviewEventId: marker, updatedAt: revision },
    });
    if (!reserved.count) throw conflict();
    where = { ...where, interviewEventId: marker, updatedAt: revision };
  };
  const finishMove = async (eventId: string, end: number, event: CalendarEvent | null) => {
    if (!event || event.cancelled || event.id !== eventId || event.applicationId !== id ||
        event.start?.getTime() !== nextInterviewAt?.getTime() || event.end?.getTime() !== end) throw conflict();
    const saved = await prisma.application.updateMany({ where, data: { interviewEventId: eventId } });
    if (!saved.count) throw conflict();
    return { inCalendar: true, eventLink: event.link || null };
  };
  if (pending && linked) {
    if (pending.operation === "move") {
      if (linked.calendarId !== calendarId || nextInterviewAt?.getTime() !== pending.start) throw conflict();
      return finishMove(pending.eventId, pending.end, await getEvent(linked.calendarId, pending.eventId));
    }
    if (pending.operation === "delete" ? nextInterviewAt !== null :
      pending.start !== nextInterviewAt?.getTime() || pending.destination !== calendarId) throw conflict();
    if (!(await deletionConfirmed(linked.calendarId, pending.eventId, id))) throw conflict();
  }
  const current = linked && !pending ? await getEvent(linked.calendarId, linked.eventId) : null;
  if (current && (current.id !== interviewEventId || current.applicationId !== id)) throw conflict();

  if (!application.nextInterviewAt) {
    if (linked) {
      if (current) {
        await reserve({ operation: "delete", eventId: linked.eventId, attempt: randomUUID() });
        await deleteEvent(linked.calendarId, linked.eventId);
      }
      const cleared = await prisma.application.updateMany({ where, data: { interviewEventId: null, interviewCalendarId: null } });
      if (!cleared.count) throw conflict();
    }
    return { inCalendar: true, eventLink: null };
  }

  const hours = await workingHours();
  const start = application.nextInterviewAt;
  if (current?.start && current.end && linked?.calendarId === calendarId) {
    if (current.start.getTime() === start.getTime()) {
      await checkLink();
      return { inCalendar: true, eventLink: current.link || null };
    }
    const length = current.end.getTime() - current.start.getTime();
    const end = new Date(start.getTime() + length);
    if (!(length > 0) || !Number.isFinite(end.getTime())) throw conflict();
    await reserve({ operation: "move", eventId: current.id, attempt: randomUUID(), start: start.getTime(), end: end.getTime() });
    const moved = await moveEvent(calendarId, current.id, { start, end, timeZone: hours.timeZone }).catch(() => { throw conflict(); });
    return finishMove(current.id, end.getTime(), moved);
  }
  if (current && linked) {
    await reserve({ operation: "replace", eventId: current.id, attempt: randomUUID(), start: start.getTime(), destination: calendarId });
    await deleteEvent(linked.calendarId, current.id);
  }

  const eventId = randomUUID().replaceAll("-", "");
  const reserved = await prisma.application.updateMany({
    where, data: { interviewEventId: pendingPrefix + eventId, interviewCalendarId: calendarId },
  });
  if (!reserved.count) throw conflict();
  try {
    const created = await createEvent(calendarId, {
      ...eventFor(application), id: eventId, start,
      end: new Date(start.getTime() + hours.slotMinutes * 60_000), timeZone: hours.timeZone,
    });
    return await confirmCreation(id, calendarId, eventId, start, created);
  } catch {
    // Even a malformed acknowledgement or failed local commit can follow a successful insert.
    throw conflict();
  }
}

/**
 * Takes changes made in Google back into Vitae: an interview whose event
 * was moved gets its new time, one whose event was deleted loses its date.
 * For all linked applications, or the one given. Returns how many changed.
 */
export async function pullInterviewEvents({ applicationId, signal }: { applicationId?: string; signal?: AbortSignal } = {}): Promise<number> {
  if (!(await calendarInUse())) return 0;
  const linked = await prisma.application.findMany({
    where: { ...(applicationId ? { id: applicationId } : {}), interviewEventId: { not: null }, interviewCalendarId: { not: null } },
    select: { id: true, updatedAt: true, nextInterviewAt: true, interviewEventId: true, interviewCalendarId: true },
  });
  let changed = 0;
  for (const application of linked) {
    if (signal?.aborted) break;
    if (application.interviewEventId!.startsWith(pendingPrefix)) continue;
    const event = await getEvent(application.interviewCalendarId!, application.interviewEventId!, signal);
    if (signal?.aborted) break;
    if (event && (event.id !== application.interviewEventId || event.applicationId !== application.id)) continue;
    if (!event) {
      if (await saveInterviewDate(application.id, null, {}, application)) changed++;
    } else if (event.start) {
      // Its length, place and who's invited fill the upcoming round (E30-6).
      const details = {
        minutes: event.end ? Math.round((event.end.getTime() - event.start.getTime()) / 60_000) : null,
        place: event.place,
        people: event.people.join("\n"),
      };
      const applied = await saveInterviewDate(application.id, event.start, details, application);
      if (applied && event.start.getTime() !== application.nextInterviewAt?.getTime()) changed++;
    }
  }
  return changed;
}
