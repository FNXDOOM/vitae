import "server-only";

import { JobStatus } from "@/generated/prisma/enums";
import type { Prisma } from "@/generated/prisma/client";
import { usesSqlite } from "@/lib/database";
import { logServerError } from "@/lib/log";
import { prisma } from "@/lib/prisma";
import { loadSettings } from "@/lib/settings-data";

import { preserveUnknownOutcomes } from "./mobile-attempt";
import { removeOldZips } from "./zip-pdfs";

// A finished job is only needed for a while: for a reload to find it again,
// for Undo on its toast, for a resume reading or a New application draft
// still waiting to be used. What it holds (a posting, a resume's text,
// drafts) is either in an application by then or was never used, so it's
// deleted once it's older than "Keep task data for" in Settings → Data and backups.
// A plain timer in this process, like the nightly backups.

const HOUR_MS = 60 * 60 * 1000;
/** How often the sweep runs. */
const EVERY_MS = 15 * 60 * 1000;

// A swept job still needs its key to reject a replay as expired. Only a
// deleted token loses that protection; an expiry date alone can change.
async function sweepRevokedMobileKeys(tx: Prisma.TransactionClient) {
  const installed = usesSqlite()
    ? await tx.$queryRaw<unknown[]>`SELECT 1 FROM sqlite_master WHERE type='table' AND name='MobileRequest'`
    : await tx.$queryRaw<unknown[]>`SELECT 1 WHERE to_regclass('"MobileRequest"') IS NOT NULL`;
  if (!installed.length) return;

  // Go owns web_ sessions and their receipts. A browser session never
  // appears in PersonalToken, even when it is still active.
  await tx.$executeRaw`
    DELETE FROM "MobileRequest" WHERE "key" IN (
      SELECT r."key" FROM "MobileRequest" r
      WHERE r."tokenId" NOT IN (SELECT id FROM "PersonalToken")
        AND substr(r."tokenId", 1, 4) <> 'web_'
        AND (substr(r."operation", 1, length('document-change:')) = 'document-change:'
          OR ((substr(r."operation", 1, length('regenerate-unit:')) = 'regenerate-unit:'
            OR substr(r."operation", 1, length('document-ai:')) = 'document-ai:'
            OR substr(r."operation", 1, length('portal-search:')) = 'portal-search:'
            OR substr(r."operation", 1, length('position-score:')) = 'position-score:'
            OR r."operation" IN ('score:done', 'prepare:done'))
            AND NOT EXISTS (SELECT 1 FROM "Job" j WHERE j.id = r."resourceId")))
      LIMIT 500
    )`;
}

/** Deletes finished jobs older than the retention, zips nobody downloaded and expired postings pasted for Claude (#221); returns how many jobs went. */
export async function sweepFinishedJobs(now = new Date(), hours?: number): Promise<number> {
  const keep = hours ?? (await loadSettings()).jobRetentionHours;
  const cutoff = new Date(now.getTime() - keep * HOUR_MS);
  const expired = {
    status: { in: [JobStatus.DONE, JobStatus.FAILED] },
    OR: [{ finishedAt: { lt: cutoff } }, { finishedAt: null, updatedAt: { lt: cutoff } }],
  };
  const { count } = await prisma.$transaction(async (tx) => {
    await preserveUnknownOutcomes(tx, expired);
    const deleted = await tx.job.deleteMany({ where: expired });
    await sweepRevokedMobileKeys(tx);
    return deleted;
  });
  await removeOldZips(now.getTime());
  await prisma.claudePaste.deleteMany({ where: { expiresAt: { lte: now } } });
  return count;
}

const globalForSweep = globalThis as unknown as { jobSweepTimer?: ReturnType<typeof setInterval> };

/** Sweeps now and every 15 minutes, once per process (dev reloads keep the timer they have). */
export function startJobSweep(): void {
  if (globalForSweep.jobSweepTimer) return;
  const sweep = () => void sweepFinishedJobs().catch((error: unknown) => logServerError("job sweep", error));
  globalForSweep.jobSweepTimer = setInterval(sweep, EVERY_MS);
  // Don't keep the process alive just for this.
  globalForSweep.jobSweepTimer.unref?.();
  sweep();
}
