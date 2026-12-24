import "server-only";
import { createHash } from "node:crypto";
import { z } from "zod";
import { EMPTY_QUERY } from "./job-search/search";
import { portalSearchJob, searchJobKey } from "./jobs/portal-search";
import { enqueueJob } from "./jobs/runner";
import { planSearch } from "./posting-searches";
import { prisma } from "./prisma";

const scope = {
  profileId: z.string().regex(/^[a-zA-Z0-9_-]{1,100}$/),
  idempotencyKey: z.string().regex(/^[!-~]{16,128}$/),
};
export const searchCommand = z.discriminatedUnion("operation", [
  z.strictObject({ ...scope, operation: z.literal("status") }),
  z.strictObject({ ...scope, operation: z.literal("start"), keywords: z.string().trim().min(1).max(200),
    place: z.string().trim().max(200), country: z.string().regex(/^[a-z]{2}$/), remoteOnly: z.boolean() }),
]);
export class SearchAccessError extends Error {
  constructor(readonly status: 401 | 404 | 409) { super("Search unavailable."); }
}
const hash = (value: unknown) => createHash("sha256").update(JSON.stringify(value)).digest("hex");

export async function mobileSearch(input: z.infer<typeof searchCommand>, tokenId: string) {
  const { profileId, idempotencyKey } = input;
  const key = hash(["portal-search", tokenId, profileId, idempotencyKey]);
  const query = input.operation === "start" ? { ...EMPTY_QUERY, keywords: input.keywords, place: input.place,
    country: input.country, remoteOnly: input.remoteOnly } : null;
  const plan = query ? await planSearch(query) : null;
  const operation = "portal-search:" + hash(query);
  const result = await prisma.$transaction(async (tx) => {
    // Also serialize simultaneous taps on this pairing. No portal I/O inside.
    await tx.$executeRaw`UPDATE "PersonalToken" SET id=id WHERE id=${tokenId}`;
    const token = await tx.personalToken.findUnique({ where: { id: tokenId } });
    if (!token || token.readOnly || (token.expiresAt && token.expiresAt <= new Date())) throw new SearchAccessError(401);
    if (!await tx.profile.count({ where: { id: profileId } })) throw new SearchAccessError(404);
    const [bound] = await tx.$queryRaw<{ resourceId: string; operation: string }[]>`
      SELECT "resourceId",operation FROM "MobileRequest" WHERE "key"=${key} AND "tokenId"=${tokenId}`;
    if (bound) {
      if (query && operation !== bound.operation) throw new SearchAccessError(409);
      const job = await tx.job.findFirst({ where: { id: bound.resourceId, type: portalSearchJob.type } });
      if (!job) throw new SearchAccessError(404);
      const parsed = portalSearchJob.result.safeParse(job.result);
      return { jobId: job.id, status: job.status, found: parsed.success ? parsed.data.found : 0, created: false };
    }
    if (!query) throw new SearchAccessError(404);
    if (!plan?.ok) throw new SearchAccessError(409);
    const search = await tx.postingSearch.create({ data: { query, portals: plan.portals, found: 0 } });
    const job = await tx.job.create({ data: { type: portalSearchJob.type, key: searchJobKey(search.id),
      input: portalSearchJob.input.parse({ searchId: search.id, portals: plan.asked, more: false }) } });
    await tx.$executeRaw`INSERT INTO "MobileRequest" ("key","tokenId",operation,"resourceId","createdAt")
      VALUES (${key},${tokenId},${operation},${job.id},${new Date()})`;
    return { jobId: job.id, status: job.status, found: 0, created: true };
  });
  if (result.created) enqueueJob(portalSearchJob, result.jobId);
  return { status: result.status, found: result.found, replayed: !result.created && input.operation === "start" };
}
