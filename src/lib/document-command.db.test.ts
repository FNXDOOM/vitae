import { afterAll, beforeEach, expect, it, vi } from "vitest";
import { resetDatabase, TEST_PROFILE_ID, testsUseSqlite } from "@/test/db";
import { changeMobileDocument as submit } from "./document-command";

let sequence = 0;
const changeMobileDocument = (input: unknown, change: unknown) => submit(input, change, `document-command-${++sequence}`);

vi.mock("@/lib/prisma", async () => ({ prisma: (await import("@/test/db")).createTestClient() }));
const { prisma } = await import("@/lib/prisma");
const original = [{ id: "experience:one", label: "Engineer", text: "Before", unverified: ["Before"] }];
const scope = async () => {
  const doc = await prisma.document.findUniqueOrThrow({
    where: { id: "resume" }, include: { application: true, versions: { orderBy: { createdAt: "desc" }, take: 1 } },
  });
  return {
    id: "app", profileId: TEST_PROFILE_ID, tokenId: "phone", document: "RESUME" as const,
    documentId: doc.id, documentRevision: doc.updatedAt.toISOString(),
    applicationRevision: doc.application.updatedAt.toISOString(), latestVersionId: doc.versions[0]?.id ?? null,
  };
};
const edit = { operation: "edit", unitId: "experience:one", expected: "Before", text: " • One\n\n2) Two " } as const;
const read = () => prisma.document.findUniqueOrThrow({
  where: { id: "resume" }, include: { versions: { orderBy: { createdAt: "asc" } } },
});

beforeEach(async () => {
  await resetDatabase(prisma);
  const timestamp = testsUseSqlite() ? "DATETIME" : "TIMESTAMP(3)";
  await prisma.$executeRawUnsafe(`CREATE TABLE IF NOT EXISTS "MobileRequest" (
    "key" TEXT PRIMARY KEY, "tokenId" TEXT NOT NULL, "operation" TEXT NOT NULL,
    "resourceId" TEXT NOT NULL, "createdAt" ${timestamp} NOT NULL
  )`);
  await prisma.personalToken.create({ data: { id: "phone", name: "Test", hash: "test", passwordFingerprint: "test" } });
  await prisma.application.create({ data: {
    id: "app", profileId: TEST_PROFILE_ID,
    documents: { create: [{ id: "resume", kind: "RESUME", units: original, updatedAt: new Date(Date.now() + 60000) }] },
  } });
});
afterAll(async () => {
  await prisma.$executeRawUnsafe(`DROP TABLE IF EXISTS "MobileRequest"`);
  await prisma.$disconnect();
});

it("allows only one writer from the same revision", async () => {
  const start = await scope();
  const results = await Promise.allSettled(["Left", "Right"].map((text) => changeMobileDocument(start, { ...edit, text })));
  expect(results.filter((result) => result.status === "fulfilled")).toHaveLength(1);
  expect(results.find((result) => result.status === "rejected")?.reason).toMatchObject({ code: "conflict" });
  expect((await read()).versions).toHaveLength(2);
});

it("retains the current skill choices when restoring only resume metadata", async () => {
  const skillsOf = { "experience:one": ["go"] };
  await prisma.application.update({ where: { id: "app" }, data: { sections: { order: ["skills"], skillsOf } } });
  const old = await prisma.documentVersion.create({ data: {
    documentId: "resume", units: original, cause: "BY_HAND", state: { trimmed: null, skillsOf: null },
  } });
  const start = await scope();
  await changeMobileDocument(start, { operation: "restore", versionId: old.id });
  const doc = await read();
  expect(doc.updatedAt.getTime()).toBeGreaterThan(Date.parse(start.documentRevision));
  expect(doc.versions.map((v) => v.cause)).toEqual(["BY_HAND", "BEFORE_RESTORE", "RESTORED"]);
  expect(doc.versions[1].state).toMatchObject({ skillsOf });
  await changeMobileDocument(await scope(), { operation: "restore", versionId: doc.versions[1].id });
  expect((await prisma.application.findUniqueOrThrow({ where: { id: "app" } })).sections).toMatchObject({ skillsOf });
});

it("rolls back the before-restore version when the saved profile cannot be restored", async () => {
  const target = await prisma.documentVersion.create({ data: {
    documentId: "resume", units: [], cause: "BY_HAND", state: { copy: { own: true, profile: false } },
  } });
  const before = await read();
  await expect(changeMobileDocument(await scope(), { operation: "restore", versionId: target.id })).rejects.toThrow();
  expect(await read()).toEqual(before);
});

it("refuses a version from another document and ambiguous resume history", async () => {
  const createdAt = new Date(1000);
  await prisma.document.create({ data: { id: "letter", applicationId: "app", kind: "COVER_LETTER", units: [] } });
  const other = await prisma.documentVersion.create({ data: { documentId: "letter", units: [], cause: "WRITTEN" } });
  await expect(changeMobileDocument(await scope(), { operation: "restore", versionId: other.id })).rejects.toMatchObject({ code: "not-found" });
  for (const id of ["first", "second"]) {
    await prisma.documentVersion.create({ data: { id, documentId: "resume", createdAt, units: [], cause: "WRITTEN" } });
  }
  await expect(changeMobileDocument(await scope(), { operation: "restore", versionId: "first" })).rejects.toMatchObject({ code: "conflict" });
  expect((await read()).units).toEqual(original);
});

it("edits once and restores the baseline, retaining both revisions", async () => {
  const start = await scope();
  await changeMobileDocument(start, edit);
  const changed = await read();
  expect(changed.updatedAt.getTime()).toBeGreaterThan(Date.parse(start.documentRevision));
  expect(changed.units).toEqual([{ id: "experience:one", label: "Engineer", text: "One\nTwo" }]);
  expect(changed.versions.map((v) => v.cause)).toEqual(["BY_HAND", "BY_HAND"]);
  expect(changed.versions[0].units).toEqual(original);
  const restore = { operation: "restore", versionId: changed.versions[0].id } as const;
  await expect(changeMobileDocument(start, restore)).rejects.toMatchObject({ code: "conflict" });
  const current = await scope();
  await changeMobileDocument(current, restore);
  const restored = await read();
  expect(restored.units).toEqual(original);
  expect(restored.versions.map((v) => v.cause)).toEqual(["BY_HAND", "BY_HAND", "RESTORED"]);
  await expect(changeMobileDocument(current, restore)).rejects.toMatchObject({ code: "conflict" });
  expect(await read()).toEqual(restored);
});

it("rejects mismatched identities, revisions, history and stale text without saving", async () => {
  const start = await scope();
  const before = await read();
  for (const mismatch of [
    { profileId: "other" }, { documentId: "other" }, { document: "COVER_LETTER" },
    { applicationRevision: new Date(0).toISOString() }, { documentRevision: new Date(0).toISOString() },
    { latestVersionId: "old" },
  ]) await expect(changeMobileDocument({ ...start, ...mismatch }, edit)).rejects.toThrow();
  await expect(changeMobileDocument(start, { ...edit, expected: "changed" })).rejects.toThrow();
  await expect(changeMobileDocument(start, { ...edit, text: "  " })).rejects.toThrow();
  await expect(changeMobileDocument(start, { operation: "restore", versionId: "missing" })).rejects.toThrow();
  expect(await read()).toEqual(before);
});

it("checks visibility and authorization inside the transaction", async () => {
  const before = await read();
  for (const data of [{ archivedAt: new Date() }, { archivedAt: null, awaitingReview: true }]) {
    await prisma.application.update({ where: { id: "app" }, data });
    await expect(changeMobileDocument(await scope(), edit)).rejects.toMatchObject({ code: "not-found" });
  }
  await prisma.application.update({ where: { id: "app" }, data: { awaitingReview: false } });
  for (const data of [{ readOnly: true }, { readOnly: false, expiresAt: new Date(0) }]) {
    await prisma.personalToken.update({ where: { id: "phone" }, data });
    await expect(changeMobileDocument(await scope(), edit)).rejects.toMatchObject({ code: "unauthorized" });
  }
  await prisma.personalToken.deleteMany();
  await expect(changeMobileDocument(await scope(), edit)).rejects.toMatchObject({ code: "unauthorized" });
  expect(await read()).toEqual(before);
});
