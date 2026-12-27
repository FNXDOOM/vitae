import { writeFile } from "node:fs/promises";
import { join } from "node:path";
import { expect, it, vi } from "vitest";

// The companion Go test owns the seed, temporary downloads directory and cleanup.
const url = process.env.VITAE_RECEIPT_TEST_DB;
it.skipIf(!url)("limits each sweep and preserves active and uncertain receipts", async () => {
  const dataDir = process.env.DOSSIER_DATA_DIR;
  expect(dataDir).toBeTruthy();
  vi.doMock("@/lib/env", () => ({ env: { DOSSIER_DATA_DIR: dataDir } }));
  vi.stubEnv("DATABASE_URL", url!);
  const { createPrismaClient } = await import("@/lib/database");
  const db = createPrismaClient(url!);
  vi.doMock("@/lib/prisma", () => ({ prisma: db }));
  try {
    const { sweepFinishedJobs } = await import("@/lib/jobs/retention");
    const verify = async (remaining: number) => {
      const rows = await db.$queryRaw<{ key: string; tokenId: string; operation: string }[]>`
        SELECT "key","tokenId",operation FROM "MobileRequest"`;
      const scores = rows.filter((row) => row.key.startsWith("sweep-"));
      expect(rows).toHaveLength(2002 + remaining);
      expect(rows.some((row) => row.key === "browser-retry" && row.tokenId === "web_active")).toBe(true);
      expect(rows.filter((row) => row.operation.startsWith("workspace.facts:"))).toHaveLength(1);
      expect(scores).toHaveLength(2000 + remaining);
      expect(scores.filter((row) => row.tokenId !== "revoked")).toHaveLength(1000);
      expect(scores.filter((row) => row.operation === "score:started")).toHaveLength(1000);
    };
    await verify(1001);
    const times = [];
    for (const remaining of [501, 1, 0, 0]) {
      const start = performance.now();
      await sweepFinishedJobs(new Date(), 24);
      times.push(performance.now() - start);
      await verify(remaining);
    }
    await writeFile(join(dataDir!, "receipt-sweep.json"), JSON.stringify(times), { flag: "wx" });
  } finally {
    await db.$disconnect();
  }
});
