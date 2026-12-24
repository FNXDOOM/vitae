import "server-only";

import type { Prisma } from "@/generated/prisma/client";
import { ActionError } from "@/lib/action";
import { prisma } from "@/lib/prisma";
import { enqueueJob, type JobDefinition } from "./runner";
import { wholeDocumentBlocked } from "./mobile-attempt";

type Source = { profileId: string | null; updatedAt: Date };

/** Serialize web starts for one application. Only dispatch a newly committed job. */
export async function queueDocumentJob<I, R>(
  definition: JobDefinition<I, R>,
  applicationId: string,
  key: string,
  expected: Source,
  busy: string | null,
  prepare: (tx: Prisma.TransactionClient) => Promise<NoInfer<I>>,
) {
  const result = await prisma.$transaction(async (tx) => {
    await tx.$executeRaw`UPDATE "Application" SET id = id WHERE id = ${applicationId}`;
    const current = await tx.application.findUnique({
      where: { id: applicationId }, select: { profileId: true, updatedAt: true },
    });
    if (!current) throw new ActionError("That application no longer exists.");
    if (current.profileId !== expected.profileId || current.updatedAt.getTime() !== expected.updatedAt.getTime()) {
      throw new ActionError("This application changed. Reload it before starting again.");
    }
    if (await wholeDocumentBlocked(tx, applicationId)) throw new ActionError("Check the mobile AI request before starting again.");
    const active = await tx.job.findFirst({
      where: { key, status: { in: ["QUEUED", "RUNNING"] } },
      orderBy: { createdAt: "asc" }, select: { id: true },
    });
    if (active) {
      if (busy) throw new ActionError(busy);
      return { id: active.id, created: false };
    }
    const input = definition.input.parse(await prepare(tx)) as Prisma.InputJsonValue;
    const job = await tx.job.create({
      data: { applicationId, key, type: definition.type, input }, select: { id: true },
    });
    return { id: job.id, created: true };
  });
  if (result.created) enqueueJob(definition, result.id);
  return result.id;
}
