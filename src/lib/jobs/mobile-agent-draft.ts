import "server-only";
import { createHash } from "node:crypto";
import { z } from "zod";
import type { Prisma } from "@/generated/prisma/client";
import { detailsFrom, foundFromCandidate, draftJobKey } from "@/lib/agent/draft";
import { ReviewAccessError } from "@/lib/agent/review";
import { lockAgentSearches } from "@/lib/agent/searches";
import { getAiProvider } from "@/lib/ai";
import { loadTaskOptions } from "@/lib/ai/task-options";
import { extractPosting } from "@/lib/ai/tasks";
import { createApplicationFromDocuments } from "@/lib/application-create";
import { matchFromRequirements } from "@/lib/application-data";
import { breakdownOf } from "@/lib/fit";
import { usesSqlite } from "@/lib/database";
import { postingText } from "@/lib/job-search/search";
import { prisma } from "@/lib/prisma";
import { loadProfile } from "@/lib/profile-data";
import { loadProfileSettings } from "@/lib/profiles";
import { loadSettings } from "@/lib/settings-data";
import { holdInputs } from "./document-guard";
import { defineJob, enqueueJob } from "./runner";
import { writeDocumentsJob } from "./write-documents";

const id = z.string().regex(/^[a-zA-Z0-9_-]{1,100}$/);
const digest = (value: unknown) => createHash("sha256").update(JSON.stringify(value)).digest("hex");
const pending = "Mobile preparation pending";
export const prepareInput = z.strictObject({
  candidateId: id, profileId: id, revision: z.iso.datetime(), idempotencyKey: z.string().regex(/^[!-~]{16,128}$/),
});
const jobInput = z.strictObject({ candidateId: id, profileId: id, tokenId: id, snapshot: id, key: id, revision: z.iso.datetime() });
type Tx = Prisma.TransactionClient;
type Scope = Pick<z.infer<typeof jobInput>, "candidateId" | "profileId" | "tokenId">;

async function authorize(tx: Tx, scope: Scope) {
  await lockAgentSearches(tx);
  await tx.$executeRaw`UPDATE "AgentCandidate" SET id=id WHERE id=${scope.candidateId}`;
  await tx.$executeRaw`UPDATE "PersonalToken" SET id=id WHERE id=${scope.tokenId}`;
  const token = await tx.personalToken.findUnique({ where: { id: scope.tokenId } });
  if (!token || token.readOnly || (token.expiresAt && token.expiresAt <= new Date())) throw new ReviewAccessError(401);
  const candidate = await tx.agentCandidate.findFirst({ where: {
    id: scope.candidateId, complete: true, skipReason: null,
    searches: { some: { search: { is: { profileId: scope.profileId, allProfiles: false } } } },
  } });
  if (!candidate) throw new ReviewAccessError(404);
  return candidate;
}

async function capture(tx: Tx, scope: Scope) {
  const candidate = await authorize(tx, scope);
  if (candidate.status !== "DRAFTING" || candidate.error !== pending || candidate.applicationId ||
      !candidate.description.trim() || candidate.description.length > 100_000) throw new ReviewAccessError(409);
  await holdInputs(tx, null);
  if (!usesSqlite()) await tx.$executeRaw`LOCK TABLE "Setting", "PostingScore" IN SHARE MODE NOWAIT`;
  const { profileId } = scope;
  if (!await tx.profile.count({ where: { id: profileId } })) throw new ReviewAccessError(404);
  const score = await tx.postingScore.findUnique({ where: { source_externalId_profileId: {
    profileId, source: candidate.source, externalId: candidate.externalId,
  } } });
  const breakdown = breakdownOf(score?.breakdown);
  if (!score || !breakdown) throw new ReviewAccessError(409);
  const profile = await loadProfile(profileId, tx);
  const own = await loadProfileSettings(profileId, tx);
  const settings = await loadSettings(tx);
  const snapshot = digest([candidate, score, profile, own, settings.defaultTone, settings.docLanguage, settings.dateFormat,
    settings.includeRefs, settings.strict, settings.showDiff, settings.guidance, settings.creativity]);
  return { snapshot, profile, own, settings, candidate, score, match: matchFromRequirements(breakdown.requirements) };
}

export const mobileAgentDraft = defineJob({
  type: "mobile-agent-draft", input: jobInput, result: z.object({ prepared: z.literal(true) }),
  async run(s, context) {
    const complete = context.completeInTransaction;
    if (!complete || process.env.DOSSIER_MOBILE_AGENT_PREPARE !== "true") throw new ReviewAccessError(409);
    const check = async (tx: Tx) => {
      const source = await capture(tx, s);
      if (source.snapshot !== s.snapshot || !await tx.job.count({ where: { id: context.id, status: "RUNNING" } })) throw new ReviewAccessError(409);
      return source;
    };
    const advance = async (tx: Tx, from: string, to: string) => {
      const changed = await tx.$executeRaw`UPDATE "MobileRequest" SET operation=${to}
        WHERE "key"=${s.key} AND "resourceId"=${context.id} AND "tokenId"=${s.tokenId} AND operation=${from}`;
      if (changed !== 1) throw new ReviewAccessError(409);
    };
    const provider = await getAiProvider("mobile-regeneration");
    const options = await loadTaskOptions();
    const source = await prisma.$transaction(async (tx) => {
      const current = await check(tx);
      await advance(tx, "prepare:queued", "prepare:started");
      return current;
    });
    const { candidate, profile, settings, own, match, score } = source;
    const posting = postingText(foundFromCandidate(candidate));
    context.signal.throwIfAborted();
    const extraction = await extractPosting(provider, { posting }, { ...options, signal: context.signal });
    const tone = settings.defaultTone;
    const documents = await writeDocumentsJob.run({
      readJobId: context.id, posting, extracted: extraction.data, match, tone, note: "", write: "both", profileId: s.profileId,
    }, { ...context, preparedProfile: { data: profile, settings: own }, async step(name) {
      await context.step(name);
      await prisma.$transaction(check);
      context.signal.throwIfAborted();
    } });
    const result = { prepared: true as const };
    await createApplicationFromDocuments({
      reading: { posting, extracted: extraction.data, extractedWith: extraction.promptVersion, matchedWith: score.scoredWith },
      documents: writeDocumentsJob.result.parse(documents), match, details: detailsFrom(extraction.data),
      postingUrl: candidate.url, tone, note: "", profileId: s.profileId,
      claim: { kind: "agent", candidateId: candidate.id, score: score.score, mobile: {
        profile, own, settings,
        async fence(tx) { await check(tx); await advance(tx, "prepare:started", "prepare:done"); },
        async finish(tx, applicationId) {
          await complete(tx, result);
          await tx.job.update({ where: { id: context.id }, data: { applicationId } });
        },
      } },
    });
    return result;
  },
});

export async function prepareAgentDraft(input: z.infer<typeof prepareInput>, tokenId: string) {
  if (process.env.DOSSIER_MOBILE_AGENT_PREPARE !== "true") throw new ReviewAccessError(404);
  const { candidateId, profileId, revision, idempotencyKey } = input;
  const scope = { candidateId, profileId, tokenId };
  const key = digest(["agent-prepare", tokenId, idempotencyKey]);
  const result = await prisma.$transaction(async (tx) => {
    const candidate = await authorize(tx, scope);
    const [prior] = await tx.$queryRaw<{ resourceId: string }[]>`SELECT "resourceId" FROM "MobileRequest" WHERE "key"=${key} AND "tokenId"=${tokenId}`;
    if (prior) {
      const job = await tx.job.findFirst({ where: { id: prior.resourceId, type: mobileAgentDraft.type } });
      const saved = jobInput.safeParse(job?.input);
      if (!saved.success || saved.data.candidateId !== candidateId || saved.data.profileId !== profileId ||
        saved.data.revision !== revision) throw new ReviewAccessError(409);
      return { id: prior.resourceId, replayed: true };
    }
    if (candidate.status !== "SCORED" || candidate.updatedAt.getTime() !== Date.parse(revision)) throw new ReviewAccessError(409);
    await tx.agentCandidate.update({ where: { id: candidateId }, data: { status: "DRAFTING", error: pending } });
    const { snapshot } = await capture(tx, scope);
    const job = await tx.job.create({ data: { type: mobileAgentDraft.type, key: draftJobKey(candidateId),
      input: { ...scope, revision, key, snapshot } } });
    await tx.$executeRaw`INSERT INTO "MobileRequest" ("key","tokenId",operation,"resourceId","createdAt")
      VALUES (${key},${tokenId},'prepare:queued',${job.id},${new Date()})`;
    return { id: job.id, replayed: false };
  });
  if (!result.replayed) enqueueJob(mobileAgentDraft, result.id);
  return { replayed: result.replayed };
}
