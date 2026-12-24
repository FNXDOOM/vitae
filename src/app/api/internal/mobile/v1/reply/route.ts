import { mobileReply, replyInput } from "@/lib/google/mobile-reply";
import { mobileDelivery, deliveryInput } from "@/lib/google/mobile-delivery";
import { DocumentAIError } from "@/lib/jobs/document-ai-scope";
import { MOBILE_REPLY_PATH } from "@/lib/mobile-internal-auth";
import { readMobileInternal } from "@/lib/mobile-internal-request";

export const runtime = "nodejs";
const headers = { "cache-control": "private, no-store" };
const error = (status: number) => new Response(null, { status, headers });

export async function POST(request: Request) {
  const delivery = process.env.DOSSIER_MOBILE_GMAIL_DELIVERY === "true";
  const replies = process.env.DOSSIER_MOBILE_GMAIL_DRAFTS === "true" && process.env.DOSSIER_MOBILE_GMAIL_REPLY === "true";
  if (process.env.DOSSIER_MOBILE_INTERNAL !== "true" || process.env.DOSSIER_MOBILE_GMAIL_READ !== "true" || (!replies && !delivery)) return error(404);
  const auth = await readMobileInternal(request, MOBILE_REPLY_PATH, error);
  if (auth instanceof Response) return auth;
  if (auth.verified.readOnly) return error(403);
  try {
    const command = deliveryInput.safeParse(auth.json);
    if (command.success) {
      if (!delivery) return error(404);
      return Response.json(await mobileDelivery(command.data, auth.verified.id), { headers });
    }
    if (!replies) return error(404);
    const input = replyInput.safeParse(auth.json);
    if (!input.success) return error(400);
    return Response.json(await mobileReply(input.data, auth.verified.id), { headers });
  } catch (cause) {
    return error(cause instanceof DocumentAIError ? cause.status : 502);
  }
}
