import { z } from "zod";
import { DocumentKind } from "@/generated/prisma/enums";
import { StartUnitRegenerationError, startUnitRegeneration } from "@/lib/jobs/regenerate-command";
import { getUnitRegenerationStatus, UnitRegenerationStatusError } from "@/lib/jobs/regenerate-status";
import { applicationIdSchema, regenerateUnitJob, unitIdSchema } from "@/lib/jobs/regenerate-unit";
import { MOBILE_INTERNAL_PATH } from "@/lib/mobile-internal-auth";
import { readMobileInternal } from "@/lib/mobile-internal-request";

export const runtime = "nodejs";
const NO_STORE = { "cache-control": "no-store" } as const;
const idSchema = z.string().min(1).max(100);
const common = { profileId: idSchema, applicationId: applicationIdSchema, kind: z.enum(DocumentKind), unitId: unitIdSchema };
const requestSchema = z.discriminatedUnion("operation", [
  z.strictObject({
    ...common, operation: z.literal("start"), expectedDocumentRevision: z.iso.datetime({ offset: true }),
    idempotencyKey: z.string().min(16).max(128).regex(/^[\x21-\x7E]+$/),
    operationName: z.literal(regenerateUnitJob.type).optional(),
  }),
  z.strictObject({ ...common, operation: z.literal("status"), jobId: idSchema }),
]);

function error(status: number) {
  return Response.json({ error: "The regeneration request could not be completed." }, { status, headers: NO_STORE });
}

export async function POST(request: Request): Promise<Response> {
  if (process.env.DOSSIER_MOBILE_INTERNAL !== "true") return new Response(null, { status: 404, headers: NO_STORE });
  const auth = await readMobileInternal(request, MOBILE_INTERNAL_PATH, error);
  if (auth instanceof Response) return auth;
  try {
    const parsed = requestSchema.safeParse(auth.json);
    if (!parsed.success) return error(400);
    const input = parsed.data;
    const { profileId, applicationId, kind, unitId } = input;
    const tokenId = auth.verified.id;
    const status = (jobId: string) => getUnitRegenerationStatus({ profileId, applicationId, kind, unitId, jobId, tokenId });
    if (input.operation === "status") {
      return Response.json(await status(input.jobId), { status: 200, headers: NO_STORE });
    }
    if (auth.verified.readOnly) return error(401);
    const started = await startUnitRegeneration({
      applicationId, document: kind, unitId,
      mobileScope: { profileId, tokenId, documentRevision: input.expectedDocumentRevision },
      idempotencyKey: input.idempotencyKey, operationName: input.operationName,
    });
    const headers = new Headers(NO_STORE);
    headers.set("location", `${MOBILE_INTERNAL_PATH}?jobId=${encodeURIComponent(started.jobId)}`);
    if (started.replayed) headers.set("idempotency-replayed", "true");
    return Response.json(await status(started.jobId), { status: started.created ? 202 : 200, headers });
  } catch (cause) {
    if (cause instanceof StartUnitRegenerationError) {
      return error({ invalid: 400, unauthorized: 401, "not-found": 404, conflict: 409, expired: 410 }[cause.code]);
    }
    if (cause instanceof UnitRegenerationStatusError && cause.code === "not-found") return error(404);
    return error(500);
  }
}
