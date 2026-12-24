import { z } from "zod";
import { ActionError } from "@/lib/action";
import { decidePreparedDraft, ReviewAccessError } from "@/lib/agent/review";
import { MOBILE_REVIEW_PATH } from "@/lib/mobile-internal-auth";
import { readMobileInternal } from "@/lib/mobile-internal-request";
import { prepareAgentDraft, prepareInput } from "@/lib/jobs/mobile-agent-draft";

export const runtime = "nodejs";
const id = z.string().regex(/^[a-zA-Z0-9_-]{1,100}$/);
const schema = z.strictObject({
  candidateId: id, applicationId: id, profileId: id, decision: z.enum(["approve", "dismiss"]),
  revision: z.iso.datetime(), applicationRevision: z.iso.datetime(), idempotencyKey: z.string().regex(/^[!-~]{16,128}$/),
});
const error = (status: number) => new Response(null, { status, headers: { "cache-control": "no-store" } });

export async function POST(request: Request) {
  if (process.env.DOSSIER_MOBILE_INTERNAL !== "true" || process.env.DOSSIER_MOBILE_AGENT_REVIEW !== "true") return error(404);
  const auth = await readMobileInternal(request, MOBILE_REVIEW_PATH, error);
  if (auth instanceof Response) return auth;
  if (auth.verified.readOnly) return error(401);
  try {
    const preparation = prepareInput.safeParse(auth.json);
    const parsed = schema.safeParse(auth.json);
    if (!preparation.success && !parsed.success) return error(400);
    const result = preparation.success ? await prepareAgentDraft(preparation.data, auth.verified.id)
      : await decidePreparedDraft(parsed.data!.candidateId, parsed.data!.decision, { ...parsed.data!, tokenId: auth.verified.id });
    const headers = new Headers({ "cache-control": "no-store" });
    if (result.replayed) headers.set("idempotency-replayed", "true");
    return Response.json({ applied: true }, { headers });
  } catch (cause) {
    return error(cause instanceof ReviewAccessError ? cause.status : cause instanceof ActionError ? 409 : 500);
  }
}
