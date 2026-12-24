import { afterAll, beforeEach, describe, expect, it } from "vitest";

import { createTestClient, resetDatabase } from "@/test/db";

import { applyStatusChange, undoStatusChange } from "./status-changes";

const db = createTestClient();

beforeEach(() => resetDatabase(db));
afterAll(() => db.$disconnect());

const t = (minute: number) => new Date(Date.UTC(2026, 8, 27, 12, minute));

async function fields(id: string) {
  return db.application.findUniqueOrThrow({
    where: { id },
    select: { status: true, furthestStage: true, sentAt: true },
  });
}

describe("applyStatusChange", () => {
  it("updates the application and records the event in one go", async () => {
    const { id } = await db.application.create({ data: { company: "Ledgerly" } });
    const result = await applyStatusChange(db, id, "SENT", t(0));

    expect(result).toMatchObject({
      outcome: "changed",
      event: { applicationId: id, from: "DRAFT", to: "SENT", at: t(0), previousFurthestStage: null, previousSentAt: null },
    });
    expect(await fields(id)).toEqual({ status: "SENT", furthestStage: "SENT", sentAt: t(0) });
  });

  it("records nothing when the status doesn't change", async () => {
    const { id } = await db.application.create({ data: {} });
    expect(await applyStatusChange(db, id, "DRAFT", t(0))).toEqual({ outcome: "unchanged" });
    expect(await db.statusEvent.count()).toBe(0);
  });

  it("reports a missing application", async () => {
    expect(await applyStatusChange(db, "missing", "SENT", t(0))).toEqual({ outcome: "not-found" });
  });

  it("applies concurrent changes one after the other", async () => {
    const { id } = await db.application.create({ data: {} });
    await Promise.all([
      applyStatusChange(db, id, "SENT", t(0)),
      applyStatusChange(db, id, "SCREENING", t(1)),
    ]);
    const events = await db.statusEvent.findMany({ orderBy: { id: "asc" } });
    // Whichever ran second saw the first one's result.
    expect(events).toHaveLength(2);
    expect(events[1].from).toBe(events[0].to);
    expect((await fields(id)).furthestStage).toBe("SCREENING");
  });
});

describe("a card's place on the board (public issue 60)", () => {
  const place = async (id: string) => (await db.application.findUniqueOrThrow({ where: { id } })).boardSort;

  it("gives it up on a status change, so the card goes on top of its new column", async () => {
    const { id } = await db.application.create({ data: { boardSort: 3 } });
    expect(await applyStatusChange(db, id, "SENT", t(0))).toMatchObject({ event: { previousBoardSort: 3 } });
    expect(await place(id)).toBeNull();
  });

  it("gets it back on Undo", async () => {
    const { id } = await db.application.create({ data: { boardSort: 3 } });
    const change = await applyStatusChange(db, id, "SENT", t(0));
    if (change.outcome !== "changed") throw new Error("expected a change");
    await undoStatusChange(db, change.event.id);
    expect(await place(id)).toBe(3);
  });
});

describe("undoStatusChange", () => {
  it("rejects a numbered history with a missing position even when the last position matches", async () => {
    const { id } = await db.application.create({ data: {} });
    const first = await applyStatusChange(db, id, "SENT", t(1));
    const latest = await applyStatusChange(db, id, "OFFER", t(2));
    if (first.outcome !== "changed" || latest.outcome !== "changed") throw new Error("expected changes");
    await db.statusEvent.update({ where: { id: first.event.id }, data: { id: `ev2_000000000003_${"a".repeat(32)}` } });
    expect(await undoStatusChange(db, latest.event.id)).toEqual({ outcome: "superseded" });
    expect(await fields(id)).toMatchObject({ status: "OFFER" });
    expect(await db.statusEvent.count({ where: { applicationId: id } })).toBe(2);
  });

  it.each([1, 3])("rejects ambiguous legacy cycles with the first offer at minute %i", async minute => {
    const { id } = await db.application.create({ data: {} });
    for (const [status, at, legacy] of [["OFFER", minute, "z"], ["SENT", 1, "b"], ["OFFER", 1, "a"]] as const) {
      const result = await applyStatusChange(db, id, status, t(at));
      if (result.outcome !== "changed") throw new Error("expected a change");
      await db.statusEvent.update({ where: { id: result.event.id }, data: { id: legacy } });
    }
    const snapshot = async () => ({
      application: await db.application.findUniqueOrThrow({ where: { id } }),
      events: await db.statusEvent.findMany({ where: { applicationId: id }, orderBy: { id: "asc" } }),
    });
    const before = await snapshot();
    for (const candidate of ["z", "a"]) {
      expect(await undoStatusChange(db, candidate)).toEqual({ outcome: "superseded" });
    }
    expect(await snapshot()).toEqual(before);
  });

  it("preserves legacy history and never reuses an undo target after replacement", async () => {
    const { id } = await db.application.create({ data: {} });
    const sent = await applyStatusChange(db, id, "SENT", t(4));
    if (sent.outcome !== "changed") throw new Error("expected a change");
    const legacy = await db.statusEvent.update({ where: { id: sent.event.id }, data: { id: "legacy-event" } });
    const next = await applyStatusChange(db, id, "INTERVIEW", t(1));
    if (next.outcome !== "changed") throw new Error("expected a change");
    expect(await undoStatusChange(db, legacy.id)).toEqual({ outcome: "superseded" });
    expect(await undoStatusChange(db, next.event.id)).toEqual({ outcome: "undone", status: "SENT" });
    const replacement = await applyStatusChange(db, id, "INTERVIEW", t(1));
    if (replacement.outcome !== "changed") throw new Error("expected a change");
    expect(await undoStatusChange(db, next.event.id)).toEqual({ outcome: "not-found" });
    expect(await undoStatusChange(db, replacement.event.id)).toEqual({ outcome: "undone", status: "SENT" });
    expect(await undoStatusChange(db, legacy.id)).toEqual({ outcome: "undone", status: "DRAFT" });
  });

  it("blocks undo when an older writer appended unnumbered history", async () => {
    const { id } = await db.application.create({ data: {} });
    const sent = await applyStatusChange(db, id, "SENT", t(3));
    if (sent.outcome !== "changed") throw new Error("expected a change");
    await db.statusEvent.create({ data: { applicationId: id, from: "SENT", to: "DRAFT", at: t(1) } });
    await db.statusEvent.create({ data: { applicationId: id, from: "DRAFT", to: "SENT", at: t(2) } });
    expect(await undoStatusChange(db, sent.event.id)).toEqual({ outcome: "superseded" });
    expect(await db.statusEvent.count()).toBe(3);
  });

  it("undoes a backdated cycle in write order even when all status fields repeat", async () => {
    const { id } = await db.application.create({ data: {} });
    const changes = [];
    for (const [status, minute] of [["OFFER", 3], ["SENT", 1], ["OFFER", 1]] as const) {
      const result = await applyStatusChange(db, id, status, t(minute));
      if (result.outcome !== "changed") throw new Error("expected a change");
      changes.push(result.event);
    }
    expect(await undoStatusChange(db, changes[0].id)).toEqual({ outcome: "superseded" });
    expect(await undoStatusChange(db, changes[2].id)).toEqual({ outcome: "undone", status: "SENT" });
    expect(await undoStatusChange(db, changes[1].id)).toEqual({ outcome: "undone", status: "OFFER" });
    expect(await undoStatusChange(db, changes[0].id)).toEqual({ outcome: "undone", status: "DRAFT" });
  });

  it("restores the previous status, stage and sent date, and deletes the event", async () => {
    const { id } = await db.application.create({ data: {} });
    await applyStatusChange(db, id, "SCREENING", t(0));
    const accidental = await applyStatusChange(db, id, "OFFER", t(1));
    if (accidental.outcome !== "changed") throw new Error("expected a change");

    expect(await undoStatusChange(db, accidental.event.id)).toEqual({ outcome: "undone", status: "SCREENING" });
    expect(await fields(id)).toEqual({ status: "SCREENING", furthestStage: "SCREENING", sentAt: t(0) });
    expect(await db.statusEvent.count()).toBe(1);
  });

  it("undoes a first move out of Draft completely", async () => {
    const { id } = await db.application.create({ data: {} });
    const sent = await applyStatusChange(db, id, "SENT", t(0));
    if (sent.outcome !== "changed") throw new Error("expected a change");

    await undoStatusChange(db, sent.event.id);
    expect(await fields(id)).toEqual({ status: "DRAFT", furthestStage: null, sentAt: null });
  });

  it("preserves a backdated move even when the application returns to the same status", async () => {
    const { id } = await db.application.create({ data: {} });
    const sent = await applyStatusChange(db, id, "SENT", t(3), { sentVia: "PORTAL" });
    if (sent.outcome !== "changed") throw new Error("expected a change");
    await applyStatusChange(db, id, "OFFER", t(1));
    await applyStatusChange(db, id, "SENT", t(2));
    const read = () => db.application.findUniqueOrThrow({ where: { id }, include: { events: { orderBy: { at: "asc" } } } });
    const before = await read();
    expect(before).toMatchObject({ status: "SENT", furthestStage: "OFFER", sentVia: "PORTAL" });
    expect(await undoStatusChange(db, sent.event.id)).toEqual({ outcome: "superseded" });
    expect(await read()).toEqual(before);
  });

  it("only undoes the latest change", async () => {
    const { id } = await db.application.create({ data: {} });
    const first = await applyStatusChange(db, id, "SENT", t(0));
    await applyStatusChange(db, id, "INTERVIEW", t(1));
    if (first.outcome !== "changed") throw new Error("expected a change");

    expect(await undoStatusChange(db, first.event.id)).toEqual({ outcome: "superseded" });
    expect((await fields(id)).status).toBe("INTERVIEW");
    expect(await undoStatusChange(db, "missing")).toEqual({ outcome: "not-found" });
  });
});

describe("how it was sent (E29-7)", () => {
  const via = async (id: string) => (await db.application.findUniqueOrThrow({ where: { id }, select: { sentVia: true } })).sentVia;

  it("keeps it on the first send only, and forgets it when that send is undone", async () => {
    const { id } = await db.application.create({ data: { company: "Ledgerly" } });
    const sent = await applyStatusChange(db, id, "SENT", t(0), { sentVia: "GMAIL" });
    expect(await via(id)).toBe("GMAIL");

    // Moving on later doesn't change how it went out.
    await applyStatusChange(db, id, "SCREENING", t(1), { sentVia: "EMAIL" });
    expect(await via(id)).toBe("GMAIL");

    await undoStatusChange(db, (await db.statusEvent.findFirstOrThrow({ where: { to: "SCREENING" } })).id);
    expect(await via(id)).toBe("GMAIL");
    if (sent.outcome !== "changed") throw new Error("not sent");
    await undoStatusChange(db, sent.event.id);
    expect(await via(id)).toBeNull();
  });

  it("stays unsaid when it isn't given", async () => {
    const { id } = await db.application.create({ data: {} });
    await applyStatusChange(db, id, "SENT", t(0));
    expect(await via(id)).toBeNull();
  });
});
