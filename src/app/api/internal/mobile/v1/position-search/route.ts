import { MOBILE_SEARCH_PATH } from "@/lib/mobile-internal-auth";
import { readMobileInternal } from "@/lib/mobile-internal-request";
import { mobileSearch, searchCommand, SearchAccessError } from "@/lib/mobile-search";
import { requestScore, scoreCommand, ScoreError } from "@/lib/jobs/mobile-position-score";

export const runtime = "nodejs";
const error = (status: number) => new Response(null, { status, headers: { "cache-control": "no-store" } });
export async function POST(request: Request) {
  if (process.env.DOSSIER_MOBILE_INTERNAL !== "true" ||
      (process.env.DOSSIER_MOBILE_POSITION_SEARCH !== "true" && process.env.DOSSIER_MOBILE_POSITION_SCORE !== "true")) return error(404);
  const auth = await readMobileInternal(request, MOBILE_SEARCH_PATH, error);
  if (auth instanceof Response) return auth;
  if (auth.verified.readOnly) return error(403);
  try {
    const score = scoreCommand.safeParse(auth.json);
    if (score.success) {
      if (process.env.DOSSIER_MOBILE_POSITION_SCORE !== "true") return error(404);
      const { replayed, ...result } = await requestScore(score.data, auth.verified.id);
      const headers = new Headers({ "cache-control": "no-store" });
      if (replayed) headers.set("idempotency-replayed", "true");
      return Response.json(result, { headers });
    }
    if (process.env.DOSSIER_MOBILE_POSITION_SEARCH !== "true") return error(404);
    const parsed = searchCommand.safeParse(auth.json);
    if (!parsed.success) return error(400);
    const { status, found, replayed } = await mobileSearch(parsed.data, auth.verified.id);
    const headers = new Headers({ "cache-control": "no-store" });
    if (replayed) headers.set("idempotency-replayed", "true");
    return Response.json({ status, found }, { headers });
  } catch (cause) {
    return error(cause instanceof SearchAccessError || cause instanceof ScoreError ? cause.status : 500);
  }
}
