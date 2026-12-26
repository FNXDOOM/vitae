import type { NextRequest } from "next/server";

import { getSession, SESSION_COOKIE } from "@/lib/auth/session";

const resourceId = "[a-zA-Z0-9_-]{1,100}";
const regenerationKinds = "RESUME|COVER_LETTER";
const documentKind = `(?:${regenerationKinds}|EMAIL)`;
const documentRoutes = `/documents(?:/${documentKind}(?:/versions(?:/${resourceId})?)?)?`;
const pairingStatus = /^pairings\/pair_[a-f0-9]{32}$/;
const pairingCommand = /^pairings(?:\/pair_[a-f0-9]{32}\/(?:approve|exchange))?$/;
const regenerationCollection = `applications/${resourceId}/documents/(?:${regenerationKinds})/regenerations`;
const deviceRoutes = [
  { method: "GET", pattern: /^(?:session|profiles)$/ },
  { method: "GET", pattern: /^profiles\/manage$/ },
  { method: "POST", pattern: /^profiles\/manage$/ },
  { method: "GET", pattern: /^workspace$/ },
  { method: "POST", pattern: /^workspace$/ },
  { method: "DELETE", pattern: /^session$/ },
  { method: "GET", pattern: new RegExp(`^applications(?:/${resourceId}(?:${documentRoutes})?)?$`) },
  { method: "POST", pattern: /^applications$/ },
  { method: "PATCH", pattern: new RegExp(`^applications/${resourceId}/status$`) },
  { method: "GET", pattern: /^profile\/skills(?:\/order)?$/ },
  { method: "POST", pattern: /^profile\/skills(?:\/order)?$/ },
  { method: "GET", pattern: /^profile\/basics$/ },
  { method: "POST", pattern: /^profile\/basics$/ },
  { method: "GET", pattern: /^profile\/photo$/ },
  { method: "POST", pattern: /^profile\/photo$/ },
  { method: "GET", pattern: /^profile\/(?:languages|projects|education|entry-order|asked-skills|target|certifications|publications|custom-sections|references|experience(?:\/manage)?)$/ },
  { method: "POST", pattern: /^profile\/(?:languages|projects|education|entry-order|asked-skills|target|certifications|publications|custom-sections|references|experience(?:\/manage)?)$/ },
  { method: "POST", pattern: new RegExp(`^positions/${resourceId}/score$`) },
  { method: "GET", pattern: new RegExp(`^positions/${resourceId}/score$`) },
  { method: "GET", pattern: /^positions\/search$/ },
  { method: "POST", pattern: /^positions\/search$/ },
  { method: "GET", pattern: /^inbox\/messages$/ },
  { method: "POST", pattern: /^inbox\/messages$/ },
  { method: "GET", pattern: /^(?:dashboard|inbox|positions)$/ },
  { method: "GET", pattern: /^agent-drafts$/ },
  { method: "GET", pattern: /^agent-candidates$/ },
  { method: "POST", pattern: new RegExp(`^agent-candidates/${resourceId}/prepare$`) },
  { method: "GET", pattern: new RegExp(`^agent-drafts/${resourceId}/documents$`) },
  { method: "POST", pattern: new RegExp(`^agent-drafts/${resourceId}$`) },
  { method: "GET", pattern: new RegExp(`^applications/${resourceId}/activity$`) },
  { method: "POST", pattern: new RegExp(`^applications/${resourceId}/(?:activity|details)$`) },
  { method: "POST", pattern: new RegExp(`^positions/${resourceId}/(?:save|unsave)$`) },
  { method: "POST", pattern: new RegExp(`^applications/${resourceId}/calendar/(?:schedule|change)$`) },
  { method: "GET", pattern: new RegExp(`^applications/${resourceId}/gmail/draft$`) },
  { method: "POST", pattern: new RegExp(`^applications/${resourceId}/gmail/draft$`) },
  { method: "POST", pattern: new RegExp(`^applications/${resourceId}/gmail/reply$`) },
  { method: "POST", pattern: new RegExp(`^applications/${resourceId}/gmail/delivery$`) },
  { method: "GET", pattern: new RegExp(`^applications/${resourceId}/gmail/delivery/[a-f0-9]{64}$`) },
  { method: "GET", pattern: new RegExp(`^applications/${resourceId}/gmail/reply/[a-f0-9]{64}$`) },
  { method: "GET", pattern: new RegExp(`^applications/${resourceId}/(?:gmail|calendar|pdf-styles|documents/(?:${regenerationKinds})/pdf)$`) },
  { method: "POST", pattern: new RegExp(`^applications/${resourceId}/documents/(?:${regenerationKinds})/ai$`) },
  { method: "GET", pattern: new RegExp(`^applications/${resourceId}/documents/(?:${regenerationKinds})/ai/${resourceId}$`) },
  { method: "POST", pattern: new RegExp(`^applications/${resourceId}/documents/${documentKind}/changes$`) },
  { method: "POST", pattern: new RegExp(`^${regenerationCollection}$`) },
  { method: "GET", pattern: new RegExp(`^${regenerationCollection}/${resourceId}$`) },
] as const;

function failure(status: number, code: string) {
  return Response.json({ error: { code, message: "Mobile request could not be completed." } }, {
    status, headers: { "Cache-Control": "private, no-store" },
  });
}

async function bridge(request: NextRequest) {
  const prefix = "/api/mobile/v1/";
  const pathname = request.nextUrl.pathname;
  const path = pathname.startsWith(prefix) ? pathname.slice(prefix.length) : "";
  const deviceRoute = deviceRoutes.find(({ method, pattern }) => method === request.method && pattern.test(path));
  const poll = request.method === "GET" && pairingStatus.test(path);
  const routeAllowed = !!deviceRoute || poll || (request.method === "POST" && pairingCommand.test(path));
  const upstream = process.env.DOSSIER_GO_URL;
  const origin = process.env.DOSSIER_MOBILE_ORIGIN;
  if (!upstream || !origin || !routeAllowed) return failure(404, "not_found");
  const external = new URL(origin);
  if (external.host !== request.headers.get("host")) return failure(403, "cross_origin");
  const headers = new Headers();
  for (const name of ["content-type", "sec-fetch-site", "origin"]) {
    const value = request.headers.get(name);
    if (value) headers.set(name, value);
  }
  if (!deviceRoute && path.endsWith("/approve")) {
    if (request.method !== "POST" || headers.get("origin") !== origin) return failure(403, "cross_origin");
    const cookie = request.cookies.get(SESSION_COOKIE);
    if (!cookie || !(await getSession())) return failure(401, "unauthorized");
    headers.set("cookie", `${SESSION_COOKIE}=${cookie.value}`);
  } else {
    const names = deviceRoute ? ["authorization", "idempotency-key"] : poll ? ["x-dossier-pairing-secret"] : [];
    for (const name of names) {
      const value = request.headers.get(name);
      if (value) headers.set(name, value);
    }
  }
  // The edge must terminate HTTPS and preserve Host. Ignore client forwarding headers.
  headers.set("x-forwarded-host", external.host);
  headers.set("x-forwarded-proto", external.protocol.slice(0, -1));
  const target = new URL(`/api/mobile/v1/${path}`, upstream);
  target.search = request.nextUrl.search;
  try {
    const options: RequestInit & { duplex: "half" } = {
      method: request.method, headers, body: request.body, duplex: "half",
      redirect: "error", cache: "no-store", signal: AbortSignal.timeout(15_000),
    };
    const response = await fetch(target, options);
    const output = new Headers({ "Cache-Control": "private, no-store" });
    for (const name of ["content-type", "retry-after", "etag", "location", "idempotency-replayed", "x-request-id", ...(path.endsWith("/pdf") ? ["content-disposition"] : [])]) {
      const value = response.headers.get(name);
      if (value) output.set(name, value);
    }
    return new Response(response.body, { status: response.status, headers: output });
  } catch {
    return failure(502, "backend_unavailable");
  }
}

export { bridge as GET, bridge as POST, bridge as DELETE, bridge as PATCH };
