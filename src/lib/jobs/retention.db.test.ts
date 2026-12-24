import { mkdir, mkdtemp, readdir, utimes, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";

import { afterAll, beforeEach, describe, expect, it, vi } from "vitest";

import { saveSettings } from "@/lib/settings-data";
import { createTestClient, resetDatabase } from "@/test/db";
import { installAttempts } from "@/test/mobile-attempts";

import { OUTCOME_UNKNOWN } from "./mobile-attempt";
import { sweepFinishedJobs } from "./retention";

const db = vi.hoisted(() => ({ client: undefined as ReturnType<typeof createTestClient> | undefined }));
vi.mock("@/lib/prisma", async () => {
  const { createTestClient } = await import("@/test/db");
  db.client = createTestClient();
  return { prisma: db.client };
});
const dataDir = vi.hoisted(() => ({ path: "" }));
vi.mock("@/lib/env", () => ({ env: { get DOSSIER_DATA_DIR() { return dataDir.path; }, DOSSIER_SECRET: "s".repeat(32) } }));

const prisma = () => db.client!;
const now = new Date("2026-10-18T12:00:00Z");
const hoursAgo = (hours: number) => new Date(now.getTime() - hours * 60 * 60 * 1000);
const left = async () => (await prisma().job.findMany({ select: { id: true }, orderBy: { id: "asc" } })).map((job) => job.id);

beforeEach(async () => {
  dataDir.path = await mkdtemp(path.join(tmpdir(), "dossier-sweep-"));
  await resetDatabase(prisma());
  await prisma().job.createMany({
    data: [
      { id: "import-old", type: "import-profile", status: "DONE", finishedAt: hoursAgo(25), input: { resume: "Jane Doe, jane@example.com" } },
      { id: "read-old", type: "read-posting", status: "FAILED", finishedAt: hoursAgo(30), input: { posting: "…" } },
      { id: "write-recent", type: "write-documents", status: "DONE", finishedAt: hoursAgo(2), input: { posting: "…" } },
      { id: "queued", type: "refine", status: "QUEUED", input: {} },
      { id: "running", type: "refine", status: "RUNNING", startedAt: hoursAgo(48), input: {} },
    ],
  });
});
afterAll(() => prisma().$disconnect());

describe("sweepFinishedJobs", () => {
  it("removes orphaned search and completed AI keys while protecting unresolved reservations", async () => {
    await prisma().$executeRawUnsafe(`CREATE TABLE IF NOT EXISTS "MobileRequest" ("key" TEXT PRIMARY KEY,"tokenId" TEXT NOT NULL,operation TEXT NOT NULL,"resourceId" TEXT NOT NULL,"createdAt" TIMESTAMP NOT NULL)`);
    const live = await prisma().personalToken.create({ data: { name: "Test", hash: "test", passwordFingerprint: "test" } });
    for (const operation of ["portal-search:a", "position-score:a", "prepare:done", "score:done", "prepare:started", "score:queued", "score:started", "prepare:queued"]) {
      for (const [token, job] of [["revoked", "missing"], [live.id, "missing"], ["revoked", "running"]]) {
        const key = `sweep:${operation}:${token}:${job}`;
        await prisma().$executeRaw`INSERT INTO "MobileRequest" ("key","tokenId",operation,"resourceId","createdAt")
          VALUES (${key},${token},${operation},${job},${now})`;
      }
    }
    await sweepFinishedJobs(now, 24);
    const rows = await prisma().$queryRaw<{operation:string; tokenId:string; resourceId:string}[]>`
      SELECT operation,"tokenId","resourceId" FROM "MobileRequest" WHERE "key" LIKE 'sweep:%'`;
    expect(rows).toHaveLength(20);
    expect(rows.filter(r => r.tokenId === "revoked" && r.resourceId === "missing").map(r => r.operation).sort())
      .toEqual(["prepare:queued", "prepare:started", "score:queued", "score:started"]);
    await prisma().$executeRaw`DELETE FROM "MobileRequest" WHERE "key" LIKE 'sweep:%'`;
  });
  it("keeps a legacy unknown outcome after removing its job and input", async () => {
    await installAttempts(prisma());
    try {
      await prisma().application.create({ data: { id: "old-app" } });
      await prisma().job.create({ data: {
        id: "old-mobile", type: "regenerate-unit", applicationId: "old-app",
        status: "FAILED", error: OUTCOME_UNKNOWN, finishedAt: hoursAgo(30),
        input: { applicationId: "old-app", document: "RESUME", unitId: "summary", mobileScope: {} },
      } });
      expect(await sweepFinishedJobs(now, 24)).toBe(3);
      expect(await prisma().$queryRaw`SELECT "jobId","phase","unitId" FROM "MobileRegenerationAttempt"`)
        .toEqual([{ jobId: "old-mobile", phase: "LEGACY_UNKNOWN", unitId: "summary" }]);
    } finally {
      await prisma().$executeRawUnsafe(`DROP TABLE IF EXISTS "MobileRegenerationAttempt"`);
    }
  });

  it("deletes finished jobs older than the setting, 24 hours by default, and leaves unfinished ones", async () => {
    expect(await sweepFinishedJobs(now)).toBe(2);
    expect(await left()).toEqual(["queued", "running", "write-recent"]);
  });

  it("keeps them as long as the setting says", async () => {
    await saveSettings({ jobRetentionHours: 1 });
    expect(await sweepFinishedJobs(now)).toBe(3);
    expect(await left()).toEqual(["queued", "running"]);

    await prisma().job.create({ data: { id: "week", type: "read-posting", status: "DONE", finishedAt: hoursAgo(100), input: {} } });
    await saveSettings({ jobRetentionHours: 24 * 7 });
    expect(await sweepFinishedJobs(now)).toBe(0);
  });

  it("goes by the last change for a finished job without an end time", async () => {
    await prisma().job.create({ data: { id: "no-end", type: "read-posting", status: "DONE", input: {} } });
    await prisma().$executeRaw`UPDATE "Job" SET "updatedAt" = ${hoursAgo(25)} WHERE id = 'no-end'`;
    await sweepFinishedJobs(now);
    expect(await left()).not.toContain("no-end");
  });

  it("removes zips nobody downloaded", async () => {
    const downloads = path.join(dataDir.path, "downloads");
    await mkdir(downloads, { recursive: true });
    await writeFile(path.join(downloads, "old.zip"), "zip");
    await writeFile(path.join(downloads, "new.zip"), "zip");
    await utimes(path.join(downloads, "old.zip"), hoursAgo(2), hoursAgo(2));
    await utimes(path.join(downloads, "new.zip"), now, now);
    await sweepFinishedJobs(now);
    expect(await readdir(downloads)).toEqual(["new.zip"]);
  });
});
