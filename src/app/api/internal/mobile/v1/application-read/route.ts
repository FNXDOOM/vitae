import { z } from "zod";
import { prisma } from "@/lib/prisma";
import { authorizeAI, DocumentAIError } from "@/lib/jobs/document-ai-scope";
import { MOBILE_READ_PATH } from "@/lib/mobile-internal-auth";
import { readMobileInternal } from "@/lib/mobile-internal-request";
import { renderPdf } from "@/lib/pdf/render";
import { pdfDownload } from "@/lib/pdf/downloads";
import { resolveFileName } from "@/lib/file-name";
import { loadProfileName } from "@/lib/profile-data";
import { googleConnection } from "@/lib/google/account";
import { getEvent } from "@/lib/google/calendar";
import { loadSettings } from "@/lib/settings-data";
import { pdfStyle, pdfThemeId, tailoredPath } from "@/lib/pdf/tailored-path";
import { THEME_FONTS } from "@/lib/themes";
import { loadThemes } from "@/lib/theme-data";

export const runtime = "nodejs";
const id = z.string().regex(/^[a-zA-Z0-9_-]{1,100}$/);
const base = { applicationId: id, profileId: id };
const schema = z.discriminatedUnion("operation", [
  z.strictObject({ profileId: id, operation: z.literal("inboxAccess") }),
  z.strictObject({ profileId: id, operation: z.literal("inbox") }),
  z.strictObject({ ...base, ...pdfStyle.shape, operation: z.literal("pdf"), kind: z.enum(["RESUME", "COVER_LETTER"]), revision: z.iso.datetime({ offset: true }) }),
  z.strictObject({ ...base, operation: z.literal("styles") }),
  z.strictObject({ ...base, operation: z.literal("gmail") }),
  z.strictObject({ ...base, operation: z.literal("calendar") }),
]);
const headers = { "cache-control": "private, no-store" };
const error = (status: number) => new Response(null, { status, headers });

export async function POST(request: Request) {
  if (process.env.DOSSIER_MOBILE_INTERNAL !== "true") return error(404);
  const auth = await readMobileInternal(request, MOBILE_READ_PATH, error);
  if (auth instanceof Response) return auth;
  const parsed = schema.safeParse(auth.json);
  if (!parsed.success) return error(400);
  const input = parsed.data;
  if (input.operation === "inboxAccess") {
    if (process.env.DOSSIER_MOBILE_GMAIL_READ !== "true" || process.env.DOSSIER_MOBILE_INBOX_MANAGE !== "true") return error(404);
    if (auth.verified.readOnly) return error(403);
    return Response.json({ allowed: true }, { headers });
  }
  if (input.operation === "inbox") {
    if (process.env.DOSSIER_MOBILE_GMAIL_READ !== "true") return error(404);
    try {
      const rows = await prisma.emailMessage.findMany({
        where: {
          direction: "INCOMING", handledAt: null, dismissedAt: null,
          application: { is: { profileId: input.profileId, archivedAt: null, awaitingReview: false } },
        },
        select: { applicationId: true, subject: true, sentAt: true },
        orderBy: [{ sentAt: "desc" }, { id: "desc" }], take: 20,
      });
      const token = await prisma.personalToken.findFirst({
        where: { id: auth.verified.id, OR: [{ expiresAt: null }, { expiresAt: { gt: new Date() } }] },
        select: { id: true },
      });
      if (!token) return error(401);
      return Response.json({ items: rows.map((row) => ({ ...row, subject: [...row.subject].slice(0, 300).join("") })) }, { headers });
    } catch {
      return error(502);
    }
  }
  const { applicationId, profileId, operation } = input;
  const gate = operation === "styles" ? "PDF" : operation.toUpperCase();
  if (process.env[`DOSSIER_MOBILE_${gate}_READ`] !== "true") return error(404);
  const scope = { applicationId, profileId, tokenId: auth.verified.id };
  // Check again after external I/O, without keeping a transaction open across it.
  const snapshot = () => prisma.$transaction(async (tx) => {
    await authorizeAI(tx, scope, false);
    return tx.application.findUniqueOrThrow({
      where: { id: applicationId },
      select: { updatedAt: true, company: true, role: true, interviewEventId: true, interviewCalendarId: true,
        documents: { select: { id: true, kind: true, updatedAt: true } } },
    });
  });
  try {
    if (operation === "gmail") {
      const items = await prisma.$transaction(async (tx) => {
        await authorizeAI(tx, scope, false);
        return tx.emailMessage.findMany({
          where: { applicationId, dismissedAt: null },
          orderBy: [{ sentAt: "desc" }, { id: "desc" }], take: 20,
          select: { subject: true, direction: true, sentAt: true },
        });
      });
      return Response.json({ items: items.map((row) => ({ ...row, subject: row.subject.slice(0, 300) })) }, { headers });
    }
    const before = await snapshot();
    if (input.operation === "styles") {
      const themes = (await loadThemes())
        .filter(({ id, name }) => pdfThemeId.safeParse(id).success && name.trim())
        .map(({ id, name }) => ({ id, name }));
      const fonts = Object.entries(THEME_FONTS).map(([id, font]) => ({ id, name: font.label }));
      await snapshot();
      return Response.json({ themes, fonts }, { headers });
    }
    if (input.operation === "pdf") {
      const doc = before.documents.find((item) => item.kind === input.kind);
      if (!doc) return error(404);
      if (doc.updatedAt.getTime() !== Date.parse(input.revision)) return error(409);
      const settings = await loadSettings();
      const name = await loadProfileName();
      const themeRevision = async () => input.themeId
        ? (await prisma.theme.findUnique({ where: { id: input.themeId }, select: { updatedAt: true } }))?.updatedAt.getTime()
        : null;
      const selected = await themeRevision();
      if (selected === undefined) return error(404);
      const pdf = await renderPdf(tailoredPath(input.kind === "RESUME" ? "resume" : "letter", applicationId, input));
      if (selected !== await themeRevision()) return error(409);
      const after = await snapshot();
      if (after.updatedAt.getTime() !== before.updatedAt.getTime() ||
          !after.documents.some((item) => item.id === doc.id && item.kind === doc.kind && item.updatedAt.getTime() === doc.updatedAt.getTime())) return error(409);
      if (pdf.length > 16 * 1024 * 1024) return error(413);
      const response = pdfDownload(pdf, resolveFileName(settings.fileNamePattern, {
        name, company: before.company, role: before.role, doc: input.kind, date: new Date(),
      }));
      response.headers.set("cache-control", "private, no-store");
      return response;
    }
    if (!before.interviewEventId || !before.interviewCalendarId) return Response.json({ event: null }, { headers });
    if (before.interviewEventId.startsWith("pending:")) return error(409);
    const connection = await googleConnection();
    if (connection.status !== "connected" || !connection.canUseCalendar || connection.signInProblem) return error(403);
    const event = await getEvent(before.interviewCalendarId, before.interviewEventId, AbortSignal.timeout(8000));
    const after = await snapshot();
    if (after.interviewEventId !== before.interviewEventId || after.interviewCalendarId !== before.interviewCalendarId) return error(409);
    if (event && (event.id !== before.interviewEventId || event.applicationId !== applicationId)) return error(404);
    return Response.json({ event: event?.start ? { start: event.start, end: event.end, place: event.place.slice(0, 300) } : null }, { headers });
  } catch (cause) {
    return error(cause instanceof DocumentAIError ? cause.status : 502);
  }
}
