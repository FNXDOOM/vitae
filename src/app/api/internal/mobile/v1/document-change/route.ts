import { changeMobileDocument, DocumentCommandError, documentRequestSchema } from "@/lib/document-command";
import { MOBILE_DOCUMENT_PATH } from "@/lib/mobile-internal-auth";
import { readMobileInternal } from "@/lib/mobile-internal-request";

export const runtime = "nodejs";
const noStore = { "cache-control": "no-store" };
function error(status: number) {
  return Response.json({ error: "The document change could not be completed." }, { status, headers: noStore });
}

export async function POST(request: Request): Promise<Response> {
  if (process.env.DOSSIER_MOBILE_INTERNAL !== "true" || process.env.DOSSIER_MOBILE_DOCUMENT_WRITES !== "true") {
    return new Response(null, { status: 404, headers: noStore });
  }
  const auth = await readMobileInternal(request, MOBILE_DOCUMENT_PATH, error);
  if (auth instanceof Response) return auth;
  if (auth.verified.readOnly) return error(401);
  try {
    const parsed = documentRequestSchema.safeParse(auth.json);
    if (!parsed.success) return error(400);
    const input = parsed.data;
    const result = await changeMobileDocument({
      tokenId: auth.verified.id, id: input.applicationId, profileId: input.profileId,
      documentId: input.documentId, document: input.kind, applicationRevision: input.expectedApplicationRevision,
      documentRevision: input.expectedDocumentRevision, latestVersionId: input.expectedLatestVersionId,
    }, input.change, input.idempotencyKey);
    const headers = new Headers(noStore);
    if (result.replayed) headers.set("idempotency-replayed", "true");
    return Response.json({ applied: true }, { headers });
  } catch (cause) {
    if (cause instanceof DocumentCommandError) {
      return error({ invalid: 400, unauthorized: 401, "not-found": 404, conflict: 409 }[cause.code]);
    }
    return error(500);
  }
}
