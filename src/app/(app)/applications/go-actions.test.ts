import { cookies } from "next/headers";
import { revalidatePath } from "next/cache";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { getSession, SESSION_COOKIE } from "@/lib/auth/session";
import { prisma } from "@/lib/prisma";

import { rememberListView, reorderBoard } from "./actions";

const upstream = "http://127.0.0.1:8081";
const sessionCookieValue = "opaque-session-token";

const mocks = vi.hoisted(() => ({
  getSession: vi.fn(),
  cookies: vi.fn(),
  fetch: vi.fn(),
  revalidatePath: vi.fn(),
}));

const db = vi.hoisted(() => ({
  application: {
    findMany: vi.fn(async () => []),
    updateMany: vi.fn(async () => ({ count: 0 })),
    update: vi.fn(),
  },
  setting: {
    findMany: vi.fn(async () => []),
    upsert: vi.fn(),
    deleteMany: vi.fn(),
  },
  $transaction: vi.fn(),
}));

vi.mock("@/lib/auth/session", () => ({
  SESSION_COOKIE: "dossier_session",
  getSession: mocks.getSession,
}));
vi.mock("next/headers", () => ({ cookies: mocks.cookies }));
vi.mock("next/cache", () => ({ revalidatePath: mocks.revalidatePath }));
vi.mock("@/lib/prisma", () => ({ prisma: db }));

const cookieGet = vi.fn((name: string) => {
  if (name === SESSION_COOKIE) return { name, value: sessionCookieValue };
  if (name === "unrelated") return { name, value: "must-not-be-forwarded" };
  return undefined;
});

const cookieJar = {
  get: cookieGet,
  getAll: () => [
    { name: SESSION_COOKIE, value: sessionCookieValue },
    { name: "unrelated", value: "must-not-be-forwarded" },
  ],
};

const authenticatedSession = {
  persistent: false,
  issuedAt: new Date("2026-12-26T00:00:00.000Z"),
  expiresAt: new Date("2026-12-26T00:01:00.000Z"),
};

const actionCases = [
  {
    label: "rememberListView",
    flag: "DOSSIER_WEB_GO_VIEW",
    invoke: () => rememberListView({ view: "list", status: "sent", sort: { key: "updated", reversed: false } }),
  },
  {
    label: "reorderBoard",
    flag: "DOSSIER_WEB_GO_ORDER",
    invoke: () => reorderBoard({ status: "SENT", ids: ["app-c", "app-a", "app-b"] }),
  },
] as const;

function enable(actionFlag: string) {
  vi.stubEnv(actionFlag, "true");
}

function expectNoLocalWrites() {
  expect(prisma.$transaction).not.toHaveBeenCalled();
  expect(prisma.application.updateMany).not.toHaveBeenCalled();
  expect(prisma.application.update).not.toHaveBeenCalled();
  expect(prisma.setting.upsert).not.toHaveBeenCalled();
  expect(prisma.setting.deleteMany).not.toHaveBeenCalled();
}

function expectPost(path: string, body: Record<string, unknown>) {
  expect(mocks.fetch).toHaveBeenCalledTimes(1);
  const [input, init] = mocks.fetch.mock.calls[0] as unknown as [string | URL | Request, RequestInit];
  const target = input instanceof Request ? new URL(input.url) : new URL(String(input));

  expect(target.href).toBe(`${upstream}${path}`);
  expect(init.method).toBe("POST");
  expect(init.redirect).toBe("error");

  const headers = new Headers(init.headers);
  expect(headers.get("content-type")).toContain("application/json");
  expect(headers.get("cookie")).toBe(`${SESSION_COOKIE}=${sessionCookieValue}`);
  expect(headers.get("origin")).toBe(new URL(upstream).origin);
  expect(headers.get("authorization")).toBeNull();
  expect(JSON.parse(String(init.body))).toEqual(body);
}

beforeEach(() => {
  vi.clearAllMocks();
  vi.stubEnv("DOSSIER_GO_URL", upstream);
  vi.stubEnv("DOSSIER_WEB_GO_VIEW", "");
  vi.stubEnv("DOSSIER_WEB_GO_ORDER", "");
  vi.stubGlobal("fetch", mocks.fetch);
  mocks.fetch.mockResolvedValue(new Response(null, { status: 204 }));
  vi.mocked(getSession).mockResolvedValue(authenticatedSession);
  vi.mocked(cookies).mockResolvedValue(cookieJar as never);
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
  vi.restoreAllMocks();
});

describe("opt-in Go-backed application actions", () => {
  it.each([
    {
      label: "the list view and descending match sort",
      input: { view: "list" as const, status: "sent", sort: { key: "match" as const, reversed: true } },
      body: { view: "list", sort: "-match", status: "sent" },
    },
    {
      label: "the board view with no status",
      input: { view: "board" as const, sort: { key: "updated" as const, reversed: false } },
      body: { view: "board", sort: "updated", status: null },
    },
  ])("forwards $label when view sync is enabled", async ({ input, body }) => {
    enable("DOSSIER_WEB_GO_VIEW");

    await expect(rememberListView(input)).resolves.toEqual({ ok: true, data: null });

    expectPost("/api/web/v1/applications/view", body);
    expect(cookies).toHaveBeenCalledOnce();
    expectNoLocalWrites();
  });

  it("forwards the board's id order unchanged and revalidates after 204", async () => {
    enable("DOSSIER_WEB_GO_ORDER");
    const ids = ["app-c", "app-a", "app-b"];

    await expect(reorderBoard({ status: "SENT", ids })).resolves.toEqual({ ok: true, data: null });

    expectPost("/api/web/v1/applications/order", { status: "SENT", ids });
    expect(revalidatePath).toHaveBeenCalledOnce();
    expect(revalidatePath).toHaveBeenCalledWith("/applications");
    expectNoLocalWrites();
  });

  it.each(actionCases)("$label rejects a guest before reading cookies or writing", async ({ flag, invoke }) => {
    enable(flag);
    vi.mocked(getSession).mockResolvedValue(null);

    await expect(invoke()).resolves.toMatchObject({ ok: false });

    expect(mocks.fetch).not.toHaveBeenCalled();
    expect(cookies).not.toHaveBeenCalled();
    expect(revalidatePath).not.toHaveBeenCalled();
    expectNoLocalWrites();
  });

  it.each([
    {
      label: "rememberListView",
      flag: "DOSSIER_WEB_GO_VIEW",
      invoke: () => rememberListView({ view: "grid" as never, sort: { key: "updated", reversed: false } }),
    },
    {
      label: "reorderBoard",
      flag: "DOSSIER_WEB_GO_ORDER",
      invoke: () => reorderBoard({ status: "UNKNOWN" as never, ids: [] }),
    },
  ])("$label rejects invalid input before forwarding", async ({ flag, invoke }) => {
    enable(flag);

    await expect(invoke()).resolves.toMatchObject({ ok: false });

    expect(mocks.fetch).not.toHaveBeenCalled();
    expect(cookies).not.toHaveBeenCalled();
    expect(revalidatePath).not.toHaveBeenCalled();
    expectNoLocalWrites();
  });

  it.each(actionCases)("$label fails closed when DOSSIER_GO_URL is missing", async ({ flag, invoke }) => {
    enable(flag);
    vi.stubEnv("DOSSIER_GO_URL", "");

    await expect(invoke()).resolves.toMatchObject({ ok: false });

    expect(mocks.fetch).not.toHaveBeenCalled();
    expect(revalidatePath).not.toHaveBeenCalled();
    expectNoLocalWrites();
  });

  it.each(["http://go.example", "https://name@example.org", "https://example.org/other", "https://example.org/?query", "invalid"])(
    "rejects an unsafe origin %s before reading the session cookie",
    async (url) => {
      enable("DOSSIER_WEB_GO_VIEW");
      vi.stubEnv("DOSSIER_GO_URL", url);
      await expect(actionCases[0].invoke()).resolves.toMatchObject({ ok: false });
      expect(cookies).not.toHaveBeenCalled();
      expect(mocks.fetch).not.toHaveBeenCalled();
      expectNoLocalWrites();
    },
  );

  it.each(actionCases)("$label does not retry or fall back to local writes after uncertain delivery", async ({ flag, invoke }) => {
    enable(flag);
    vi.spyOn(console, "error").mockImplementation(() => {});
    mocks.fetch.mockRejectedValueOnce(new Error("upstream connection closed after dispatch"));

    await expect(invoke()).resolves.toMatchObject({ ok: false });

    expect(mocks.fetch).toHaveBeenCalledTimes(1);
    expect(revalidatePath).not.toHaveBeenCalled();
    expectNoLocalWrites();
  });

  it("does not treat a non-204 order response as success or revalidate", async () => {
    enable("DOSSIER_WEB_GO_ORDER");
    mocks.fetch.mockResolvedValueOnce(new Response(null, { status: 503 }));

    await expect(reorderBoard({ status: "SENT", ids: ["app-a", "app-b"] })).resolves.toMatchObject({ ok: false });

    expect(mocks.fetch).toHaveBeenCalledTimes(1);
    expect(revalidatePath).not.toHaveBeenCalled();
    expectNoLocalWrites();
  });
});
