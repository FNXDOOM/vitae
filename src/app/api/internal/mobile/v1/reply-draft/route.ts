import { z } from "zod";
import { draftRevision, saveAnswer } from "@/lib/google/reply-draft";
import { authorizeAI, DocumentAIError } from "@/lib/jobs/document-ai-scope";
import { MOBILE_DRAFT_PATH } from "@/lib/mobile-internal-auth";
import { readMobileInternal } from "@/lib/mobile-internal-request";
import { prisma } from "@/lib/prisma";

export const runtime = "nodejs";
const headers = { "cache-control": "private, no-store" };
const error = (status: number) => new Response(null, { status, headers });
const id = z.string().regex(/^[a-zA-Z0-9_-]{1,100}$/);
const scope = { applicationId: id, profileId: id };
const schema = z.discriminatedUnion("operation", [
  z.strictObject({ ...scope, operation: z.literal("open") }),
  z.strictObject({ ...scope, operation: z.literal("save"), emailId: id,
    revision: z.string().regex(/^[a-f0-9]{64}$/), body: z.string().max(20_000).refine((value) => !value.includes("\0")) }),
]);

// Only a local Vitae draft. There is no Gmail mutation or AI dispatch here.
export async function POST(request: Request) {
  if (process.env.DOSSIER_MOBILE_INTERNAL !== "true" || process.env.DOSSIER_MOBILE_GMAIL_READ !== "true" ||
      process.env.DOSSIER_MOBILE_GMAIL_DRAFTS !== "true") return error(404);
  const auth = await readMobileInternal(request, MOBILE_DRAFT_PATH, error);
  if (auth instanceof Response) return auth;
  if (auth.verified.readOnly) return error(403);
  const parsed = schema.safeParse(auth.json);
  if (!parsed.success) return error(400);
  const input = parsed.data;
  const { applicationId, profileId } = input;
  try {
    const draft = await prisma.$transaction(async (tx) => {
      await authorizeAI(tx, { applicationId, profileId, tokenId: auth.verified.id }, true);
      const email = await tx.emailMessage.findFirst({
        where: { applicationId, direction: "INCOMING", dismissedAt: null, handledAt: null },
        orderBy: [{ sentAt: "desc" }, { id: "desc" }],
        select: { id: true, subject: true, fromAddress: true, replyDraft: true },
      });
      if (!email) {
        if (input.operation === "open") return null;
        throw new DocumentAIError(409);
      }
      if (input.operation === "save") {
        if (input.emailId !== email.id || input.revision !== draftRevision(email.replyDraft) ||
            !(await saveAnswer(tx, email.id, applicationId, email.replyDraft, input.body))) throw new DocumentAIError(409);
        email.replyDraft = input.body;
      }
      return { emailId: email.id, subject: email.subject.slice(0, 300), from: email.fromAddress.slice(0, 320),
        body: email.replyDraft, revision: draftRevision(email.replyDraft) };
    });
    return Response.json(input.operation === "save" ? { applied: true } : { draft }, { headers });
  } catch (cause) {
    return error(cause instanceof DocumentAIError ? cause.status : 500);
  }
}
