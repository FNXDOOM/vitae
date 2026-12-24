import { afterAll, beforeEach, describe, expect, it, vi } from "vitest";
import { z } from "zod";

import { AiError } from "@/lib/ai/errors";
import { createTestClient, resetDatabase } from "@/test/db";

import { cancelApplicationJobs, cancelJob, defineJob, enqueueJob, getJob, OUTCOME_UNKNOWN, recoverInterruptedJobs, retryJob, startJob, subscribeJob } from "./runner";

const db = vi.hoisted(() => ({ client: undefined as ReturnType<typeof createTestClient> | undefined }));
vi.mock("@/lib/prisma", async () => {
  const { createTestClient } = await import("@/test/db");
  db.client = createTestClient();
  return { prisma: db.client };
});
const ai = vi.hoisted(() => ({ provider: "LOCAL" }));
vi.mock("@/lib/ai/config", () => ({ loadAiConfig: async () => ({ provider: ai.provider }) }));
vi.spyOn(console, "error").mockImplementation(() => {});
vi.spyOn(console, "warn").mockImplementation(() => {});

const prisma = () => db.client!;

/** Waits until `check` passes, for work that runs in the background. */
async function eventually(check: () => Promise<void>, timeout = 3000) {
  const started = Date.now();
  for (;;) {
    try {
      return await check();
    } catch (error) {
      if (Date.now() - started > timeout) throw error;
      await new Promise((resolve) => setTimeout(resolve, 20));
    }
  }
}
const status = async (id: string) => expect((await getJob(id))?.status);

// A job whose run waits until the test lets it go.
const gates = new Map<string, () => void>();
const gated = defineJob({
  type: "test-gated",
  input: z.object({
    name: z.string(),
    fail: z.enum(["no", "error", "ai"]).default("no"),
    mobileScope: z.object({ profileId: z.string(), tokenId: z.string(), documentRevision: z.string() }).optional(),
  }),
  result: z.object({ greeting: z.string() }),
  async run({ name, fail }, { step, signal }) {
    await step("Waiting");
    await new Promise<void>((resolve, reject) => {
      // Cancelled while reporting its step: the abort event has already fired.
      if (signal.aborted) return reject(signal.reason);
      gates.set(name, resolve);
      signal.addEventListener("abort", () => reject(signal.reason));
    });
    await step("Greeting");
    if (fail === "error") throw new Error("database exploded: secret details");
    if (fail === "ai") throw AiError.of("unreachable", "ECONNREFUSED");
    return { greeting: `Hello, ${name}` };
  },
});
const release = async (name: string, id?: string) => {
  try {
    await eventually(async () => {
      const open = gates.get(name);
      expect(open).toBeDefined();
      gates.delete(name);
      open!();
    }, 10_000);
  } catch {
    const job = id ? await getJob(id) : null;
    const state = job ? `${job.status}${job.error ? `: ${job.error}` : ""}` : "unavailable";
    throw new Error(`Gate "${name}" did not open; job ${id ?? "unknown"} is ${state}; open gates: ${[...gates.keys()].join(", ") || "none"}.`);
  }
};

beforeEach(async () => {
  await resetDatabase(prisma());
  ai.provider = "LOCAL";
});
afterAll(() => prisma().$disconnect());

describe("the job runner", () => {
  it("requires a new request after a stale source failure", async () => {
    const job = await prisma().job.create({ data: {
      type: "refine", input: {}, status: "FAILED", error: AiError.of("stale").message,
    } });
    expect(await retryJob(job.id)).toBe(false);
    (await status(job.id)).toBe("FAILED");
  });

  it.each(["rollback", "lost-ack"] as const)("commits the job with its data: %s", async (failure) => {
    const job = defineJob({
      type: `test-atomic-${failure}`,
      input: z.object({}),
      result: z.object({ saved: z.boolean() }),
      async run(_, { completeInTransaction }) {
        await prisma().$transaction(async (tx) => {
          await tx.application.create({ data: { id: "atomic-app" } });
          await completeInTransaction!(tx, { saved: true });
          if (failure === "rollback") throw new Error("transaction failed");
        });
        throw new Error("lost acknowledgement");
      },
    });
    const id = await startJob(job, {});
    // The first queue item also imports all production job definitions.
    await eventually(async () => (await status(id)).toBe(failure === "rollback" ? "FAILED" : "DONE"), 10_000);
    expect(await prisma().application.count({ where: { id: "atomic-app" } })).toBe(failure === "rollback" ? 0 : 1);
    if (failure === "lost-ack") {
      expect(await getJob(id)).toMatchObject({ status: "DONE", result: { saved: true }, error: null });
      expect(await retryJob(id)).toBe(false);
      expect(await recoverInterruptedJobs()).toBe(0);
    }
  });

  it("runs a job in the background with named steps and keeps its result (E6-7)", async () => {
    const seen: string[] = [];
    const id = await startJob(gated, { name: "Jane", fail: "no" }, { key: "application:1" });
    const stop = subscribeJob(id, (job) => seen.push(`${job.status}${job.step ? ` · ${job.step}` : ""}`));
    await eventually(async () => (await status(id)).toBe("RUNNING"));
    await release("Jane", id);
    await eventually(async () => (await status(id)).toBe("DONE"));
    stop();
    expect(await getJob(id)).toMatchObject({ step: "Greeting", error: null, result: { greeting: "Hello, Jane" } });
    expect(seen).toContain("RUNNING · Waiting");
    expect(seen.at(-1)).toBe("DONE · Greeting");
    const row = await prisma().job.findUniqueOrThrow({ where: { id } });
    expect(row).toMatchObject({ type: "test-gated", key: "application:1", input: { name: "Jane", fail: "no" } });
    expect(row.startedAt).not.toBeNull();
    expect(row.finishedAt).not.toBeNull();
  });

  it("saves a result whose text holds a NUL character, which PostgreSQL's jsonb refuses", async () => {
    const nul = defineJob({
      type: "test-nul",
      input: z.object({}),
      result: z.object({
        text: z.string(),
        list: z.array(z.string()),
        nested: z.object({ deep: z.array(z.object({ note: z.string().nullable(), count: z.number() })) }),
      }),
      run: async () => ({
        text: "a\u0000b",
        list: ["\u0000", "c\\u0000d"],
        nested: { deep: [{ note: "x\u0000", count: 2 }, { note: null, count: 0 }] },
      }),
    });
    const id = await startJob(nul, {});
    await eventually(async () => (await status(id)).toBe("DONE"));
    // A literal backslash-u-0-0-0-0 in the text is not a NUL and stays; null and numbers are untouched.
    expect((await getJob(id))?.result).toEqual({
      text: "ab",
      list: ["", "c\\u0000d"],
      nested: { deep: [{ note: "x", count: 2 }, { note: null, count: 0 }] },
    });
  });

  it("checks a result's schema on the text without its NUL characters", async () => {
    const lone = defineJob({
      type: "test-nul-lone",
      input: z.object({}),
      result: z.object({ text: z.string().min(1) }),
      run: async () => ({ text: "\u0000" }),
    });
    const id = await startJob(lone, {});
    await eventually(async () => (await status(id)).toBe("FAILED"));
  });

  it("keeps AI errors' plain words and hides everything else", async () => {
    const ai = await startJob(gated, { name: "Ai", fail: "ai" });
    const other = await startJob(gated, { name: "Other", fail: "error" });
    await release("Ai");
    await eventually(async () => (await status(ai)).toBe("FAILED"));
    await release("Other");
    await eventually(async () => (await status(other)).toBe("FAILED"));
    expect((await getJob(ai))?.error).toBe("Couldn't reach the server. Check the address and that it's running.");
    expect((await getJob(other))?.error).toBe("Something went wrong while working on this. Try again.");
     // The kind and the server's status for the log, which the page leaves out (public issue 128).
    expect(console.warn).toHaveBeenCalledWith(`[job ${ai}] test-gated failed: AI unreachable (ECONNREFUSED)`);
  });

  it("retries a failed job as the same job, without a duplicate", async () => {
    const id = await startJob(gated, { name: "Retry", fail: "ai" });
    await release("Retry");
    await eventually(async () => (await status(id)).toBe("FAILED"));
    expect(await retryJob(id)).toBe(true);
    await eventually(async () => (await status(id)).toBe("RUNNING"));
    expect(await retryJob(id)).toBe(false);
    await release("Retry");
    await eventually(async () => (await status(id)).toBe("FAILED"));
    expect(await prisma().job.count()).toBe(1);
  });

  it("runs one job at a time for a local model, more for hosted ones", async () => {
    const first = await startJob(gated, { name: "First", fail: "no" });
    const second = await startJob(gated, { name: "Second", fail: "no" });
    await eventually(async () => (await status(first)).toBe("RUNNING"));
    await new Promise((resolve) => setTimeout(resolve, 100));
    (await status(second)).toBe("QUEUED");
    await release("First");
    await eventually(async () => (await status(second)).toBe("RUNNING"));
    await release("Second");
    await eventually(async () => (await status(second)).toBe("DONE"));

    ai.provider = "ANTHROPIC";
    const a = await startJob(gated, { name: "A", fail: "no" });
    const b = await startJob(gated, { name: "B", fail: "no" });
    await eventually(async () => {
      (await status(a)).toBe("RUNNING");
      (await status(b)).toBe("RUNNING");
    });
    await release("A");
    await release("B");
    await eventually(async () => (await status(b)).toBe("DONE"));
  });

  it("cancels an application's unfinished jobs, and only those", async () => {
    await prisma().application.createMany({ data: [{ id: "app-1" }, { id: "app-2" }] });
    const running = await startJob(gated, { name: "Mine", fail: "no" }, { applicationId: "app-1" });
    const queued = await startJob(gated, { name: "Mine too", fail: "no" }, { applicationId: "app-1" });
    const other = await startJob(gated, { name: "Theirs", fail: "no" }, { applicationId: "app-2" });
    await eventually(async () => (await status(running)).toBe("RUNNING"));
    await cancelApplicationJobs("app-1");
    await eventually(async () => {
      expect(await getJob(running)).toMatchObject({ status: "FAILED", error: "Cancelled." });
      expect(await getJob(queued)).toMatchObject({ status: "FAILED", error: "Cancelled." });
    });
    expect(await prisma().job.findUniqueOrThrow({ where: { id: other } })).toMatchObject({ applicationId: "app-2" });
    await eventually(async () => (await status(other)).toBe("RUNNING"));
    await release("Theirs");
    await eventually(async () => (await status(other)).toBe("DONE"));
  });

  it("ends a job deleted while it runs without an error", async () => {
    const id = await startJob(gated, { name: "Deleted", fail: "no" });
    await eventually(async () => (await status(id)).toBe("RUNNING"));
    // RUNNING is claimed before the handler loads and starts; delete only once the handler is actually waiting.
    await eventually(async () => expect(gates.has("Deleted")).toBe(true));
    vi.mocked(console.error).mockClear();
    await prisma().job.delete({ where: { id } });
    await release("Deleted");
    await new Promise((resolve) => setTimeout(resolve, 100));
    expect(console.error).not.toHaveBeenCalled();
  });

  it("cancels a running or a queued job", async () => {
    const running = await startJob(gated, { name: "Running", fail: "no" });
    const queued = await startJob(gated, { name: "Queued", fail: "no" });
    await eventually(async () => (await status(running)).toBe("RUNNING"));
    await cancelJob(queued);
    await cancelJob(running);
    await eventually(async () => {
      expect(await getJob(running)).toMatchObject({ status: "FAILED", error: "Cancelled." });
      expect(await getJob(queued)).toMatchObject({ status: "FAILED", error: "Cancelled." });
    });
  });

  it("marks jobs a previous process left unfinished as failed, so they can be retried", async () => {
    await prisma().job.createMany({
      data: [
        { type: "test-gated", status: "RUNNING", input: {} },
        { type: "test-gated", status: "QUEUED", input: {} },
        { type: "test-gated", status: "DONE", input: {} },
      ],
    });
    expect(await recoverInterruptedJobs()).toBe(2);
    expect(await prisma().job.count({ where: { status: "FAILED", error: "Vitae restarted before this finished. Try again." } })).toBe(2);
  });

  it("does not run a delayed queue entry after another worker claimed the job", async () => {
    let calls = 0;
    const claimed = defineJob({
      type: "test-already-claimed",
      input: z.object({}),
      result: z.object({ ok: z.boolean() }),
      run: async () => {
        calls++;
        return { ok: true };
      },
    });
    const job = await prisma().job.create({ data: { type: claimed.type, status: "RUNNING", input: {} } });
    const marker = defineJob({
      type: "test-after-claimed",
      input: z.object({}),
      result: z.object({ ok: z.boolean() }),
      run: async () => ({ ok: true }),
    });

    enqueueJob(claimed, job.id);
    const after = await startJob(marker, {});
    // The local limit runs the marker only after the delayed claim has returned.
    await eventually(async () => (await status(after)).toBe("DONE"));

    expect(calls).toBe(0);
    expect(await prisma().job.findUniqueOrThrow({ where: { id: job.id } })).toMatchObject({ status: "RUNNING" });
  });

  it("quarantines a legacy queued mobile job without proof of provider state", async () => {
    const job = await prisma().job.create({
      data: {
        type: gated.type,
        status: "QUEUED",
        input: {
          name: "Mobile queued",
          fail: "no",
          mobileScope: { profileId: "profile-1", tokenId: "token-1", documentRevision: "2026-12-20T10:15:30.123Z" },
        },
      },
    });

    expect(await recoverInterruptedJobs()).toBe(1);
    expect(await getJob(job.id)).toMatchObject({ status: "FAILED", error: OUTCOME_UNKNOWN });
    expect(await retryJob(job.id)).toBe(false);
  });

  it("quarantines a mobile-scoped job interrupted while running and refuses to retry it", async () => {
    const job = await prisma().job.create({
      data: {
        type: gated.type,
        status: "RUNNING",
        input: {
          name: "Mobile running",
          fail: "no",
          mobileScope: { profileId: "profile-1", tokenId: "token-1", documentRevision: "2026-12-20T10:15:30.123Z" },
        },
      },
    });

    expect(await recoverInterruptedJobs()).toBe(1);
    expect(await prisma().job.findUniqueOrThrow({ where: { id: job.id } })).toMatchObject({
      status: "FAILED",
      error: OUTCOME_UNKNOWN,
      finishedAt: expect.any(Date),
    });
    expect(await retryJob(job.id)).toBe(false);
    expect(await getJob(job.id)).toMatchObject({ status: "FAILED", error: OUTCOME_UNKNOWN });
  });

  it("never executes a mobile queue entry without an attempt", async () => {
    const id = await startJob(gated, {
      name: "Mobile AI",
      fail: "ai",
      mobileScope: { profileId: "profile-1", tokenId: "token-1", documentRevision: "2026-12-20T10:15:30.123Z" },
    });
    await eventually(async () => (await status(id)).toBe("FAILED"));
    expect(gates.has("Mobile AI")).toBe(false);

    expect(await getJob(id)).toMatchObject({ status: "FAILED", error: OUTCOME_UNKNOWN });
    expect(await retryJob(id)).toBe(false);
  });

  it("quarantines a cancelled legacy mobile entry even before claim", async () => {
    const mobileScope = { profileId: "profile-1", tokenId: "token-1", documentRevision: "2026-12-20T10:15:30.123Z" };
    const running = await startJob(gated, { name: "Mobile cancel running", fail: "no" });
    const queued = await startJob(gated, { name: "Mobile cancel queued", fail: "no", mobileScope });
    await eventually(async () => (await status(running)).toBe("RUNNING"));
    await eventually(async () => expect(gates.has("Mobile cancel running")).toBe(true));

    await cancelJob(queued);
    await cancelJob(running);
    await eventually(async () => {
      expect(await getJob(running)).toMatchObject({ status: "FAILED", error: "Cancelled." });
      expect(await getJob(queued)).toMatchObject({ status: "FAILED", error: OUTCOME_UNKNOWN });
    });
    expect(await retryJob(queued)).toBe(false);
  });

  it("refuses a retry when the error changes after the read", async () => {
    const job = await prisma().job.create({
      data: {
        type: "test-retry-race",
        status: "FAILED",
        error: null,
        input: {
          name: "Retry race",
          fail: "no",
        },
      },
    });
    const updateMany = prisma().job.updateMany.bind(prisma().job);
    const spy = vi.spyOn(prisma().job, "updateMany").mockImplementationOnce((args) => {
      const raced = async () => {
        await prisma().job.update({ where: { id: job.id }, data: { error: OUTCOME_UNKNOWN } });
        return updateMany(args);
      };
      return raced() as unknown as ReturnType<typeof updateMany>;
    });

    try {
      expect(await retryJob(job.id)).toBe(false);
      expect(spy).toHaveBeenCalledWith(expect.objectContaining({ where: { id: job.id, status: "FAILED", error: null } }));
    } finally {
      spy.mockRestore();
    }
    expect(await prisma().job.findUniqueOrThrow({ where: { id: job.id } })).toMatchObject({ status: "FAILED", error: OUTCOME_UNKNOWN });
  });
});
