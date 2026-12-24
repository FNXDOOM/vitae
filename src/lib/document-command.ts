import "server-only";

import { createHash } from "node:crypto";
import { z } from "zod";
import { Prisma } from "@/generated/prisma/client";
import { DocumentKind, VersionCause } from "@/generated/prisma/enums";
import { ActionError } from "@/lib/action";
import { trimmedSchema, unitsSchema } from "@/lib/application-data";
import { usesSqlite } from "@/lib/database";
import { copyStateOf, skillsOfIn, updateDocuments } from "@/lib/document-units";
import { copyAt, readVersionState, saveVersion, type VersionNote } from "@/lib/document-versions";
import { restoreOwnCopy } from "@/lib/frozen-copy";
import { FRAME_LABELS, isFrameUnit, withFrame } from "@/lib/letter-frame";
import { loadProfileSettings } from "@/lib/profiles";
import { sectionLayoutSchema } from "@/lib/resume-sections";
import { cleanUnitText, unitName } from "@/lib/unit-text";
import { wholeDocumentBlocked } from "@/lib/jobs/mobile-attempt";

const PART_GONE = "That part of the document no longer exists. Reload the page to see what's there now.";
const VERSION_GONE = "That version no longer exists. Open the history again to see what's there.";
const id = z.string().min(1).max(100);
const revision = z.iso.datetime({ offset: true });
const scopeSchema = z.object({
  id, tokenId: id, profileId: id, documentId: id, document: z.enum(DocumentKind),
  documentRevision: revision, applicationRevision: revision, latestVersionId: id.nullable(),
});
type Scope = z.infer<typeof scopeSchema> & { binding: { key: string; operation: string } };
const requestKey = z.string().min(16).max(128).regex(/^[\x21-\x7e]+$/);
const editSchema = z.strictObject({ unitId: z.string().min(1).max(200), text: z.string().max(10000), expected: z.string() });
const changeSchema = z.discriminatedUnion("operation", [
  editSchema.extend({ operation: z.literal("edit") }),
  z.strictObject({ operation: z.literal("restore"), versionId: id }),
]);
export const documentRequestSchema = z.strictObject({
  applicationId: id, profileId: id, documentId: id, kind: z.enum(DocumentKind),
  expectedDocumentRevision: revision, expectedApplicationRevision: revision, expectedLatestVersionId: id.nullable(),
  idempotencyKey: requestKey, change: changeSchema,
});

class AlreadyApplied extends Error {}
const digest = (value: unknown) => createHash("sha256").update(JSON.stringify(value)).digest("hex");

export class DocumentCommandError extends ActionError {
  constructor(readonly code: "conflict" | "not-found" | "unauthorized" | "invalid", message: string) {
    super(message);
  }
}

const conflict = () => new DocumentCommandError("conflict", "This document changed. Reload it and try again.");

// Lock in the same order as regeneration. Every optimistic retry must repeat
// these checks before reading units, version state or private profile data.
async function guardMobile(tx: Prisma.TransactionClient, scope: Scope) {
  await tx.$executeRaw`UPDATE "Application" SET id = id WHERE id = ${scope.id}`;
  const tokens = await tx.$queryRaw<unknown[]>`
    SELECT 1 FROM "PersonalToken" WHERE id = ${scope.tokenId} AND "readOnly" = FALSE
      AND ("expiresAt" IS NULL OR "expiresAt" > ${new Date()})
      ${usesSqlite() ? Prisma.empty : Prisma.sql`FOR SHARE`}`;
  if (!tokens.length) throw new DocumentCommandError("unauthorized", "Device authorization expired.");
  const locked = await tx.$executeRaw`UPDATE "Document" SET id = id WHERE id = ${scope.documentId} AND "applicationId" = ${scope.id}`;
  const row = locked && await tx.document.findFirst({
    where: {
      id: scope.documentId, kind: scope.document, applicationId: scope.id,
      application: { profileId: scope.profileId, archivedAt: null, awaitingReview: false },
    },
    select: {
      updatedAt: true, application: { select: { updatedAt: true } },
      versions: { orderBy: { createdAt: "desc" }, take: 2, select: { id: true, createdAt: true } },
    },
  });
  if (!row) throw new DocumentCommandError("not-found", PART_GONE);
  // A committed binding is the receipt. A failed edit, stale revision or
  // failed version save rolls its insertion back in the same transaction.
  const { key, operation } = scope.binding;
  const inserted = await tx.$executeRaw`
    INSERT INTO "MobileRequest" ("key", "tokenId", "operation", "resourceId", "createdAt")
    VALUES (${key}, ${scope.tokenId}, ${operation}, ${scope.documentId}, ${new Date()})
    ON CONFLICT ("key") DO NOTHING`;
  if (!inserted) {
    const matches = await tx.$queryRaw<unknown[]>`
      SELECT 1 FROM "MobileRequest" WHERE "key" = ${key} AND "tokenId" = ${scope.tokenId}
        AND "operation" = ${operation} AND "resourceId" = ${scope.documentId}`;
    if (!matches.length) throw conflict();
    throw new AlreadyApplied();
  }
  if (await wholeDocumentBlocked(tx, scope.id)) throw conflict();
  const [latest, previous] = row.versions;
  if (row.updatedAt.getTime() !== Date.parse(scope.documentRevision) ||
      row.application.updatedAt.getTime() !== Date.parse(scope.applicationRevision) ||
      (latest?.id ?? null) !== scope.latestVersionId ||
      (previous && previous.createdAt.getTime() === latest.createdAt.getTime())) throw conflict();
}

// Token identity comes exclusively from the verified bearer. Hash the parsed
// fields in a fixed order; receipts never store user text or raw request keys.
export async function changeMobileDocument(input: unknown, change: unknown, idempotencyKey: string) {
  const scope = scopeSchema.parse(input);
  const command = changeSchema.parse(change);
  const binding = {
    key: digest(["document-change-v1", scope.tokenId, requestKey.parse(idempotencyKey)]),
    operation: `document-change:${digest([scope, command])}`,
  };
  try {
    if (command.operation === "edit") {
      await edit(scope.id, scope.document, command, { ...scope, binding });
    } else {
      await restore(scope.id, command.versionId, "refuse", { ...scope, binding });
    }
    return { replayed: false };
  } catch (cause) {
    if (cause instanceof AlreadyApplied) return { replayed: true };
    throw cause;
  }
}

export function editWebUnit(applicationId: string, kind: DocumentKind, input: z.infer<typeof editSchema>) {
  return edit(applicationId, kind, input);
}

async function edit(applicationId: string, kind: DocumentKind, { unitId, text, expected }: z.infer<typeof editSchema>, scope?: Scope) {
  const clean = cleanUnitText(unitId, text);
  if (!clean && !(kind === DocumentKind.EMAIL && unitId === "to")) {
    throw new DocumentCommandError("invalid", "Write something first, or cancel to keep it as it was.");
  }
  let detail = "";
  await updateDocuments(applicationId, async (documents) => {
    const units = documents[kind];
    const unit = units?.find((entry) => entry.id === unitId);
    detail = `Edited the ${unitName(unit ?? { id: unitId, label: isFrameUnit(unitId) ? FRAME_LABELS[unitId] : "" })}`;
    // Only the web editor has the displayed text of an unstored legacy frame.
    if (!scope && !unit && units && kind === DocumentKind.COVER_LETTER && isFrameUnit(unitId)) {
      documents[kind] = withFrame(units, { [unitId]: clean });
      return;
    }
    if (!unit) throw new DocumentCommandError("not-found", PART_GONE);
    if (unit.text !== expected) {
      throw new DocumentCommandError("conflict", "This part changed while you were editing it. Copy your text, cancel, and edit the new version.");
    }
    unit.text = clean;
    delete unit.unverified;
  }, {
    guard: scope ? (tx) => guardMobile(tx, scope) : undefined,
    version: () => ({ cause: VersionCause.BY_HAND, detail }),
  });
  return { text: clean };
}

export function bringBack(applicationId: string, versionId: string, { same = "refuse" }: { same?: "refuse" | "skip" } = {}) {
  return restore(applicationId, versionId, same);
}

async function restore(applicationId: string, versionId: string, same: "refuse" | "skip", scope?: Scope): Promise<DocumentKind | null> {
  const alike = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);
  let note: VersionNote | null = null;
  return updateDocuments(applicationId, async (documents, tx, extras) => {
    note = null;
    // Read the target again on every retry, after visibility and revision checks.
    const version = await tx.documentVersion.findFirst({
      where: { id: versionId, document: { applicationId, ...(scope && { id: scope.documentId, kind: scope.document }) } },
      select: { units: true, state: true, createdAt: true, document: { select: { id: true, kind: true } } },
    });
    if (!version) throw new DocumentCommandError("not-found", VERSION_GONE);
    const { kind, id: documentId } = version.document;
    const units = unitsSchema.parse(version.units);
    const state = readVersionState(version.state);
    const current = documents[kind];
    if (!current) throw new DocumentCommandError("not-found", PART_GONE);
    const application = await tx.application.findUniqueOrThrow({ where: { id: applicationId }, select: { frozen: true, sections: true, profileId: true } });
    const leftOutNow = extras.trimmed[kind] ?? null;
    // Old versions carry no trimming state. Remove only cuts whose content is back.
    const saved = state?.trimmed !== undefined ? trimmedSchema.safeParse(state.trimmed ?? []) : null;
    const leftOut = saved?.success ? saved.data : (leftOutNow ?? []).filter((cut) =>
      cut.kind === "unit" ? !units.some((unit) => unit.id === cut.unit.id) : !cut.lines.every((line) => units.find((unit) => unit.id === cut.unitId)?.text.includes(line)),
    );
    const versions = kind === DocumentKind.RESUME ? await tx.documentVersion.findMany({
      where: { documentId }, orderBy: { createdAt: "asc" }, select: { id: true, state: true, createdAt: true },
    }) : [];
    if (scope && versions.some((v, i) => i > 0 && v.createdAt.getTime() === versions[i - 1].createdAt.getTime())) throw conflict();
    const copy = copyAt(versions, versionId);
    const skills = kind === DocumentKind.RESUME ? state?.skillsOf : undefined;
    const [copyNow, skillsNow] = [copyStateOf(application.frozen), skillsOfIn(application.sections)];
    if (alike(current, units) && alike(leftOutNow ?? [], leftOut) && (copy === undefined || alike(copyNow, copy)) && (skills === undefined || alike(skillsNow, skills))) {
      if (same === "skip") return null;
      throw new DocumentCommandError("conflict", "That's the version you have now.");
    }
    const newest = await tx.documentVersion.findFirst({ where: { documentId }, orderBy: { createdAt: "desc" }, select: { units: true, state: true } });
    const newestState = readVersionState(newest?.state);
    // A legacy version without explicit selections cannot undo a change to
    // them. Preserve the current state even when the unit text is identical.
    const needsSkills = skills !== undefined && !alike(skills, skillsNow) && !alike(newestState?.skillsOf, skillsNow);
    const needsTrimmed = newestState?.trimmed === undefined
      ? !alike(leftOut, leftOutNow ?? [])
      : !alike(newestState.trimmed ?? [], leftOutNow ?? []);
    if (!newest || !alike(unitsSchema.parse(newest.units), current) || needsTrimmed || needsSkills) {
      await saveVersion(tx, documentId, current, { cause: VersionCause.BEFORE_RESTORE }, { trimmed: leftOutNow, ...(kind === DocumentKind.RESUME ? { skillsOf: skillsNow } : {}) });
    }
    documents[kind] = units;
    extras.trimmed[kind] = leftOut.length > 0 ? leftOut : null;
    if (copy && !alike(copyNow, copy)) await restoreOwnCopy(applicationId, copy, tx);
    if (skills !== undefined && !alike(skillsNow, skills)) {
      const own = sectionLayoutSchema.safeParse(application.sections).data;
      const layout = own ?? (await loadProfileSettings(application.profileId, tx)).resumeSections;
      const rest = Object.fromEntries(Object.entries(layout).filter(([key]) => key !== "skillsOf"));
      if (own || skills) await tx.application.update({ where: { id: applicationId }, data: { sections: { ...rest, ...(skills ? { skillsOf: skills } : {}) } } });
    }
    note = { cause: VersionCause.RESTORED, detail: version.createdAt.toISOString(), of: kind };
    return kind;
  }, { guard: scope ? (tx) => guardMobile(tx, scope) : undefined, version: () => note });
}
