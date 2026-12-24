import { interviewInput, mobileInterview } from "@/lib/google/mobile-interview";
import { DocumentAIError } from "@/lib/jobs/document-ai-scope";
import { MOBILE_INTERVIEW_PATH } from "@/lib/mobile-internal-auth";
import { readMobileInternal } from "@/lib/mobile-internal-request";

export const runtime = "nodejs";
const headers = { "cache-control": "private, no-store" };
const error = (status: number) => new Response(null, { status, headers });

export async function POST(request: Request) {
  if (process.env.DOSSIER_MOBILE_INTERNAL !== "true" || process.env.DOSSIER_MOBILE_CALENDAR_READ !== "true" ||
      (process.env.DOSSIER_MOBILE_CALENDAR_CREATE !== "true" && process.env.DOSSIER_MOBILE_CALENDAR_CHANGE !== "true")) return error(404);
  const auth = await readMobileInternal(request, MOBILE_INTERVIEW_PATH, error);
  if (auth instanceof Response) return auth;
  if (auth.verified.readOnly) return error(403);
  const input = interviewInput.safeParse(auth.json);
  if (!input.success) return error(400);
  if (input.data.operation ? process.env.DOSSIER_MOBILE_CALENDAR_CHANGE !== "true" :
    process.env.DOSSIER_MOBILE_CALENDAR_CREATE !== "true") return error(404);
  try {
    return Response.json(await mobileInterview(input.data, auth.verified.id), { headers });
  } catch (cause) {
    return error(cause instanceof DocumentAIError ? cause.status : 502);
  }
}
