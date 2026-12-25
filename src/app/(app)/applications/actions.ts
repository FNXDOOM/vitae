"use server";

import { revalidatePath } from "next/cache";
import { cookies } from "next/headers";
import { z } from "zod";

import { ApplicationStatus } from "@/generated/prisma/enums";
import { action, ActionError } from "@/lib/action";
import { SESSION_COOKIE } from "@/lib/auth/session";
import { parseStatusParam, SORT_KEYS, statusParamValue, VIEWS } from "@/lib/applications-list";
import { boardOrder, withShownOrder } from "@/lib/board-order";
import { prisma } from "@/lib/prisma";
import { loadSettings, saveSettings } from "@/lib/settings-data";

// Only forward the authenticated browser session to a configured Go origin.
// Do not fall back to a second writer after a timeout or a lost response.
async function writeThroughGo(operation: "view" | "order", payload: object) {
  const upstream = process.env.DOSSIER_GO_URL;
  const unavailable = new ActionError("The application settings service is unavailable. Refresh and try again.");
  if (!upstream || !URL.canParse(upstream)) throw unavailable;
  const url = new URL(upstream);
  const loopback = ["localhost", "127.0.0.1", "[::1]"].includes(url.hostname);
  if (
    (url.protocol !== "https:" && !(url.protocol === "http:" && loopback)) ||
    url.username || url.password || url.pathname !== "/" || url.search || url.hash
  ) throw unavailable;

  const session = (await cookies()).get(SESSION_COOKIE);
  if (!session?.value) throw unavailable;
  url.pathname = `/api/web/v1/applications/${operation}`;
  const response = await fetch(url, {
    method: "POST",
    headers: { "Content-Type": "application/json", Origin: url.origin, Cookie: `${SESSION_COOKIE}=${session.value}` },
    body: JSON.stringify(payload),
    cache: "no-store",
    redirect: "error",
    signal: AbortSignal.timeout(15_000),
  }).catch(() => null);
  if (response?.status !== 204) {
    throw new ActionError("Could not confirm the change. Refresh the applications page before trying again.");
  }
}

/**
 * Remembers how the Applications screen was left (LST-7), for the next
 * visit: the sort, and the view, for all applications or for the status on
 * show (E29-1, LB1), where Board is remembered over the list.
 */
export const rememberListView = action(
  z.object({
    view: z.enum(VIEWS),
    status: z.string().nullable().optional(),
    sort: z.object({ key: z.enum(SORT_KEYS), reversed: z.boolean() }),
  }),
  async ({ view, status, sort }) => {
    const applicationsSort = `${sort.reversed ? "-" : ""}${sort.key}`;
    const asked = status ? parseStatusParam(status) : null;
    if (process.env.DOSSIER_WEB_GO_VIEW === "true") {
      await writeThroughGo("view", { view, sort: applicationsSort, status: asked ? statusParamValue(asked) : null });
      return null;
    }
    if (!asked) {
      await saveSettings({ applicationsView: view, applicationsSort });
      return null;
    }
    const key = statusParamValue(asked);
    const { applicationsBoardStatuses } = await loadSettings();
    const others = applicationsBoardStatuses.filter((entry) => entry !== key);
    await saveSettings({ applicationsSort, applicationsBoardStatuses: view === "board" ? [...others, key] : others });
    return null;
  },
);

/**
 * Writes a board column's new order (public issue 60). `ids` are the cards on
 * screen; the whole column gets a place, so what a search or the archive
 * hides stays where it is. Reordering isn't news, so "Updated" stays as it was.
 */
export const reorderBoard = action(
  z.object({
    status: z.enum(ApplicationStatus),
    ids: z.array(z.string().min(1)).min(1),
  }),
  async ({ status, ids }) => {
    if (process.env.DOSSIER_WEB_GO_ORDER === "true") {
      await writeThroughGo("order", { status, ids });
      revalidatePath("/applications");
      return null;
    }
    const column = await prisma.application.findMany({
      where: { status, awaitingReview: false },
      select: { id: true, boardSort: true, updatedAt: true },
    });
    await prisma.$transaction(
      withShownOrder(column.sort(boardOrder), ids).map(({ id, updatedAt }, boardSort) =>
        prisma.application.updateMany({ where: { id, status }, data: { boardSort, updatedAt } }),
      ),
    );
    revalidatePath("/applications");
    return null;
  },
);
