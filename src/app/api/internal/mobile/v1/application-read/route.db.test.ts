import { afterAll, beforeEach, expect, it, vi } from "vitest";
import { createTestClient, resetDatabase, TEST_PROFILE_ID } from "@/test/db";
import { POST } from "./route";

const db = vi.hoisted(() => ({ client: undefined as ReturnType<typeof createTestClient> | undefined }));
const event = vi.hoisted(() => vi.fn());
vi.mock("@/lib/prisma", async () => {
  const { createTestClient } = await import("@/test/db");
  db.client = createTestClient();
  return { prisma: db.client };
});
vi.mock("@/lib/mobile-internal-request", () => ({
  readMobileInternal: async (req: Request) => ({ json: await req.json(), verified: { id: "reader" } }),
}));
vi.mock("@/lib/google/account", () => ({
  googleConnection: async () => ({ status: "connected", canUseCalendar: true }),
}));
vi.mock("@/lib/google/calendar", () => ({ getEvent: event }));
vi.mock("@/lib/settings-data", () => ({ loadSettings: async () => ({ calendarId: "primary" }) }));
vi.mock("@/lib/pdf/render", () => ({ renderPdf: vi.fn() }));

const read = (operation: string) => POST(new Request("https://localhost/", {
  method: "POST", body: JSON.stringify({ operation, applicationId: "app", profileId: TEST_PROFILE_ID }),
}));
beforeEach(async () => {
  for (const flag of ["INTERNAL", "GMAIL_READ", "CALENDAR_READ"]) vi.stubEnv(`DOSSIER_MOBILE_${flag}`, "true");
  const client = db.client!;
  await resetDatabase(client);
  await client.personalToken.create({ data: {
    id: "reader", name: "Reader", readOnly: true, hash: "reader", passwordFingerprint: "test",
  } });
  await client.application.create({ data: { id: "app", profileId: TEST_PROFILE_ID, interviewEventId: "interview", interviewCalendarId: "linked-calendar" } });
});
afterAll(async () => {
  vi.unstubAllEnvs();
  await db.client!.$disconnect();
});

it("returns only linked, visible mail headers", async () => {
  const sentAt = new Date();
  await db.client!.emailMessage.createMany({ data: ["linked", "unlinked", "dismissed"].map((id) => ({
    gmailId: id, threadId: id, subject: id, body: "Private", direction: "INCOMING" as const, sentAt,
    applicationId: id === "unlinked" ? null : "app", dismissedAt: id === "dismissed" ? sentAt : null,
  })) });
  expect(await (await read("gmail")).json()).toEqual({
    items: [{ subject: "linked", direction: "INCOMING", sentAt: sentAt.toISOString() }],
  });
});

it("keeps pending Calendar reservations private", async () => {
  await db.client!.application.update({ where: { id: "app" }, data: { interviewEventId: `pending:${"a".repeat(32)}` } });
  event.mockClear();
  expect((await read("calendar")).status).toBe(409);
  expect(event).not.toHaveBeenCalled();
});

it("restricts Calendar details to the linked event and rechecks revocation", async () => {
  const start = new Date();
  const linked = { id: "interview", applicationId: "app", start, end: null, place: "Office", people: ["Private"] };
  event.mockResolvedValueOnce(linked).mockResolvedValueOnce({ ...linked, applicationId: "other" });
  expect(await (await read("calendar")).json()).toEqual({ event: { start: start.toISOString(), end: null, place: "Office" } });
  expect(event).toHaveBeenCalledWith("linked-calendar", "interview", expect.any(AbortSignal));
  expect((await read("calendar")).status).toBe(404);
  event.mockImplementationOnce(async () => {
    await db.client!.personalToken.delete({ where: { id: "reader" } });
    return linked;
  });
  expect((await read("calendar")).status).toBe(401);
});

it("discards a Calendar result when the application changes calendars during the read", async () => {
  event.mockImplementationOnce(async () => {
    await db.client!.application.update({ where: { id: "app" }, data: { interviewCalendarId: "another" } });
    return { id: "interview", applicationId: "app", start: new Date(), end: null, place: "Old location" };
  });
  expect((await read("calendar")).status).toBe(409);
});
