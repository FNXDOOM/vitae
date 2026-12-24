import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { createTestClient, resetDatabase, TEST_PROFILE_ID } from "@/test/db";

// Interviews kept in step with Google Calendar both ways (E15-5), against the
// test database and a fake Calendar API that keeps its events in memory.

const db = vi.hoisted(() => ({ client: undefined as ReturnType<typeof createTestClient> | undefined }));
vi.mock("@/lib/prisma", async () => {
  const { createTestClient } = await import("@/test/db");
  db.client = createTestClient();
  return { prisma: db.client };
});
vi.mock("@/lib/env", () => ({
  env: { DOSSIER_SECRET: "s".repeat(40), DOSSIER_GOOGLE_CLIENT_ID: "client", DOSSIER_GOOGLE_CLIENT_SECRET: "secret", DOSSIER_DATA_DIR: "/tmp" },
}));
vi.mock("@/lib/time-zone", () => ({ userTimeZone: async () => "Europe/Berlin", lastKnownTimeZone: async () => "Europe/Berlin" }));

import { encryptSecret, GOOGLE_TOKEN } from "@/lib/secrets";

import { pullInterviewEvents, scheduleInterview, syncInterviewToCalendar } from "./availability";
import { loadCalendar } from "./calendar-data";
import { mobileInterview } from "./mobile-interview";

const prisma = () => db.client!;
const scopes = "openid email https://www.googleapis.com/auth/calendar.freebusy https://www.googleapis.com/auth/calendar.events";

type FakeEvent = { id: string; etag?: string; status: string; summary: string; start: { dateTime: string }; end: { dateTime: string }; extendedProperties?: unknown };
let events: Map<string, FakeEvent>;
const firstEvent = () => [...events.values()][0];
let calls: string[];
let duringRequest: ((method: string) => Promise<void>) | undefined;
let loseResponse: boolean;

beforeEach(async () => {
  await resetDatabase(prisma());
  events = new Map();
  calls = [];
  duringRequest = undefined;
  loseResponse = false;
  let next = 0;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string | URL, init?: RequestInit) => {
      const href = String(url);
      const method = init?.method ?? "GET";
      const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
      if (href.startsWith("https://oauth2.googleapis.com/token")) return json({ access_token: "access", expires_in: 3600 });
      const match = /\/calendars\/([^/]+)\/events(?:\/([^?]+))?/.exec(new URL(href).pathname);
      if (!match) return json({}, 404);
      await duringRequest?.(method);
      calls.push(`${method} ${decodeURIComponent(match[1])}${match[2] ? ` ${match[2]}` : ""}`);
      const body = init?.body ? (JSON.parse(String(init.body)) as Partial<FakeEvent>) : {};
      if (method === "GET" && !match[2]) {
        const params = new URL(href).searchParams;
        const from = Date.parse(params.get("timeMin")!);
        const to = Date.parse(params.get("timeMax")!);
        const at = (time: FakeEvent["start"] & { date?: string }) => Date.parse(time.dateTime ?? `${time.date}T00:00:00Z`);
        const listed = [...events.values()].filter((event) => at(event.start) < to && at(event.end) > from);
        return json({ items: listed.map((event) => ({ ...event, htmlLink: `https://calendar.google.com/event?eid=${event.id}` })) });
      }
      if (method === "POST") {
        const event = { id: `ev${++next}`, etag: '"v1"', status: "confirmed", summary: "", ...body } as FakeEvent;
        events.set(event.id, event);
        if (loseResponse) throw new Error("response lost after insert");
        return json({ ...event, htmlLink: `https://calendar.google.com/event?eid=${event.id}` });
      }
      const event = match[2] ? events.get(match[2]) : undefined;
      if (!event) return json({ error: { code: 404 } }, 404);
      const matchVersion = new Headers(init?.headers).get("if-match");
      if (matchVersion && matchVersion !== event.etag) return json({}, 412);
      if (method === "DELETE") {
        if (loseResponse) {
          event.status = "cancelled";
          throw new Error("response lost after deletion");
        }
        events.delete(event.id);
        return new Response(null, { status: 204 });
      }
      if (method === "PATCH") {
        Object.assign(event, body);
        if (loseResponse) throw new Error("response lost after move");
      }
      return json({ ...event, htmlLink: `https://calendar.google.com/event?eid=${event.id}` });
    }),
  );
  await prisma().googleAccount.create({ data: { email: "jane@gmail.com", refreshTokenEnc: encryptSecret(GOOGLE_TOKEN, "refresh", "s".repeat(40)), scopes } });
  await prisma().application.create({ data: { id: "nw", company: "Northwind", role: "Product Designer", status: "INTERVIEW", furthestStage: "INTERVIEW" } });
});
afterEach(() => vi.unstubAllGlobals());
afterAll(async () => prisma().$disconnect());

const application = () => prisma().application.findUniqueOrThrow({ where: { id: "nw" } });
const setDate = async (iso: string | null) => {
  await prisma().application.update({ where: { id: "nw" }, data: { nextInterviewAt: iso ? new Date(iso) : null } });
  return syncInterviewToCalendar("nw");
};

describe("mobile interview confirmation", () => {
  async function prepare() {
    const app = await prisma().application.update({ where: { id: "nw" }, data: { profileId: TEST_PROFILE_ID } });
    await prisma().personalToken.create({ data: {
      id: "phone", name: "Phone", hash: "phone", passwordFingerprint: "test", readOnly: false,
    } });
    const input = {
      applicationId: "nw", profileId: TEST_PROFILE_ID, revision: app.updatedAt.toISOString(),
      start: "2031-04-23T11:00:00.000Z",
    };
    const review = await mobileInterview(input, "phone");
    expect(review).toMatchObject({ account: "jane@gmail.com", calendar: "primary", minutes: 45 });
    expect(calls).toEqual([]);
    expect((await application()).nextInterviewAt).toBeNull();
    if (!("confirmation" in review)) throw new Error("Expected review");
    return { ...input, confirmation: review.confirmation };
  }

  it("allows one confirmed insert and saves the upcoming round", async () => {
    const input = await prepare();
    const results = await Promise.allSettled([mobileInterview(input, "phone"), mobileInterview(input, "phone")]);
    expect(results.filter((r) => r.status === "fulfilled")).toEqual([{ status: "fulfilled", value: { applied: true } }]);
    expect(calls).toEqual(["POST primary"]);
    expect(await prisma().interview.findMany()).toMatchObject([{ at: new Date(input.start), minutes: 45 }]);
    await expect(mobileInterview(input, "phone")).rejects.toMatchObject({ status: 409 });
    expect(calls).toHaveLength(1);
  });

  async function change(operation: "move" | "delete") {
    const initial = await prepare();
    await mobileInterview(initial, "phone");
    const input = {
      ...initial, operation, confirmation: undefined, revision: (await application()).updatedAt.toISOString(),
      previous: initial.start, start: operation === "move" ? "2031-04-24T10:00:00.000Z" : initial.start,
    };
    const review = await mobileInterview(input, "phone");
    expect(calls.filter((call) => !call.startsWith("GET"))).toEqual(["POST primary"]);
    if (!("confirmation" in review)) throw new Error("Expected change review");
    return { ...input, confirmation: review.confirmation };
  }

  it.each(["move", "delete"] as const)("confirms one mobile %s and updates the same round", async (operation) => {
    const input = await change(operation);
    expect(await mobileInterview(input, "phone")).toEqual({ applied: true });
    await expect(mobileInterview(input, "phone")).rejects.toMatchObject({ status: 409 });
    const at = operation === "delete" ? null : new Date(input.start);
    expect((await application()).nextInterviewAt).toEqual(at);
    expect(await prisma().interview.findMany()).toMatchObject([{ at }]);
    expect(events.size).toBe(at ? 1 : 0);
    expect(calls.filter((call) => !call.startsWith("GET"))).toHaveLength(2);
  });

  it("rejects both a changed review and an edit racing the Calendar PATCH", async () => {
    const input = await change("move");
    firstEvent().etag = '"v2"';
    await expect(mobileInterview(input, "phone")).rejects.toMatchObject({ status: 409 });
    firstEvent().etag = '"v1"';
    duringRequest = async (method) => { if (method === "PATCH") firstEvent().etag = '"v3"'; };
    await expect(mobileInterview(input, "phone")).rejects.toMatchObject({ status: 409 });
    expect(firstEvent().start.dateTime).toBe(input.previous);
    expect((await application()).nextInterviewAt).toEqual(new Date(input.previous));
    expect((await application()).interviewEventId).toBe(firstEvent().id);
  });

  it("refuses shared, recurring, unversioned or unrelated events even for review", async () => {
    const input = await change("delete");
    const event = firstEvent();
    calls = [];
    for (const extra of [{ attendees: [{ email: "guest@example.test" }] }, { recurrence: ["RRULE:FREQ=WEEKLY"] },
      { recurringEventId: "series" }, { attendeesOmitted: true }, { etag: undefined }, { extendedProperties: undefined }]) {
      events.set(event.id, { ...event, ...extra });
      await expect(mobileInterview({ ...input, confirmation: undefined }, "phone")).rejects.toMatchObject({ status: 409 });
    }
    expect(calls.every((call) => call.startsWith("GET"))).toBe(true);
    expect((await application()).interviewEventId).toBe(event.id);
  });

  it.each(["move", "delete"] as const)("recovers a lost mobile %s acknowledgement without repeating it", async (operation) => {
    const input = await change(operation);
    loseResponse = true;
    await expect(mobileInterview(input, "phone")).rejects.toThrow();
    expect((await application()).interviewEventId).toMatch(/^pending:change:/);
    await expect(mobileInterview(input, "phone")).rejects.toMatchObject({ status: 409 });
    await syncInterviewToCalendar("nw");
    expect((await application()).interviewEventId).toBe(operation === "delete" ? null : firstEvent().id);
    expect(calls.filter((call) => !call.startsWith("GET"))).toHaveLength(2);
  });

  it("blocks another device and an expired review", async () => {
    const input = await prepare();
    await prisma().personalToken.create({ data: {
      id: "second", name: "Second", hash: "second", passwordFingerprint: "test", readOnly: false,
    } });
    await expect(mobileInterview(input, "second")).rejects.toMatchObject({ status: 409 });
    const clock = vi.spyOn(Date, "now").mockReturnValue(Date.now() + 301_000);
    try {
      await expect(mobileInterview(input, "phone")).rejects.toMatchObject({ status: 409 });
    } finally {
      clock.mockRestore();
    }
    expect(calls).toEqual([]);
  });

  it("rechecks authorization after refreshing Google access", async () => {
    const input = await prepare();
    (globalThis as { googleTokens?: Map<string, unknown> }).googleTokens?.clear();
    const fake = globalThis.fetch;
    vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
      if (String(url).includes("/token")) await prisma().personalToken.delete({ where: { id: "phone" } });
      return fake(url, init);
    });
    await expect(mobileInterview(input, "phone")).rejects.toMatchObject({ status: 401 });
    expect(calls).toEqual([]);
    expect((await application()).nextInterviewAt).toBeNull();
  });

  it("rejects changed inputs, settings and revoked write access before insertion", async () => {
    const input = await prepare();
    await expect(mobileInterview({ ...input, start: "2031-04-24T11:00:00.000Z" }, "phone")).rejects.toMatchObject({ status: 409 });
    await prisma().setting.create({ data: { key: "calendarId", value: "work" } });
    await expect(mobileInterview(input, "phone")).rejects.toMatchObject({ status: 409 });
    await prisma().personalToken.update({ where: { id: "phone" }, data: { readOnly: true } });
    await expect(mobileInterview(input, "phone")).rejects.toMatchObject({ status: 401 });
    expect(calls).toEqual([]);
  });

  it("preserves the reservation after a lost acknowledgement and rejects a second confirmation", async () => {
    const input = await prepare();
    loseResponse = true;
    await expect(mobileInterview(input, "phone")).rejects.toThrow();
    expect((await application()).interviewEventId).toMatch(/^pending:/);
    await expect(mobileInterview(input, "phone")).rejects.toMatchObject({ status: 409 });
    expect(calls).toEqual(["POST primary"]);
  });
});

describe("Vitae to Google", () => {
  it.each(["DELETE", "PATCH"])("keeps an unresolved %s blocked while Google still shows the old event", async (method) => {
    await setDate("2031-01-01T12:00Z");
    const send = vi.fn();
    duringRequest = async (verb) => {
      if (verb !== "GET") {
        send(verb);
        throw new Error("network unavailable");
      }
    };
    await expect(setDate(method === "DELETE" ? null : "2031-01-02T12:00Z")).rejects.toThrow();
    const marker = (await application()).interviewEventId;
    expect(marker).toMatch(/^pending:change:/);
    await expect(syncInterviewToCalendar("nw")).rejects.toThrow("Calendar sync unconfirmed");
    expect(await pullInterviewEvents()).toBe(0);
    expect((await application()).interviewEventId).toBe(marker);
    expect(send.mock.calls).toEqual([[method]]);
  });

  it("keeps a newer link when a move completes late", async () => {
    await setDate("2031-01-01T12:00Z");
    duringRequest = async (method) => {
      if (method === "PATCH") await prisma().application.update({
        where: { id: "nw" }, data: { interviewEventId: "replacement", interviewCalendarId: "work" },
      });
    };
    await expect(setDate("2031-01-02T12:00Z")).rejects.toThrow("Calendar sync unconfirmed");
    expect(await application()).toMatchObject({ interviewEventId: "replacement", interviewCalendarId: "work" });
  });

  it("reconciles a lost move only after the exact interval is visible", async () => {
    await setDate("2031-01-01T12:00Z");
    const event = firstEvent();
    loseResponse = true;
    calls = [];
    await expect(setDate("2031-01-02T12:00Z")).rejects.toThrow();
    const marker = (await application()).interviewEventId;
    expect(marker).toMatch(/^pending:/);
    event.end.dateTime = "2031-01-02T13:00Z";
    await expect(syncInterviewToCalendar("nw")).rejects.toThrow();
    expect(await pullInterviewEvents()).toBe(0);
    expect((await application()).interviewEventId).toBe(marker);
    event.end.dateTime = "2031-01-02T12:45Z";
    await syncInterviewToCalendar("nw");
    expect((await application()).interviewEventId).toBe(event.id);
    expect(calls.filter((call) => !call.startsWith("GET"))).toEqual([`PATCH primary ${event.id}`]);
  });

  it("does not repeat an uncertain delete or clear it on an ambiguous 404", async () => {
    await setDate("2031-01-01T12:00Z");
    const event = firstEvent();
    loseResponse = true;
    calls = [];
    await expect(setDate(null)).rejects.toThrow();
    expect((await application()).interviewEventId).toMatch(/^pending:/);
    events.clear();
    await expect(syncInterviewToCalendar("nw")).rejects.toThrow();
    events.set(event.id, event);
    await syncInterviewToCalendar("nw");
    expect(await application()).toMatchObject({ interviewEventId: null, interviewCalendarId: null });
    expect(calls.filter((call) => !call.startsWith("GET"))).toEqual([`DELETE primary ${event.id}`]);
  });

  it("does not replace an event in a different calendar after a lost deletion", async () => {
    await setDate("2031-01-01T12:00Z");
    await prisma().setting.create({ data: { key: "calendarId", value: "work" } });
    loseResponse = true;
    calls = [];
    await expect(syncInterviewToCalendar("nw")).rejects.toThrow();
    loseResponse = false;
    await prisma().setting.update({ where: { key: "calendarId" }, data: { value: "other" } });
    await expect(syncInterviewToCalendar("nw")).rejects.toThrow();
    await prisma().setting.update({ where: { key: "calendarId" }, data: { value: "work" } });
    await syncInterviewToCalendar("nw");
    expect(calls.filter((call) => call.startsWith("POST"))).toEqual(["POST work"]);
    expect(calls.filter((call) => call.startsWith("DELETE"))).toHaveLength(1);
    expect((await application()).interviewCalendarId).toBe("work");
  });

  it("recovers from persisted state only after the event identity, owner and time match", async () => {
    const id = "b".repeat(32);
    const pending = `pending:${id}`;
    const start = new Date("2031-01-01T12:00Z");
    await prisma().application.update({ where: { id: "nw" }, data: {
      nextInterviewAt: start, interviewCalendarId: "primary", interviewEventId: pending,
    } });
    const event = {
      id, status: "confirmed", summary: "Interview", start: { dateTime: start.toISOString() },
      end: { dateTime: "2031-01-01T12:45:00Z" }, extendedProperties: { private: { dossierApplication: "nw" } },
    };
    for (const invalid of [
      { ...event, id: "wrong" },
      { ...event, extendedProperties: undefined },
      { ...event, extendedProperties: { private: { dossierApplication: "other" } } },
      { ...event, start: { dateTime: "2031-01-01T12:15:00Z" } },
      { ...event, status: "cancelled" },
    ]) {
      events.set(id, invalid);
      await expect(syncInterviewToCalendar("nw")).rejects.toThrow("Calendar sync unconfirmed");
      expect((await application()).interviewEventId).toBe(pending);
    }
    events.set(id, event);
    await syncInterviewToCalendar("nw");
    expect((await application()).interviewEventId).toBe(id);
    expect(calls).toEqual(Array(6).fill(`GET primary ${id}`));
  });

  it("recovers an accepted create by its reserved ID without another insert", async () => {
    loseResponse = true;
    const start = new Date("2031-01-01T12:00Z");
    await expect(scheduleInterview("nw", start)).rejects.toThrow("Calendar sync unconfirmed");
    const [id] = events.keys();
    expect(id).toMatch(/^[a-f0-9]{32}$/);
    expect((await application()).interviewEventId).toBe(`pending:${id}`);
    await syncInterviewToCalendar("nw");
    expect(calls).toEqual(["POST primary", `GET primary ${id}`]);
    expect((await application()).interviewEventId).toBe(id);
    expect(await prisma().interview.findFirst()).toMatchObject({ at: start, minutes: 45 });
  });

  it("keeps a concurrent sync from inserting while the first request is outstanding", async () => {
    let blocked = false;
    duringRequest = async (method) => {
      if (method !== "POST") return;
      duringRequest = undefined;
      try { await syncInterviewToCalendar("nw"); } catch { blocked = true; }
    };
    await scheduleInterview("nw", new Date("2031-01-01T12:00Z"));
    expect(blocked).toBe(true);
    expect(events.size).toBe(1);
    expect(calls.filter((call) => call.startsWith("POST"))).toHaveLength(1);
  });

  it("reports an uncertain create once and keeps the local date and round", async () => {
    const start = new Date("2031-01-01T12:00Z");
    let attempts = 0;
    duringRequest = async (method) => {
      if (method === "POST") {
        attempts++;
        throw new Error("connection lost");
      }
    };
    await expect(scheduleInterview("nw", start)).rejects.toThrow("Calendar sync unconfirmed");
    expect(attempts).toBe(1);
    const pending = (await application()).interviewEventId;
    expect(pending).toMatch(/^pending:[a-f0-9]{32}$/);
    expect(await pullInterviewEvents()).toBe(0);
    await expect(syncInterviewToCalendar("nw")).rejects.toThrow("Calendar sync unconfirmed");
    expect(attempts).toBe(1);
    expect(await application()).toMatchObject({ nextInterviewAt: start, interviewEventId: pending });
    expect(await prisma().interview.findFirst()).toMatchObject({ at: start });
  });

  it("does not push a date that replaced the requested one", async () => {
    await setDate("2031-01-01T12:00Z");
    calls = [];
    await expect(syncInterviewToCalendar("nw", null)).rejects.toThrow("Calendar sync unconfirmed");
    expect(calls).toEqual([]);
  });

  it("never moves or deletes an event belonging to another application", async () => {
    await scheduleInterview("nw", new Date("2031-01-01T12:00Z"));
    const event = firstEvent();
    event.extendedProperties = { private: { dossierApplication: "other" } };
    calls = [];
    await expect(setDate("2031-02-01T12:00Z")).rejects.toThrow();
    await expect(setDate(null)).rejects.toThrow();
    expect(calls).toEqual([`GET primary ${event.id}`, `GET primary ${event.id}`]);
  });

  it("preserves a replacement link if creation finishes late", async () => {
    duringRequest = async (method) => {
      if (method === "POST") await prisma().application.update({
        where: { id: "nw" }, data: { interviewEventId: "new", interviewCalendarId: "work" },
      });
    };
    await expect(scheduleInterview("nw", new Date("2031-01-01T12:00Z"))).rejects.toThrow();
    expect(await application()).toMatchObject({ interviewEventId: "new", interviewCalendarId: "work" });
    expect(await prisma().interview.findFirst()).toMatchObject({ minutes: null });
  });

  it("adds the interview, moves it keeping its length, and deletes it with the date", async () => {
    const result = await scheduleInterview("nw", new Date("2026-10-22T11:00:00Z"));
    const added = firstEvent();
    expect(result).toEqual({ inCalendar: true, eventLink: `https://calendar.google.com/event?eid=${added.id}` });
    expect(await application()).toMatchObject({ interviewEventId: added.id, interviewCalendarId: "primary" });
    expect(added).toMatchObject({ summary: "Interview · Product Designer · Northwind", extendedProperties: { private: { dossierApplication: "nw" } } });
    expect(added.start).toEqual({ dateTime: "2026-10-22T11:00:00.000Z", timeZone: "Europe/Berlin" });
    expect(added.end.dateTime).toBe("2026-10-22T11:45:00.000Z");

    // Made an hour long in Google, then moved in Vitae: still an hour long.
    added.end.dateTime = "2026-10-22T12:00:00.000Z";
    await setDate("2026-10-23T09:00:00Z");
    expect(events.get(added.id)).toMatchObject({ start: { dateTime: "2026-10-23T09:00:00.000Z" }, end: { dateTime: "2026-10-23T10:00:00.000Z" } });
    expect(events.size).toBe(1);

    expect(await setDate(null)).toEqual({ inCalendar: true, eventLink: null });
    expect(events.size).toBe(0);
    expect(await application()).toMatchObject({ interviewEventId: null, interviewCalendarId: null });
  });

  it("adds the event again when it was deleted in Google, and leaves an unchanged one alone", async () => {
    await scheduleInterview("nw", new Date("2026-10-22T11:00:00Z"));
    calls = [];
    await syncInterviewToCalendar("nw");
    const old = firstEvent().id;
    expect(calls).toEqual([`GET primary ${old}`]);
    events.clear();
    await setDate("2026-10-24T09:00:00Z");
    expect(events.size).toBe(1);
    expect(firstEvent().id).not.toBe(old);
    expect(await application()).toMatchObject({ interviewEventId: firstEvent().id });
  });

  it("moves the interview to the calendar chosen now", async () => {
    await scheduleInterview("nw", new Date("2026-10-22T11:00:00Z"));
    await prisma().setting.create({ data: { key: "calendarId", value: "work@group.calendar.google.com" } });
    const old = firstEvent().id;
    await setDate("2026-10-22T13:00:00Z");
    expect(calls.slice(-3)).toEqual([`GET primary ${old}`, `DELETE primary ${old}`, "POST work@group.calendar.google.com"]);
    expect(await application()).toMatchObject({ interviewEventId: firstEvent().id, interviewCalendarId: "work@group.calendar.google.com" });
  });

  it("does nothing while interviews aren't kept in the calendar", async () => {
    await prisma().setting.create({ data: { key: "calendarEvents", value: "false" } });
    expect(await scheduleInterview("nw", new Date("2026-10-22T11:00:00Z"))).toEqual({ inCalendar: false, eventLink: null });
    expect(calls).toEqual([]);
    expect((await application()).nextInterviewAt).toEqual(new Date("2026-10-22T11:00:00Z"));
  });
});

describe("Google to Vitae", () => {
  it("ignores an event with a different private application ID", async () => {
    const start = new Date("2031-01-01T12:00Z");
    await scheduleInterview("nw", start);
    const event = firstEvent();
    event.extendedProperties = { private: { dossierApplication: "other" } };
    event.start.dateTime = "2031-01-02T12:00Z";
    expect(await pullInterviewEvents()).toBe(0);
    expect((await application()).nextInterviewAt).toEqual(start);
  });

  it("ignores a stale deletion when the link changes during GET", async () => {
    const start = new Date("2031-01-01T12:00Z");
    await scheduleInterview("nw", start);
    events.clear();
    duringRequest = async () => {
      await prisma().application.update({ where: { id: "nw" }, data: { interviewEventId: "new" } });
    };
    expect(await pullInterviewEvents()).toBe(0);
    expect(await application()).toMatchObject({ nextInterviewAt: start, interviewEventId: "new" });
    expect(await prisma().interview.findFirst()).toMatchObject({ at: start });
  });

  it("follows an event moved in Google, and drops the date when it's deleted", async () => {
    await scheduleInterview("nw", new Date("2026-10-22T11:00:00Z"));
    expect(await pullInterviewEvents()).toBe(0);

    firstEvent().start.dateTime = "2026-10-22T08:30:00+02:00";
    expect(await pullInterviewEvents({ applicationId: "nw" })).toBe(1);
    expect((await application()).nextInterviewAt).toEqual(new Date("2026-10-22T06:30:00Z"));

    firstEvent().status = "cancelled";
    expect(await pullInterviewEvents()).toBe(1);
    expect(await application()).toMatchObject({ nextInterviewAt: null, interviewEventId: null, interviewCalendarId: null });
  });

  it("does nothing while interviews aren't kept in the calendar", async () => {
    await scheduleInterview("nw", new Date("2026-10-22T11:00:00Z"));
    events.clear();
    await prisma().setting.create({ data: { key: "calendarEvents", value: "false" } });
    expect(await pullInterviewEvents()).toBe(0);
    expect((await application()).nextInterviewAt).toEqual(new Date("2026-10-22T11:00:00Z"));
  });
});

describe("the dashboard calendar's data (E15-6)", () => {
  const week = ["2026-10-19", "2026-10-20", "2026-10-21", "2026-10-22", "2026-10-23", "2026-10-24", "2026-10-25"];

  it("shows Google's events with the interviews linked, and interviews that aren't in Google", async () => {
    await scheduleInterview("nw", new Date("2026-10-22T11:00:00Z"));
    await prisma().application.create({ data: { id: "lg", company: "Ledgerly", role: "Designer", status: "INTERVIEW", nextInterviewAt: new Date("2026-10-23T08:00:00Z") } });
    events.set("dentist", { id: "dentist", status: "confirmed", summary: "Dentist", start: { dateTime: "2026-10-21T13:00:00Z" }, end: { dateTime: "2026-10-21T13:30:00Z" } });
    events.set("trip", { id: "trip", status: "confirmed", summary: "", start: { date: "2026-10-24" } as never, end: { date: "2026-10-26" } as never });
    events.set("later", { id: "later", status: "confirmed", summary: "Next week", start: { dateTime: "2026-10-28T09:00:00Z" }, end: { dateTime: "2026-10-28T10:00:00Z" } });

    const calendar = await loadCalendar(week);
    expect(calendar).toMatchObject({ timeZone: "Europe/Berlin", source: { status: "google" } });
    const byId = Object.fromEntries(calendar.items.map((item) => [item.id, item]));
    expect(Object.keys(byId).sort()).toEqual(["dentist", firstEvent().id, "interview-lg", "trip"].sort());
    expect(byId[firstEvent().id]).toMatchObject({ kind: "interview", href: "/applications/nw", external: false, title: "Interview · Product Designer · Northwind" });
    expect(byId.dentist).toMatchObject({ kind: "event", href: "https://calendar.google.com/event?eid=dentist", external: true });
    expect(byId.trip).toMatchObject({ allDay: true, startDay: "2026-10-24", endDay: "2026-10-26", title: "(No title)" });
    expect(byId["interview-lg"]).toMatchObject({ kind: "interview", href: "/applications/lg", start: new Date("2026-10-23T08:00:00Z"), end: new Date("2026-10-23T08:45:00Z") });
  });

  it("shows only interviews, saying why, without the calendar", async () => {
    await prisma().application.update({ where: { id: "nw" }, data: { nextInterviewAt: new Date("2026-10-22T11:00:00Z") } });
    await prisma().googleAccount.update({ where: { id: "google" }, data: { scopes: "openid email" } });
    expect(await loadCalendar(week)).toMatchObject({ source: { status: "no-permission" }, items: [{ id: "interview-nw", kind: "interview" }] });
    await prisma().googleAccount.deleteMany();
    expect((await loadCalendar(week)).source).toEqual({ status: "not-connected" });
  });

  it("says when Google's calendar didn't load", async () => {
    vi.stubGlobal("fetch", vi.fn(async (url: string | URL) => (String(url).includes("/token") ? new Response(JSON.stringify({ access_token: "access", expires_in: 3600 })) : new Response("", { status: 500 }))));
    expect((await loadCalendar(week)).source).toEqual({ status: "failed", message: "Google had a problem with that. Try again in a moment." });
  });
});
