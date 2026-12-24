import "server-only";

import { z } from "zod";
import type { Prisma } from "@/generated/prisma/client";
import { AiError } from "@/lib/ai/errors";
import { usesSqlite } from "@/lib/database";
import { profileOfApplication, readFrozenCopy } from "@/lib/frozen-copy";
import { loadFactTexts } from "@/lib/profile-data";

// Optional on disk for jobs queued before the revision checks were added.
export const applicationSource = z.object({
  profileId: z.string().nullable(),
  revision: z.iso.datetime(),
});

type ApplicationSource = { profileId: string | null; updatedAt: Date };

export function sourceOf(application: ApplicationSource) {
  return { profileId: application.profileId, revision: application.updatedAt.toISOString() };
}

export function checkSource(application: ApplicationSource, expected?: z.infer<typeof applicationSource>) {
  if (expected && (application.profileId !== expected.profileId || application.updatedAt.toISOString() !== expected.revision)) {
    throw AiError.of("stale");
  }
}

// Row locks miss newly inserted facts and profile entries. Protect the tables
// read by loadProfile only for the final save. Never wait behind an editor
// that may itself need the application lock. SQLite already holds a write lock.
export async function holdInputs(tx: Prisma.TransactionClient, frozen: unknown) {
  if (usesSqlite()) return;
  try {
    await tx.$executeRaw`LOCK TABLE "Profile", "Fact" IN SHARE MODE NOWAIT`;
    if (!readFrozenCopy(frozen)) {
      await tx.$executeRaw`LOCK TABLE "ProfileField", "Skill", "Language", "Experience", "ExperienceSkill",
        "Project", "ProjectSkill", "Education", "Certification", "Publication", "Reference",
        "CustomSection", "CustomItem" IN SHARE MODE NOWAIT`;
    }
  } catch (error) {
    const meta = (error instanceof Error && "meta" in error ? error.meta : null) as {
      driverAdapterError?: { cause?: { originalCode?: string } };
    } | null;
    if (meta?.driverAdapterError?.cause?.originalCode === "55P03") throw AiError.of("stale");
    throw error;
  }
}

// Hold the application through the document, history and chat writes. No
// transaction is held while waiting for the model. Retry only the local save.
export async function lockSource(
  tx: Prisma.TransactionClient,
  application: ApplicationSource & { id: string; tone: string; language: string | null; frozen: unknown },
  signal: AbortSignal,
  profile: Awaited<ReturnType<typeof profileOfApplication>>,
  facts: string[],
) {
  signal.throwIfAborted();
  const id = application.id;
  await tx.$executeRaw`UPDATE "Application" SET id = id WHERE id = ${id}`;
  const current = await tx.application.findUnique({
    where: { id },
    select: { updatedAt: true, profileId: true, tone: true, language: true },
  });
  signal.throwIfAborted();
  if (!current || current.tone !== application.tone || current.language !== application.language) throw AiError.of("stale");
  checkSource(current, sourceOf(application));
  await holdInputs(tx, application.frozen);
  // These rows have no shared application revision. Compare effective text
  // in memory only; the live photo is never part of either prompt.
  const latest = await profileOfApplication(application.frozen, current.profileId, tx);
  const latestFacts = await loadFactTexts(id, tx);
  signal.throwIfAborted();
  if (JSON.stringify({ ...profile, photo: undefined }) !== JSON.stringify({ ...latest, photo: undefined }) ||
      JSON.stringify(facts) !== JSON.stringify(latestFacts)) throw AiError.of("stale");
}
