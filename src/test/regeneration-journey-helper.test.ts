import { randomBytes } from "node:crypto";
import { readFile, rename, rm, writeFile } from "node:fs/promises";
import {
  createServer,
  type IncomingMessage,
  type Server,
  type ServerResponse,
} from "node:http";
import type { AddressInfo } from "node:net";

import { it, vi } from "vitest";

/**
 * Cross-process helper for backend/internal/api's mixed regeneration journey.
 *
 * The file is deliberately in the ordinary `node` project, not the `db`
 * project: storetest.New is the only migration owner. Without the explicit
 * helper variable this file is only a skipped test and opens no listener,
 * client, environment, or mock. On SQLite, Go adds a disposable status-audit
 * table/triggers so a fast initial RUNNING projection is still backed by real
 * insert, claim and terminal-transition evidence.
 *
 * The loopback listener preserves the incoming RPC bytes and headers, invokes
 * the actual route POST, and relays its actual Response. The ordinary journey's
 * substitutions are the real Prisma client's module instance and a partial
 * @/lib/ai mock whose getAiProvider returns MockProvider. The post-commit
 * crash test also pauses the runner at entry to its acknowledgment function.
 */

const HELPER_ENV = "DOSSIER_REGENERATION_JOURNEY_HELPER";
const INTERNAL_PATH = "/api/internal/mobile/v1/unit-regeneration";
const DOCUMENT_PATH = "/api/internal/mobile/v1/document-change";
const NO_STORE = { "cache-control": "no-store" } as const;
const PROFILE_ID = "mixed-journey-profile";
const APPLICATION_ID = "mixed-journey-application";
const DOCUMENT_ID = "mixed-journey-document";
const UNIT_ID = "summary";
const OTHER_UNIT_ID = "experience:1";
const UNIT_LABEL = "Summary";
const ORIGINAL_TEXT = "Calm tools for complex work. Led Go projects.";
const OTHER_TEXT = "Led Go projects";
const REWRITTEN_TEXT = "Calm tools for complex work.";
const PROVIDER_SECRET = "mixed-journey-provider-error-secret";
const PROMPT_VERSION = "regenerate-unit@7";

const ORIGINAL_UNITS = [
  { id: UNIT_ID, label: UNIT_LABEL, text: ORIGINAL_TEXT },
  { id: OTHER_UNIT_ID, label: "Role", text: OTHER_TEXT },
];

type ReadyFixture = {
  origin: string;
  controlPath: string;
  profileId: string;
  applicationId: string;
  documentId: string;
  kind: "RESUME";
  unitId: string;
  otherUnitId: string;
  unitLabel: string;
  originalRevision: string;
  originalUnits: typeof ORIGINAL_UNITS;
  rewrittenText: string;
  promptVersion: string;
  token: string;
  tokenId: string;
};

type Capture = {
  sequence: number;
  method: string;
  path: string;
  rawQuery: string;
  rawBody: string;
  contentType: string;
  authorizationPresent: boolean;
  cookiePresent: boolean;
  timestamp: string;
  nonce: string;
  signature: string;
};

type Gate = {
  promise: Promise<void>;
  release: () => void;
  released: boolean;
  mode: "success" | "failure";
};

type HelperState = {
  providerCalls: number;
  awaitingFinish: boolean;
  pendingGates: number;
  activeRequests: number;
  captureCount: number;
  routeErrors: number;
  stopping: boolean;
};

type CleanupMarker = {
  listenerClosed: boolean;
  prismaDisconnected: boolean;
  environmentRestored: boolean;
  mocksRestored: boolean;
  timersRestored: boolean;
  nonceCacheCleared: boolean;
  unfinishedJobs: number;
  activeRequests: number;
  errors: string[];
};

function deferredGate(): Gate {
  let release!: () => void;
  const gate: Gate = {
    promise: new Promise<void>((resolve) => {
      release = resolve;
    }),
    release: () => {},
    released: false,
    mode: "failure",
  };
  gate.release = () => {
    if (gate.released) return;
    gate.released = true;
    release();
  };
  return gate;
}

function nonceCache(): Map<string, number> {
  const holder = globalThis as unknown as {
    dossierMobileInternalNonceReplay?: Map<string, number>;
  };
  return (holder.dossierMobileInternalNonceReplay ??= new Map());
}

async function readBody(request: IncomingMessage): Promise<Buffer> {
  const chunks: Buffer[] = [];
  let size = 0;
  for await (const chunk of request) {
    const buffer = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk);
    size += buffer.length;
    if (size > 64 * 1024) throw new Error("request body too large");
    chunks.push(buffer);
  }
  return Buffer.concat(chunks, size);
}

function requestHeaders(request: IncomingMessage): Headers {
  const headers = new Headers();
  // rawHeaders retains the exact Authorization and internal-signature values
  // instead of reconstructing them from a parsed projection.
  for (let index = 0; index < request.rawHeaders.length; index += 2) {
    const name = request.rawHeaders[index];
    const value = request.rawHeaders[index + 1];
    if (["host", "connection", "keep-alive", "transfer-encoding", "upgrade"].includes(name.toLowerCase())) continue;
    headers.append(name, value);
  }
  return headers;
}

function loopback(request: IncomingMessage): boolean {
  const address = request.socket.remoteAddress ?? "";
  return address === "127.0.0.1" || address === "::1" || address === "::ffff:127.0.0.1";
}

function rawHeader(request: IncomingMessage, wanted: string): string {
  for (let index = 0; index < request.rawHeaders.length; index += 2) {
    if (request.rawHeaders[index].toLowerCase() === wanted) return request.rawHeaders[index + 1];
  }
  return "";
}

function json(response: ServerResponse, status: number, value: unknown): void {
  const body = Buffer.from(JSON.stringify(value));
  response.writeHead(status, { ...NO_STORE, "content-type": "application/json", "content-length": body.length });
  response.end(body);
}

async function writeAtomic(path: string, value: unknown): Promise<void> {
  const temporary = `${path}.${process.pid}.${randomBytes(6).toString("hex")}.tmp`;
  try {
    await writeFile(temporary, JSON.stringify(value), { encoding: "utf8", mode: 0o600, flag: "wx" });
    await rename(temporary, path);
  } finally {
    await rm(temporary, { force: true }).catch(() => undefined);
  }
}

async function closeListener(server: Server | undefined): Promise<boolean> {
  if (!server) return true;
  if (!server.listening) return true;
  const closed = new Promise<void>((resolve) => {
    server.close(() => resolve());
  });
  server.closeAllConnections();
  await closed;
  return !server.listening;
}

it.skipIf(process.env[HELPER_ENV] !== "1")("serves the real mixed regeneration journey helper", async () => {
  const readyPath = process.env.DOSSIER_REGENERATION_JOURNEY_READY;
  const cleanupPath = process.env.DOSSIER_REGENERATION_JOURNEY_CLEANUP;
  const databaseURL = process.env.DOSSIER_REGENERATION_JOURNEY_DATABASE_URL;
  if (!readyPath || !cleanupPath || !databaseURL) throw new Error("helper paths and shared database are required");

  const marker: CleanupMarker = {
    listenerClosed: false,
    prismaDisconnected: false,
    environmentRestored: false,
    mocksRestored: false,
    timersRestored: false,
    nonceCacheCleared: false,
    unfinishedJobs: -1,
    activeRequests: -1,
    errors: [],
  };
  let server: Server | undefined;
  let db: import("@/generated/prisma/client").PrismaClient | undefined;
  const gates = new Map<number, Gate>();
  let activeRequests = 0;
  let stopHelper!: () => void;
  const stopped = new Promise<void>((resolve) => {
    stopHelper = resolve;
  });

  const failStage = (stage: string, action: () => unknown): void => {
    try {
      action();
    } catch {
      if (!marker.errors.includes(stage)) marker.errors.push(stage);
    }
  };

  try {
    vi.stubEnv("DATABASE_URL", databaseURL);
    vi.stubEnv("DOSSIER_SECRET", process.env.DOSSIER_REGENERATION_JOURNEY_SECRET!);
    vi.stubEnv("DOSSIER_PASSWORD", process.env.DOSSIER_REGENERATION_JOURNEY_PASSWORD!);
    vi.stubEnv("DOSSIER_DATA_DIR", process.env.DOSSIER_REGENERATION_JOURNEY_DATA_DIR!);
    vi.stubEnv("DOSSIER_MOBILE_INTERNAL", "true");
    vi.stubEnv("DOSSIER_MOBILE_DOCUMENT_WRITES", "true");
    vi.stubEnv("DOSSIER_TELEMETRY", "off");
    // Runner concurrency still reads real configuration. These loopback values
    // cannot become a provider call; regenerateUnitJob receives MockProvider.
    vi.stubEnv("DOSSIER_AI_PROVIDER", "local");
    vi.stubEnv("DOSSIER_AI_URL", "http://127.0.0.1:9");
    vi.stubEnv("DOSSIER_AI_MODEL", "mock-model");
    vi.stubEnv("DOSSIER_AI_KEY", "");
    nonceCache().clear();

    const { createPrismaClient } = await import("@/lib/database");
    db = createPrismaClient(databaseURL);

    vi.doMock("@/lib/prisma", () => ({ prisma: db }));
    const provider: { current: unknown } = { current: undefined };
    vi.doMock("@/lib/ai", async (importOriginal) => ({
      ...(await importOriginal<typeof import("@/lib/ai")>()),
      getAiProvider: async () => provider.current,
    }));

    const captures: Capture[] = [];
    let providerCalls = 0;
    let awaitingFinish = false;
    let routeErrors = 0;
    let stopping = false;

    const state = (): HelperState => ({
      providerCalls,
      awaitingFinish,
      pendingGates: [...gates.values()].filter((gate) => !gate.released).length,
      activeRequests,
      captureCount: captures.length,
      routeErrors,
      stopping,
    });
    const release = (call: number, mode: "success" | "failure"): boolean => {
      const gate = gates.get(call);
      if (!gate || gate.released) return false;
      gate.mode = mode;
      gate.release();
      return true;
    };
    const releaseAll = (mode: "success" | "failure"): number => {
      let released = 0;
      for (const call of gates.keys()) {
        if (release(call, mode)) released++;
      }
      return released;
    };

    const { MockProvider } = await import("@/lib/ai/providers/mock");
    provider.current = new MockProvider({
      timeoutMs: 30_000,
      reply: async () => {
        const call = ++providerCalls;
        const gate = deferredGate();
        gates.set(call, gate);
        await gate.promise;
        if (gate.mode === "failure" || call !== 1) throw new Error(PROVIDER_SECRET);
        return { text: REWRITTEN_TEXT };
      },
    });

    if (process.env.DOSSIER_REGENERATION_JOURNEY_PAUSE_FINISH === "true") {
      // Never hold an open database transaction across the process kill.
      vi.doMock("@/lib/jobs/mobile-attempt", async (importOriginal) => {
        const actual = await importOriginal<typeof import("@/lib/jobs/mobile-attempt")>();
        return {
          ...actual,
          completeMobile: async (...args: Parameters<typeof actual.completeMobile>) => {
            awaitingFinish = true;
            await stopped;
            return actual.completeMobile(...args);
          },
        };
      });
    }
    const { POST } = await import("@/app/api/internal/mobile/v1/unit-regeneration/route");
    const { POST: changeDocument } = await import("@/app/api/internal/mobile/v1/document-change/route");
    const { createPersonalToken } = await import("@/lib/connector/personal-tokens");

    const resumePath = process.env.DOSSIER_REGENERATION_JOURNEY_RESUME;
    const previous: ReadyFixture | undefined = resumePath ? JSON.parse(await readFile(resumePath, "utf8")) : undefined;
    if (previous) {
      // Same startup recovery entry point as instrumentation.ts, before listening.
      const { recoverInterruptedJobs } = await import("@/lib/jobs/runner");
      if (await recoverInterruptedJobs() !== 1) throw new Error("expected one interrupted job");
    }
    if (!previous) {
      const { seedBuiltIns } = await import("../../prisma/seed/built-ins");
      await seedBuiltIns(db);
    }
    if (!previous) await db.profile.create({
      data: {
        id: PROFILE_ID,
        name: "Mixed journey",
        sort: 100,
        headline: "Product designer",
        summary: ORIGINAL_TEXT,
      },
    });
    const application = previous ? await db.application.findUniqueOrThrow({
      where: { id: APPLICATION_ID }, include: { documents: true },
    }) : await db.application.create({
      data: {
        id: APPLICATION_ID,
        profileId: PROFILE_ID,
        title: "Mixed journey application",
        company: "Example Co",
        role: "Product designer",
        language: "English",
        postingText: "",
        documents: {
          create: {
            id: DOCUMENT_ID,
            kind: "RESUME",
            units: ORIGINAL_UNITS,
            updatedAt: new Date(Date.now() - 60_000),
          },
        },
      },
      include: { documents: true },
    });
    const document = application.documents[0];
    if (!previous) await db.emailMessage.create({ data: {
      id: "reply-1", applicationId: APPLICATION_ID, gmailId: "gmail-1", threadId: "thread-1",
      subject: "Interview", fromAddress: "hiring@example.test", direction: "INCOMING", sentAt: new Date(),
    } });
    if (!document) throw new Error("seed document missing");
    const writer = previous ? { token: previous.token, view: { id: previous.tokenId } }
      : await createPersonalToken({ name: "Mixed journey writer", readOnly: false, expiry: null });

    const controlPath = `/__mixed-regeneration-${randomBytes(18).toString("base64url")}/`;
    const readyFixture = (origin: string): ReadyFixture => ({
      origin,
      controlPath,
      profileId: PROFILE_ID,
      applicationId: APPLICATION_ID,
      documentId: DOCUMENT_ID,
      kind: "RESUME",
      unitId: UNIT_ID,
      otherUnitId: OTHER_UNIT_ID,
      unitLabel: UNIT_LABEL,
      originalRevision: previous?.originalRevision ?? document.updatedAt.toISOString(),
      originalUnits: ORIGINAL_UNITS,
      rewrittenText: REWRITTEN_TEXT,
      promptVersion: PROMPT_VERSION,
      token: writer.token,
      tokenId: writer.view.id,
    });
    if (process.env.DOSSIER_REGENERATION_JOURNEY_SEED_ONLY === "true") {
      // Full-stack tests reuse this fixture without opening the direct-route listener.
      await writeAtomic(readyPath, readyFixture("http://127.0.0.1:1"));
      return;
    }
    server = createServer((request, response) => {
      void (async () => {
        if (!loopback(request)) {
          json(response, 404, { error: "not found" });
          return;
        }
        const url = new URL(request.url ?? "/", "http://127.0.0.1");
        if (url.pathname.startsWith(controlPath)) {
          const action = url.pathname.slice(controlPath.length);
          if (request.method === "GET" && action === "state") {
            json(response, 200, state());
            return;
          }
          if (request.method === "GET" && action === "captures") {
            json(response, 200, { captures });
            return;
          }
          if (request.method === "POST" && action === "release") {
            const body = await readBody(request);
            const input = JSON.parse(body.toString("utf8")) as { call?: number; mode?: "success" | "failure"; all?: boolean };
            if (input.all === true) {
              json(response, 200, { released: releaseAll(input.mode === "success" ? "success" : "failure") });
              return;
            }
            if (typeof input.call !== "number" || !release(input.call, input.mode === "success" ? "success" : "failure")) {
              json(response, 409, { error: "gate is not pending" });
              return;
            }
            json(response, 200, { released: 1 });
            return;
          }
          if (request.method === "POST" && action === "shutdown") {
            stopping = true;
            response.once("finish", stopHelper);
            response.writeHead(204, NO_STORE);
            response.end();
            return;
          }
          json(response, 404, { error: "not found" });
          return;
        }

        if (stopping || ![INTERNAL_PATH, DOCUMENT_PATH].includes(url.pathname) || request.method !== "POST") {
          json(response, stopping ? 503 : 404, { error: "not found" });
          return;
        }

        activeRequests++;
        try {
          const body = await readBody(request);
          captures.push({
            sequence: captures.length + 1,
            method: request.method,
            path: url.pathname,
            rawQuery: url.search,
            rawBody: body.toString("base64"),
            contentType: rawHeader(request, "content-type"),
            authorizationPresent: Boolean(rawHeader(request, "authorization")),
            cookiePresent: Boolean(rawHeader(request, "cookie")),
            timestamp: rawHeader(request, "x-dossier-internal-timestamp"),
            nonce: rawHeader(request, "x-dossier-internal-nonce"),
            signature: rawHeader(request, "x-dossier-internal-signature"),
          });
          const origin = `http://127.0.0.1:${(server!.address() as AddressInfo).port}`;
          const handler = url.pathname === DOCUMENT_PATH ? changeDocument : POST;
          const actual = await handler(new Request(`${origin}${request.url ?? INTERNAL_PATH}`, {
            method: request.method,
            headers: requestHeaders(request),
            body: new Uint8Array(body),
          }));
          const responseBody = Buffer.from(await actual.arrayBuffer());
          for (const [name, value] of actual.headers) response.setHeader(name, value);
          response.writeHead(actual.status);
          response.end(responseBody);
        } catch {
          // Do not log request bodies, credentials, document text or provider
          // errors. Go receives only a fixed failure and a count for diagnosis.
          routeErrors++;
          if (!response.headersSent) json(response, 500, { error: "helper request failed" });
          else response.end();
        } finally {
          activeRequests--;
        }
      })().catch(() => {
        routeErrors++;
        if (!response.headersSent) json(response, 500, { error: "helper request failed" });
        else response.end();
      });
    });
    await new Promise<void>((resolve, reject) => {
      server!.once("error", reject);
      server!.listen(0, "127.0.0.1", () => {
        server!.off("error", reject);
        resolve();
      });
    });
    const origin = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
    await writeAtomic(readyPath, readyFixture(origin));

    await stopped;
  } finally {
    // Cleanup is bounded and observable. No raw caught error is written to the
    // marker or logs; each entry is only a fixed stage name.
    try {
      if (db) {
        await vi.waitFor(async () => {
          // A failed Go assertion must not leave a provider gate or runner write
          // behind. Normal shutdown reaches this with every gate already used.
          for (const gate of gates.values()) {
            gate.mode = "failure";
            gate.release();
          }
          const unfinished = await db!.job.count({ where: { status: { in: ["QUEUED", "RUNNING"] } } });
          marker.unfinishedJobs = unfinished;
          marker.activeRequests = activeRequests;
          if (unfinished !== 0 || activeRequests !== 0) throw new Error("work still draining");
        }, { timeout: 10_000, interval: 20 });
      }
    } catch {
      marker.errors.push("drain");
    }

    try {
      marker.listenerClosed = await closeListener(server);
      if (!marker.listenerClosed) marker.errors.push("listener");
    } catch {
      marker.errors.push("listener");
    }
    if (db) {
      try {
        await db.$disconnect();
        marker.prismaDisconnected = true;
      } catch {
        marker.errors.push("prisma");
      }
    } else {
      marker.prismaDisconnected = true;
    }

    failStage("environment", () => vi.unstubAllEnvs());
    marker.environmentRestored = !marker.errors.includes("environment");
    failStage("mocks", () => {
      vi.doUnmock("@/lib/prisma");
      vi.doUnmock("@/lib/ai");
      vi.doUnmock("@/lib/jobs/mobile-attempt");
      vi.restoreAllMocks();
    });
    marker.mocksRestored = !marker.errors.includes("mocks");
    failStage("timers", () => vi.useRealTimers());
    marker.timersRestored = !marker.errors.includes("timers");
    failStage("nonces", () => nonceCache().clear());
    marker.nonceCacheCleared = nonceCache().size === 0 && !marker.errors.includes("nonces");
    marker.activeRequests = activeRequests;
    await writeAtomic(cleanupPath, marker).catch(() => undefined);
  }
}, 180_000);
