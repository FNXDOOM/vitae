import { readFileSync } from "node:fs";
import { NextRequest } from "next/server";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

import { DELETE, GET, PATCH, POST } from "./route";

vi.mock("@/lib/auth/session", () => ({ SESSION_COOKIE: "dossier_session", getSession: async () => ({}) }));

const origin = "https://dossier.example";
const approval = "pairings/pair_0123456789abcdef0123456789abcdef/approve";
const regenerationPath = (kind: string, jobId?: string) =>
  `applications/app_1/documents/${kind}/regenerations${jobId === undefined ? "" : `/${jobId}`}`;
const send = vi.fn<(url: URL, options: RequestInit) => Promise<Response>>(async () => new Response(null, { status: 204 }));

function request(
  path: string,
  source = origin,
  init: { method?: string; headers?: Record<string, string>; body?: string } = {},
) {
  const url = path.startsWith("/") ? `${origin}${path}` : `${origin}/api/mobile/v1/${path}`;
  return new NextRequest(url, {
    method: init.method ?? (path === approval ? "POST" : "GET"),
    headers: {
      host: "dossier.example", origin: source, cookie: "dossier_session=test; unrelated=value",
      authorization: "Bearer device", "x-forwarded-host": "ignored.example", "x-forwarded-proto": "http",
      ...init.headers,
    },
    body: init.body,
  });
}

beforeEach(() => {
  vi.stubEnv("DOSSIER_MOBILE_ORIGIN", origin);
  vi.stubEnv("DOSSIER_GO_URL", "http://127.0.0.1:8081");
  vi.stubGlobal("fetch", send);
});

afterEach(() => {
  send.mockClear();
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
});

it("forwards every documented mobile operation and rejects other methods before contacting Go", async () => {
  const contract = readFileSync("backend/openapi.yaml", "utf8");
  const handlers = { GET, POST, PATCH, DELETE };
  const paths = contract.split(/^  \/api\/mobile\/v1\//m).slice(1);
  expect(paths.length).toBeGreaterThan(0);
  for (const section of paths) {
    const template = section.split(":", 1)[0];
    const path = template.replace("pairings/{id}", `pairings/pair_${"a".repeat(32)}`)
      .replace("{kind}", "RESUME").replace("{receipt}", "a".repeat(64)).replace(/\{\w+\}/g, "item_1");
    const methods = [...section.matchAll(/^    (get|post|patch|delete|put):/gm)].map(m => m[1].toUpperCase());
    expect(methods.length, template).toBeGreaterThan(0);
    for (const method of methods) expect(Object.keys(handlers)).toContain(method);
    for (const [method, handler] of Object.entries(handlers)) {
      send.mockClear();
      const result = await handler(request(path, origin, { method }));
      const expected = methods.includes(method);
      expect(send.mock.calls.length, `${method} ${path}`).toBe(expected ? 1 : 0);
      if (expected) expect(result.status).toBe(204);
      else expect([403, 404]).toContain(result.status);
    }
  }
});

it("forwards the pairing header only on status reads and keeps device authorization on device routes", async () => {
  const pairing = approval.slice(0, -"/approve".length);
  const headers = { "x-dossier-pairing-secret": "test-secret" };
  await GET(request(pairing, origin, { headers }));
  await POST(request("pairings", origin, { method: "POST", headers }));
  await POST(request(`${pairing}/exchange`, origin, { method: "POST", headers, body: "{}" }));
  await GET(request("applications/approve", origin, { headers }));
  expect(send).toHaveBeenCalledTimes(4);
  send.mock.calls.forEach(([, options], index) => {
    const forwarded = new Headers(options.headers);
    expect(forwarded.has("cookie")).toBe(false);
    expect(forwarded.get("authorization")).toBe(index === 3 ? "Bearer device" : null);
    expect(forwarded.get("x-dossier-pairing-secret")).toBe(index === 0 ? "test-secret" : null);
  });
});

it("keeps cookie and device credentials on separate routes", async () => {
  await POST(request(approval));
  await GET(request("applications?profileId=p1"));
  const browser = new Headers(send.mock.calls[0][1].headers);
  const mobile = new Headers(send.mock.calls[1][1].headers);
  expect(browser.get("cookie")).toBe("dossier_session=test");
  expect(browser.has("authorization")).toBe(false);
  expect(browser.get("x-forwarded-host")).toBe("dossier.example");
  expect(browser.get("x-forwarded-proto")).toBe("https");
  expect(mobile.get("authorization")).toBe("Bearer device");
  expect(mobile.has("cookie")).toBe(false);
  expect(send.mock.calls[1][0].href).toBe("http://127.0.0.1:8081/api/mobile/v1/applications?profileId=p1");
});

it("stops cross-origin approvals, unknown routes and disabled bridge requests locally", async () => {
  expect((await POST(request(approval, "https://other.example"))).status).toBe(403);
  expect((await GET(request("unknown"))).status).toBe(404);
  vi.stubEnv("DOSSIER_GO_URL", "");
  expect((await GET(request("session"))).status).toBe(404);
  expect(send).not.toHaveBeenCalled();
});

it("allows only device GET and POST for a reply draft", async () => {
  const path = "applications/app_1/gmail/draft?profileId=p1";
  expect((await GET(request(path))).status).toBe(204);
  expect((await POST(request(path, origin, { method: "POST", body: "{}" }))).status).toBe(204);
  expect((await PATCH(request(path, origin, { method: "PATCH" }))).status).toBe(404);
  expect(send).toHaveBeenCalledTimes(2);
  for (const [, options] of send.mock.calls) {
    const headers = new Headers(options.headers);
    expect(headers.get("authorization")).toBe("Bearer device");
    expect(headers.has("cookie")).toBe(false);
  }
});

it.each(["RESUME", "COVER_LETTER", "EMAIL"])("forwards only POST for %s changes with device credentials", async (kind) => {
  const path = `applications/app_1/documents/${kind}/changes?profileId=p1`;
  expect((await GET(request(path))).status).toBe(404);
  expect((await PATCH(request(path, origin, { method: "PATCH" }))).status).toBe(404);
  expect((await POST(request(path, origin, {
    method: "POST", body: "{}", headers: { "idempotency-key": "mobile-write-001", "x-dossier-pairing-secret": "hidden" },
  }))).status).toBe(204);
  expect(send).toHaveBeenCalledTimes(1);
  const [target, options] = send.mock.calls[0];
  expect(target.search).toBe("?profileId=p1");
  const headers = new Headers(options.headers);
  expect(headers.get("authorization")).toBe("Bearer device");
  expect(headers.get("idempotency-key")).toBe("mobile-write-001");
  expect(headers.has("cookie")).toBe(false);
  expect(headers.has("x-dossier-pairing-secret")).toBe(false);
});

it("forwards only scoped document and version reads with device credentials", async () => {
  const paths = [
    "applications/app_1/documents",
    "applications/app_1/documents/RESUME",
    "applications/app_1/documents/RESUME/versions",
    "applications/app_1/documents/RESUME/versions/ver_1",
  ];
  for (const path of paths) {
    expect((await GET(request(`${path}?profileId=p1`))).status).toBe(204);
  }
  expect(send).toHaveBeenCalledTimes(paths.length);
  send.mock.calls.forEach(([url, options], index) => {
    expect(url.pathname).toBe(`/api/mobile/v1/${paths[index]}`);
    expect(url.searchParams.get("profileId")).toBe("p1");
    const headers = new Headers(options.headers);
    expect(headers.get("authorization")).toBe("Bearer device");
    expect(headers.has("cookie")).toBe(false);
  });

  expect(
    (await GET(request("applications/app_1/documents/RESUME/versions/ver_1/extra"))).status,
  ).toBe(404);
  expect(
    (await GET(request("applications/app%20%2F%3F/documents/RESUME?profileId=p1"))).status,
  ).toBe(404);
  expect(send).toHaveBeenCalledTimes(paths.length);
});

it("forwards both exact regeneration operations with queries and separated credentials", async () => {
  const kinds = ["RESUME", "COVER_LETTER"] as const;
  for (const [index, kind] of kinds.entries()) {
    const collection = regenerationPath(kind);
    const item = regenerationPath(kind, "job_1");
    const body = JSON.stringify({ unitId: "experience:e1", history: ["Before"] });
    const postResponse = await POST(request(`${collection}?profileId=p1&source=mobile`, origin, {
      method: "POST",
      body,
      headers: {
        "content-type": "application/json",
        "idempotency-key": `key-${kind}`,
        "x-dossier-pairing-secret": "must-not-forward",
        "x-dossier-internal-timestamp": "123",
        "x-dossier-internal-nonce": "nonce",
        "x-dossier-internal-signature": "signature",
        "x-dossier-signature": "internal-signature",
      },
    }));
    const getResponse = await GET(request(`${item}?profileId=p1&unitId=experience%3Ae1&include=history`, origin, {
      method: "GET",
      headers: {
        "x-dossier-pairing-secret": "must-not-forward",
        "x-dossier-internal-signature": "signature",
      },
    }));
    expect(postResponse.status).toBe(204);
    expect(getResponse.status).toBe(204);

    const [postUrl, postOptions] = send.mock.calls[index * 2];
    const [getUrl, getOptions] = send.mock.calls[index * 2 + 1];
    expect(postUrl.pathname).toBe(`/api/mobile/v1/${collection}`);
    expect(postUrl.searchParams.get("profileId")).toBe("p1");
    expect(postUrl.searchParams.get("source")).toBe("mobile");
    expect(postOptions.method).toBe("POST");
    expect(await new Response(postOptions.body).text()).toBe(body);
    expect(getUrl.pathname).toBe(`/api/mobile/v1/${item}`);
    expect(getUrl.searchParams.get("profileId")).toBe("p1");
    expect(getUrl.searchParams.get("unitId")).toBe("experience:e1");
    expect(getUrl.searchParams.get("include")).toBe("history");
    expect(getOptions.method).toBe("GET");

    const postHeaders = new Headers(postOptions.headers);
    const getHeaders = new Headers(getOptions.headers);
    expect(postHeaders.get("authorization")).toBe("Bearer device");
    expect(postHeaders.get("idempotency-key")).toBe(`key-${kind}`);
    expect(postHeaders.get("content-type")).toBe("application/json");
    expect(getHeaders.get("authorization")).toBe("Bearer device");
    for (const headers of [postHeaders, getHeaders]) {
      expect(headers.has("cookie")).toBe(false);
      expect(headers.has("x-dossier-pairing-secret")).toBe(false);
      for (const name of [
        "x-dossier-internal-timestamp",
        "x-dossier-internal-nonce",
        "x-dossier-internal-signature",
        "x-dossier-signature",
      ]) {
        expect(headers.has(name), name).toBe(false);
      }
    }
  }
  expect(send).toHaveBeenCalledTimes(4);
});

it("forwards regeneration Location and Idempotency-Replayed without internal response headers", async () => {
  const location = `/api/mobile/v1/${regenerationPath("RESUME", "job_1")}?profileId=p1`;
  send.mockResolvedValueOnce(new Response(null, {
    status: 200,
    headers: {
      location,
      "idempotency-replayed": "true",
      "x-dossier-internal-signature": "must-not-forward",
    },
  }));
  const response = await POST(request(regenerationPath("RESUME"), origin, {
    method: "POST",
    headers: { "idempotency-key": "replay-key" },
  }));
  expect(response.status).toBe(200);
  expect(response.headers.get("location")).toBe(location);
  expect(response.headers.get("idempotency-replayed")).toBe("true");
  expect(response.headers.has("x-dossier-internal-signature")).toBe(false);
});

it("rejects every wrong method on regeneration collection and item paths", async () => {
  const collection = regenerationPath("RESUME");
  const item = regenerationPath("RESUME", "job_1");
  const handlers = { GET, POST, DELETE, PATCH };
  const cases = [
    ["GET", collection],
    ["DELETE", collection],
    ["PATCH", collection],
    ["POST", item],
    ["DELETE", item],
    ["PATCH", item],
  ] as const;
  for (const [method, path] of cases) {
    const response = await handlers[method](request(path, origin, { method }));
    expect(response.status, `${method} ${path}`).toBe(404);
  }
  expect(send).not.toHaveBeenCalled();
});

it("rejects invalid regeneration kinds, extra segments, retries and internal paths", async () => {
  const collection = regenerationPath("RESUME");
  const item = regenerationPath("RESUME", "job_1");
  const handlers = { GET, POST };
  const cases = [
    ["POST", `${collection}/`],
    ["GET", `${item}/`],
    ["POST", `${item}/extra`],
    ["GET", `${item}/extra`],
    ["POST", regenerationPath("RESUME", "retry")],
    ["POST", `${item}/retry`],
    ["POST", `${item}/retries`],
    ["POST", "applications/app_1/documents/regenerations"],
    ["POST", "applications//documents/RESUME/regenerations"],
    ["POST", regenerationPath("EMAIL")],
    ["GET", regenerationPath("EMAIL", "job_1")],
    ["POST", regenerationPath("resume")],
    ["GET", regenerationPath("cover_letter", "job_1")],
    ["POST", "/api/internal/mobile/v1/unit-regeneration"],
    ["POST", `/api/internal/x${collection}`],
    ["GET", `/api/internal/x${item}`],
  ] as const;
  for (const [method, path] of cases) {
    const response = await handlers[method](request(path, origin, { method }));
    expect(response.status, `${method} ${path}`).toBe(404);
  }
  expect(send).not.toHaveBeenCalled();
});

it("rejects encoded regeneration separators, identifiers and path-embedded query tricks", async () => {
  const collection = regenerationPath("RESUME");
  const item = regenerationPath("RESUME", "job_1");
  const handlers = { GET, POST };
  const cases = [
    ["POST", collection.replace("app_1", "app%2F1")],
    ["POST", collection.replace("app_1", "app%5C1")],
    ["POST", collection.replace("app_1", "app%252F1")],
    ["POST", regenerationPath("%52ESUME")],
    ["POST", collection.replace("/regenerations", "/%72egenerations")],
    ["GET", item.replace("/regenerations/job_1", "/regenerations%2Fjob_1")],
    ["GET", item.replace("/regenerations/job_1", "/regenerations%5Cjob_1")],
    ["GET", item.replace("job_1", "job%2F1")],
    ["GET", item.replace("job_1", "job%5C1")],
    ["GET", item.replace("job_1", "job%3A1")],
    ["GET", item.replace("job_1", "job:1")],
    ["GET", item.replace("job_1", "job%3F1")],
    ["GET", item.replace("job_1", "job%231")],
    ["GET", item.replace("job_1", "job%3B1")],
    ["GET", item.replace("job_1", "job;1")],
    ["GET", item.replace("job_1", "%6Aob_1")],
    ["GET", item.replace("job_1", "job_1%2Fretry")],
    ["GET", item.replace("job_1", "job_1%3FunitId=experience%3Ae1")],
  ] as const;
  for (const [method, path] of cases) {
    const response = await handlers[method](request(path, origin, { method }));
    expect(response.status, `${method} ${path}`).toBe(404);
  }
  expect(send).not.toHaveBeenCalled();
});
