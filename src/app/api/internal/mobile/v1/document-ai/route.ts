import { aiRequest, documentAI } from "@/lib/jobs/document-ai-command";
import { DocumentAIError } from "@/lib/jobs/document-ai-scope";
import { MOBILE_AI_PATH } from "@/lib/mobile-internal-auth";
import { readMobileInternal } from "@/lib/mobile-internal-request";

export const runtime = "nodejs";
const error = (status: number) => new Response(null, { status, headers: { "cache-control": "no-store" } });

export async function POST(request: Request) {
  if (process.env.DOSSIER_MOBILE_INTERNAL !== "true" || process.env.DOSSIER_MOBILE_DOCUMENT_AI !== "true") return error(404);
  const auth = await readMobileInternal(request, MOBILE_AI_PATH, error);
  if (auth instanceof Response) return auth;
  const input = aiRequest.safeParse(auth.json);
  if (!input.success) return error(400);
  if (input.data.operation !== "status" && auth.verified.readOnly) return error(401);
  try {
    const result = await documentAI(input.data, auth.verified.id);
    const headers = new Headers({ "cache-control": "no-store" });
    if (result.replayed) headers.set("idempotency-replayed", "true");
    return Response.json(result.body, { status: result.created ? 202 : 200, headers });
  } catch (cause) {
    return error(cause instanceof DocumentAIError ? cause.status : 500);
  }
}
