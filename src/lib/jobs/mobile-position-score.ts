import "server-only";
import { createHash } from "node:crypto";
import { z } from "zod";
import type { Prisma } from "@/generated/prisma/client";
import { usesSqlite } from "@/lib/database";
import { fitFromAnswers } from "@/lib/fit";
import { saveScore } from "@/lib/posting-scores";
import { prisma } from "@/lib/prisma";
import { loadProfile } from "@/lib/profile-data";
import { loadProfileLevels, loadProfileWorkplace } from "@/lib/profiles";
import { scoringProblem } from "@/lib/scoring";
import { loadScoringConfig, type ScoringConfig } from "@/lib/scoring/config";
import { SCORING_MODELS } from "@/lib/scoring/models";
import { holdInputs } from "./document-guard";
import { defineJob, enqueueJob } from "./runner";

const id = z.string().regex(/^[a-zA-Z0-9_-]{1,100}$/);
const scope = { positionId: id, profileId: id };
export const scoreCommand = z.discriminatedUnion("operation", [
  z.strictObject({ ...scope, operation: z.literal("scoreStatus") }),
  z.strictObject({ ...scope, operation: z.literal("score"), revision: z.iso.datetime(), idempotencyKey: z.string().regex(/^[!-~]{16,128}$/) }),
]);
const inputSchema = z.strictObject({ ...scope, tokenId: id, revision: z.iso.datetime(), snapshot: z.string(), scorer: z.string().default("AI") });
const allowed = (config: ScoringConfig) => config.scorer === "AI" || process.env.DOSSIER_MOBILE_EXTERNAL_SCORERS === "true";
const scorerName = (config: ScoringConfig) => config.scorer === "OPENROUTER" ? `OPENROUTER:${config.openrouterModel}` : config.scorer;
type Identity = { positionId: string; profileId: string; tokenId: string };
type Tx = Prisma.TransactionClient;
const digest = (value: unknown) => createHash("sha256").update(JSON.stringify(value)).digest("hex");
const slotKey = (s: Identity) => digest(["position-score", s.profileId, s.positionId]);
export class ScoreError extends Error {
  constructor(readonly status: 401 | 404 | 409) { super("Scoring unavailable."); }
}

async function authorize(tx: Tx, s: Identity) {
  await tx.$executeRaw`UPDATE "PersonalToken" SET id=id WHERE id=${s.tokenId}`;
  const token = await tx.personalToken.findUnique({ where: { id: s.tokenId } });
  if (!token || token.readOnly || (token.expiresAt && token.expiresAt <= new Date())) throw new ScoreError(401);
  await tx.$executeRaw`UPDATE "Posting" SET id=id WHERE id=${s.positionId}`;
  const posting = await tx.posting.findFirst({ where: { id: s.positionId, complete: true, removedAt: null, archivedAt: null,
    applicationId: null, dismissedAt: null, mergedIntoId: null } });
  if (!posting || !posting.description.trim() || !await tx.profile.count({ where: { id: s.profileId } })) throw new ScoreError(404);
  return posting;
}

// The same snapshot must be current at approval, delegation and final save.
async function inputs(tx: Tx, s: Identity & { revision: string }) {
  const posting = await authorize(tx, s);
  if (posting.updatedAt.getTime() !== Date.parse(s.revision)) throw new ScoreError(409);
  await holdInputs(tx, null);
  const levels = await loadProfileLevels(s.profileId, tx);
  if (!levels) throw new ScoreError(409);
  const profile = { data: await loadProfile(s.profileId, tx), levels, workplace: (await loadProfileWorkplace(s.profileId, tx)).workplace };
  const prior = await tx.postingScore.findUnique({ where: { source_externalId_profileId: {
    source: posting.source, externalId: posting.externalId, profileId: s.profileId } } });
  return { posting, profile, snapshot: digest([posting, profile, prior]) };
}

export const mobilePositionScore = defineJob({
  type: "mobile-position-score",
  input: inputSchema,
  result: z.object({ score: z.number().int().min(0).max(100) }),
  async run(s, { id: jobId, signal, completeInTransaction }) {
    const config = await loadScoringConfig();
    if (!completeInTransaction || process.env.DOSSIER_MOBILE_POSITION_SCORE !== "true" ||
        !allowed(config) || scorerName(config) !== s.scorer) throw new ScoreError(409);
    const answerPosting = await SCORING_MODELS[config.scorer].load(config, true);
    const key = slotKey(s);
    const { posting, profile } = await prisma.$transaction(async (tx) => {
      const current = await inputs(tx, s);
      if (s.snapshot !== current.snapshot || !await tx.job.count({ where: { id: jobId, status: "RUNNING" } })) throw new ScoreError(409);
      const claimed = await tx.$executeRaw`UPDATE "MobileRequest" SET operation='score:started'
        WHERE "key"=${key} AND operation='score:queued' AND "resourceId"=${jobId} AND "tokenId"=${s.tokenId}`;
      if (claimed !== 1) throw new ScoreError(409);
      return current;
    });
    signal.throwIfAborted();
    const { title, company, place, remote, salary, description } = posting;
    const answer = await answerPosting({ title, company, place, remote, salary, description }, profile, signal);
    const fit = fitFromAnswers(answer.answers);
    const result = { score: fit.score };
    await prisma.$transaction(async (tx) => {
      // A first web score can be inserted even when no score row exists to lock.
      if (!usesSqlite()) await tx.$executeRaw`LOCK TABLE "PostingScore" IN SHARE ROW EXCLUSIVE MODE NOWAIT`;
      const current = await inputs(tx, s);
      if (s.snapshot !== current.snapshot) throw new ScoreError(409);
      const saved = await tx.$executeRaw`UPDATE "MobileRequest" SET operation='score:done'
        WHERE "key"=${key} AND operation='score:started' AND "resourceId"=${jobId} AND "tokenId"=${s.tokenId}`;
      if (saved !== 1) throw new ScoreError(409);
      await saveScore(posting, fit, answer.scoredWith, s.profileId, tx);
      await completeInTransaction(tx, result);
    });
    return result;
  },
});

export async function requestScore(command: z.infer<typeof scoreCommand>, tokenId: string) {
  const s = { positionId: command.positionId, profileId: command.profileId, tokenId };
  const slot = slotKey(s);
  const config = command.operation === "score" ? await loadScoringConfig() : null;
  const configured = config && allowed(config) && !await scoringProblem(config);
  const result = await prisma.$transaction(async (tx) => {
    await authorize(tx, s);
    const lookup = async (key: string) => (await tx.$queryRaw<{ resourceId: string; operation: string; tokenId: string }[]>`
      SELECT "resourceId",operation,"tokenId" FROM "MobileRequest" WHERE "key"=${key}`)[0];
    const latest = await lookup(slot);
    const key = command.operation === "score" ? digest(["score-request", tokenId, command.idempotencyKey]) : slot;
    const receipt = await lookup(key);
    const operation = "position-score:" + digest(command);
    if (receipt) {
      if (receipt.tokenId !== tokenId) throw new ScoreError(404);
      if (command.operation === "score" && receipt.operation !== operation) throw new ScoreError(409);
      const job = await tx.job.findFirst({ where: { id: receipt.resourceId, type: mobilePositionScore.type } });
      const parsed = mobilePositionScore.result.safeParse(job?.result);
      const done = job?.status === "DONE" && parsed.success;
      return { jobId: receipt.resourceId, created: false, status: done ? "DONE" :
        job?.status === "QUEUED" || job?.status === "RUNNING" ? job.status : "UNKNOWN", score: done ? parsed.data.score : null };
    }
    if (command.operation !== "score") throw new ScoreError(404);
    if (!config || !configured || (latest && latest.operation !== "score:done")) throw new ScoreError(409);
    const { snapshot } = await inputs(tx, { ...s, revision: command.revision });
    const job = await tx.job.create({ data: { type: mobilePositionScore.type, key: "mobile-position-score:" + slot,
      input: { ...s, revision: command.revision, snapshot, scorer: scorerName(config) } } });
    if (latest) await tx.$executeRaw`DELETE FROM "MobileRequest" WHERE "key"=${slot} AND operation='score:done'`;
    await tx.$executeRaw`INSERT INTO "MobileRequest" ("key","tokenId",operation,"resourceId","createdAt")
      VALUES (${key},${tokenId},${operation},${job.id},${new Date()}),(${slot},${tokenId},'score:queued',${job.id},${new Date()})`;
    return { jobId: job.id, created: true, status: "QUEUED", score: null };
  });
  if (result.created) enqueueJob(mobilePositionScore, result.jobId);
  return { status: result.status, score: result.score, replayed: !result.created && command.operation === "score" };
}
