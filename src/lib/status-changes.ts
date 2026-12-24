import "server-only";

import { randomBytes } from "node:crypto";
import type { Prisma, PrismaClient, StatusEvent } from "@/generated/prisma/client";
import type { ApplicationStatus, SentVia } from "@/generated/prisma/enums";

import { usesSqlite } from "./database";
import { frozenDataForSend, unfrozenData } from "./frozen-copy";
import { advance, undoChange } from "./status";

// Database side of the status model: every status change is written here, in
// a transaction, together with its StatusEvent.

export type StatusChangeResult =
  | { outcome: "changed"; event: StatusEvent }
  | { outcome: "unchanged" }
  | { outcome: "not-found" };

// Shared with backend/internal/store/status.go. Writers hold the application
// lock. A position can be reused after undo, but the full ID never repeats.
const eventPrefix = (position: number) => `ev2_${String(position).padStart(12, "0")}_`;

async function statusTransaction(db: PrismaClient, write: (tx: Prisma.TransactionClient) => Promise<StatusChangeResult>) {
  if (usesSqlite()) return db.$transaction(write);
  // A first send reads the profile across several queries. Retry only known
  // transaction conflicts; never replay a send after an uncertain commit.
  for (let attempt = 1; ; attempt++) {
    try {
      return await db.$transaction(write, { isolationLevel: "RepeatableRead" });
    } catch (error) {
      if (attempt >= 3 || !(error instanceof Error) || !("code" in error)) throw error;
      // The raw row-lock UPDATE reports P2010 with the adapter's SQLSTATE.
      const meta = ("meta" in error ? error.meta : null) as {
        driverAdapterError?: { cause?: { originalCode?: string } };
      } | null;
      const serializationFailure = error.code === "P2010" && meta?.driverAdapterError?.cause?.originalCode === "40001";
      if (error.code !== "P2034" && !serializationFailure) throw error;
    }
  }
}

/** Moves an application to `to` and records the change; `sentVia` says how, when this is its first send (E29-7). */
export async function applyStatusChange(
  db: PrismaClient,
  applicationId: string,
  to: ApplicationStatus,
  now = new Date(),
  { sentVia }: { sentVia?: SentVia } = {},
): Promise<StatusChangeResult> {
  return statusTransaction(db, (tx) => applyStatusInTransaction(tx, applicationId, to, now, sentVia));
}

export async function applyStatusInTransaction(
  tx: Prisma.TransactionClient, applicationId: string, to: ApplicationStatus, now: Date, sentVia?: SentVia,
): Promise<StatusChangeResult> {
    // Lock the row so two changes to the same application can't interleave:
    // a write that changes nothing locks it in PostgreSQL and SQLite alike.
    await tx.$executeRaw`UPDATE "Application" SET id = id WHERE id = ${applicationId}`;
    const application = await tx.application.findUnique({
      where: { id: applicationId },
      select: { status: true, furthestStage: true, sentAt: true, boardSort: true },
    });
    if (!application) return { outcome: "not-found" };

    const change = advance(application, to, now);
    if (!change) return { outcome: "unchanged" };

    // Its first send: from here on it keeps what it was sent with (#299).
    const firstSend = application.sentAt === null && change.update.sentAt !== null;
    // Without a place, it goes on top of its new column (public issue 60).
    await tx.application.update({
      where: { id: applicationId },
      data: { ...change.update, boardSort: null, ...(firstSend ? { ...(await frozenDataForSend(tx, applicationId)), ...(sentVia ? { sentVia } : {}) } : {}) },
    });
    const position = 1 + (await tx.statusEvent.count({ where: { applicationId } }));
    const id = eventPrefix(position) + randomBytes(16).toString("hex");
    const event = await tx.statusEvent.create({ data: { id, applicationId, ...change.event, previousBoardSort: application.boardSort } });
    return { outcome: "changed", event };
}

export type UndoResult =
  | { outcome: "undone"; status: ApplicationStatus }
  | { outcome: "superseded" }
  | { outcome: "not-found" };

/**
 * Undoes a status change: restores the status, furthest stage, sent date and
 * place on the board from before it and deletes its event. Only the application's latest change
 * can be undone; after a newer one, the result is "superseded".
 */
export async function undoStatusChange(db: PrismaClient, eventId: string): Promise<UndoResult> {
  return db.$transaction(async (tx) => {
    const event = await tx.statusEvent.findUnique({ where: { id: eventId } });
    if (!event) return { outcome: "not-found" };

    await tx.$executeRaw`UPDATE "Application" SET id = id WHERE id = ${event.applicationId}`;
    const history = await tx.statusEvent.findMany({
      where: { applicationId: event.applicationId },
      orderBy: [{ at: "desc" }, { id: "desc" }],
      select: { id: true, to: true },
    });
    // Legacy timestamps may be backdated or tied. A repeated destination
    // cannot identify the last transition, even when its saved fields match.
    const numbered = history.filter(({ id }) => /^ev2_\d{12}_[0-9a-f]{32}$/.test(id));
    if (numbered.length) {
      const positions = new Set(numbered.map(({ id }) => id.slice(0, eventPrefix(1).length)));
      // Numbered writes must be a contiguous suffix after any legacy prefix.
      if (!event.id.startsWith(eventPrefix(history.length)) ||
          !numbered.some(({ id }) => id === event.id) ||
          !numbered.every((_, i) => positions.has(eventPrefix(history.length - i)))) {
        return { outcome: "superseded" };
      }
    } else if (history[0]?.id !== event.id || history.filter(row => row.to === event.to).length !== 1) {
      return { outcome: "superseded" };
    }

    const restored = undoChange(event);
    // Never undo an event whose result no longer holds.
    const current = await tx.application.findUniqueOrThrow({
      where: { id: event.applicationId },
      select: { status: true, furthestStage: true, sentAt: true, frozen: true },
    });
    const expected = advance(restored, event.to, event.at)?.update;
    if (!expected || current.status !== expected.status || current.furthestStage !== expected.furthestStage ||
        current.sentAt?.getTime() !== expected.sentAt?.getTime()) {
      return { outcome: "superseded" };
    }
    // Undoing the first send means it was never sent: it follows the profile again (#299).
    const { frozen } = current;
    await tx.application.update({
      where: { id: event.applicationId },
      // Never sent after all: nor how (E29-7).
      data: { ...restored, boardSort: event.previousBoardSort, ...(restored.sentAt === null ? { sentVia: null } : {}), ...(restored.sentAt === null && frozen !== null ? unfrozenData(frozen) : {}) },
    });
    await tx.statusEvent.delete({ where: { id: event.id } });
    return { outcome: "undone", status: restored.status };
  });
}
