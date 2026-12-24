import "server-only";

import { z } from "zod";

import { googleFetch, type CalendarApproval } from "./account";
import { googleUrl } from "./endpoints";
import { GoogleError, isGone } from "./errors";
import type { Interval } from "./slots";

// The parts of the Calendar API Vitae uses (E15-5): free/busy for times to
// offer, and events for interviews and the dashboard's calendar.

const api = (path: string) => googleUrl("www", `/calendar/v3${path}`);
const eventPath = (calendarId: string, eventId?: string) =>
  `/calendars/${encodeURIComponent(calendarId)}/events${eventId ? `/${encodeURIComponent(eventId)}` : ""}`;

/** The private property that ties an event Vitae added to its application. */
const APPLICATION_PROPERTY = "dossierApplication";

/** Busy times in the calendar between `from` and `to`. */
export async function busyTimes(calendarId: string, from: Date, to: Date, signal?: AbortSignal): Promise<Interval[]> {
  const answer = await googleFetch<{ calendars?: Record<string, { busy?: { start: string; end: string }[] }> }>("calendar", api("/freeBusy"), {
    method: "POST",
    body: { timeMin: from.toISOString(), timeMax: to.toISOString(), items: [{ id: calendarId }] },
    signal,
  });
  const calendar = answer.calendars?.[calendarId] ?? Object.values(answer.calendars ?? {})[0];
  return (calendar?.busy ?? []).map((entry) => ({ start: new Date(entry.start), end: new Date(entry.end) }));
}

export type InterviewEvent = {
  id: string;
  /** The application it's for, kept on the event so the dashboard's calendar can link it. */
  applicationId: string;
  summary: string;
  description: string;
  start: Date;
  end: Date;
  timeZone: string;
};

/** Insert once, using the ID already reserved in Vitae. */
export async function createEvent(calendarId: string, event: InterviewEvent, approval?: CalendarApproval): Promise<CalendarEvent> {
  const created = await googleFetch("calendar", api(`${eventPath(calendarId)}?sendUpdates=none`), {
    approval,
    method: "POST",
    body: {
      id: event.id,
      summary: event.summary,
      description: event.description,
      start: { dateTime: event.start.toISOString(), timeZone: event.timeZone },
      end: { dateTime: event.end.toISOString(), timeZone: event.timeZone },
      reminders: { useDefault: true },
      extendedProperties: { private: { [APPLICATION_PROPERTY]: event.applicationId } },
    },
  });
  return readEvent(created);
}

const time = z.object({ dateTime: z.string().optional(), date: z.string().optional(), timeZone: z.string().optional() });
const eventSchema = z.object({
  id: z.string(),
  etag: z.string().optional(),
  recurrence: z.array(z.string()).optional(),
  recurringEventId: z.string().optional(),
  attendeesOmitted: z.boolean().optional(),
  status: z.string().default("confirmed"),
  summary: z.string().default(""),
  htmlLink: z.string().default(""),
  start: time.default({}),
  end: time.default({}),
  extendedProperties: z.object({ private: z.record(z.string(), z.string()).optional() }).optional(),
  /** Where and with whom (E30-6). */
  location: z.string().default(""),
  attendees: z.array(z.object({ email: z.string().default(""), displayName: z.string().optional(), self: z.boolean().optional() })).default([]),
  hangoutLink: z.string().optional(),
  conferenceData: z.object({ conferenceSolution: z.object({ name: z.string().optional() }).optional() }).optional(),
});

/** An event as Vitae reads it. All-day events have dates ("2026-10-20", the end one day after the last) instead of times. */
export type CalendarEvent = {
  id: string;
  editableVersion?: string;
  title: string;
  /** Cancelled events only come back when asked for one by its id. */
  cancelled: boolean;
  start: Date | null;
  end: Date | null;
  startDate: string | null;
  endDate: string | null;
  link: string;
  /** The application of an interview Vitae added. */
  applicationId: string | null;
  /** Where: its location, or its video call ("Google Meet"); "" when neither (E30-6). */
  place: string;
  /** Who else is invited, by name or address. */
  people: string[];
};

function readEvent(json: unknown): CalendarEvent {
  const event = eventSchema.parse(json);
  return {
    id: event.id,
    editableVersion: !event.recurrence && !event.recurringEventId && !event.attendeesOmitted &&
      !event.attendees.length && event.status === "confirmed" && /^"[^"\r\n]+"$/.test(event.etag ?? "") ? event.etag : undefined,
    title: event.summary,
    cancelled: event.status === "cancelled",
    start: event.start.dateTime ? new Date(event.start.dateTime) : null,
    end: event.end.dateTime ? new Date(event.end.dateTime) : null,
    startDate: event.start.date ?? null,
    endDate: event.end.date ?? null,
    link: event.htmlLink,
    applicationId: event.extendedProperties?.private?.[APPLICATION_PROPERTY] ?? null,
    place: event.location.trim() || event.conferenceData?.conferenceSolution?.name?.trim() || (event.hangoutLink ? "Google Meet" : ""),
    people: event.attendees.filter((attendee) => !attendee.self).map((attendee) => attendee.displayName?.trim() || attendee.email).filter(Boolean),
  };
}

/** One event, or null when it's been deleted. */
export async function getEvent(calendarId: string, eventId: string, signal?: AbortSignal, approval?: CalendarApproval): Promise<CalendarEvent | null> {
  try {
    const event = readEvent(await googleFetch("calendar", api(eventPath(calendarId, eventId)), { signal, approval }));
    return event.cancelled ? null : event;
  } catch (error) {
    if (isGone(error)) return null;
    throw error;
  }
}

/** Moves an event to a new start and end. */
export async function moveEvent(calendarId: string, eventId: string, { start, end, timeZone }: { start: Date; end: Date; timeZone: string }, approval?: CalendarApproval): Promise<CalendarEvent> {
  return readEvent(
    await googleFetch("calendar", api(`${eventPath(calendarId, eventId)}?sendUpdates=none`), {
      method: "PATCH",
      approval,
      body: { start: { dateTime: start.toISOString(), timeZone }, end: { dateTime: end.toISOString(), timeZone } },
    }),
  );
}

/** A 404 may also mean lost access. Only a tombstone or 410 confirms a lost DELETE. */
export async function deletionConfirmed(calendarId: string, eventId: string, applicationId: string): Promise<boolean> {
  try {
    const event = readEvent(await googleFetch("calendar", api(eventPath(calendarId, eventId))));
    return event.id === eventId && event.cancelled && (event.applicationId === null || event.applicationId === applicationId);
  } catch (error) {
    if (isGone(error)) return error instanceof GoogleError && error.status === 410;
    throw error;
  }
}

export async function deleteEvent(calendarId: string, eventId: string, approval?: CalendarApproval): Promise<void> {
  try {
    const response = await googleFetch("calendar", api(`${eventPath(calendarId, eventId)}?sendUpdates=none`), { method: "DELETE", approval });
    if (response !== undefined) throw new GoogleError("unavailable", "Calendar deletion unconfirmed. Check Google Calendar.");
  } catch (error) {
    if (!(error instanceof GoogleError && error.status === 410)) throw error;
  }
}

/** The events between `from` and `to`, recurring ones as single events, in order. At most 1,000. */
export async function listEvents(calendarId: string, from: Date, to: Date, signal?: AbortSignal): Promise<CalendarEvent[]> {
  const events: CalendarEvent[] = [];
  let pageToken: string | undefined;
  for (let page = 0; page < 4; page++) {
    const url = new URL(api(eventPath(calendarId)));
    url.search = new URLSearchParams({
      timeMin: from.toISOString(),
      timeMax: to.toISOString(),
      singleEvents: "true",
      orderBy: "startTime",
      maxResults: "250",
      ...(pageToken ? { pageToken } : {}),
    }).toString();
    const answer = await googleFetch<{ items?: unknown[]; nextPageToken?: string }>("calendar", url, { signal });
    for (const item of answer.items ?? []) {
      const event = readEvent(item);
      if (!event.cancelled) events.push(event);
    }
    pageToken = answer.nextPageToken;
    if (!pageToken) break;
  }
  return events;
}
