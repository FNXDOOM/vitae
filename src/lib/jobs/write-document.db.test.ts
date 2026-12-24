import { afterAll, beforeEach, describe, expect, it, vi } from "vitest";

import { MockProvider } from "@/lib/ai/providers/mock";
import { demoProfile } from "@/lib/demo-profile";
import { createTestClient, resetDatabase, testsUseSqlite } from "@/test/db";

import { writeDocumentJob } from "./write-document";

const db = vi.hoisted(() => ({ client: undefined as ReturnType<typeof createTestClient> | undefined }));
vi.mock("@/lib/prisma", async () => {
  const { createTestClient } = await import("@/test/db");
  db.client = createTestClient();
  return { prisma: db.client };
});
const provider = vi.hoisted(() => ({ current: undefined as unknown }));
vi.mock("@/lib/ai", () => ({ getAiProvider: async () => provider.current }));
// The guidance the user changed (E39), which a test sets; none, as a rule.
const changed = vi.hoisted(() => ({ guidance: undefined as Record<string, string> | undefined }));
vi.mock("@/lib/ai/task-options", () => ({ loadTaskOptions: async () => ({ creativity: "BALANCED", strict: true, language: null, guidance: changed.guidance }) }));
// The profile and its settings, which a test can change; the demo profile and no caps, as a rule.
const own = vi.hoisted(() => ({ profile: undefined as unknown, settings: {} as Record<string, unknown> }));
vi.mock("@/lib/profile-data", async () => {
  const { demoProfile } = await import("@/lib/demo-profile");
  return { loadProfile: async () => own.profile ?? demoProfile(), loadFactTexts: async () => ["Relocating in January."] };
});
vi.mock("@/lib/settings-data", () => ({
  loadSettings: async () => ({ dateFormat: "DAY_MONTH_YEAR", docLanguage: null }),
}));
vi.mock("@/lib/profiles", () => ({
  loadProfileSettings: async () => ({ resumeSections: { order: [], off: [] }, skillOrder: "auto", baseThemeId: null, ...own.settings }),
}));
vi.mock("./runner", () => ({ defineJob: <T,>(definition: T) => definition }));

const prisma = () => db.client!;
const context = { id: "test-job", step: async () => {}, signal: new AbortController().signal };

beforeEach(async () => {
  changed.guidance = undefined;
  own.profile = undefined;
  own.settings = {};
  await resetDatabase(prisma());
  await prisma().application.create({
    data: {
      id: "app-1",
      company: "Ledgerly",
      role: "Designer",
      location: "Amsterdam",
      language: "English",
      postingText: "Ledgerly is hiring a Designer in Amsterdam.",
      // Created with the resume only (#367).
      documents: { create: [{ kind: "RESUME", units: [{ id: "summary", label: "Summary", text: "Designer." }] }] },
    },
  });
  provider.current = new MockProvider({
    reply: () => ({ recipient: "Ledgerly · Hiring team\nAmsterdam", greeting: "Dear Ledgerly team,", paragraphs: [{ label: "Opening", text: "I'd love to join Ledgerly." }], signOff: "Warm regards," }),
  });
});
afterAll(() => prisma().$disconnect());

describe("writeDocumentJob (#367)", () => {
  it("rejects a resume if the skill ordering preference changes during tailoring", async () => {
    await prisma().document.deleteMany({ where: { applicationId: "app-1" } });
    const mock = new MockProvider({ reply: () => {
      own.settings = { skillOrder: "manual" };
      return { summary: "Designer.", roles: [], projects: [], skills: [], education: [] };
    } });
    provider.current = mock;
    await expect(writeDocumentJob.run({ applicationId: "app-1", kind: "RESUME" }, context))
      .rejects.toMatchObject({ kind: "stale" });
    expect(mock.calls).toHaveLength(1);
    expect(await prisma().document.count()).toBe(0);
    expect(await prisma().documentVersion.count()).toBe(0);
  });

  it.skipIf(testsUseSqlite())("keeps fact inserts and profile edits out until the letter commits", async () => {
    const insert = () => prisma().$transaction(async (tx) => {
      await tx.$executeRaw`SET LOCAL lock_timeout = '200ms'`;
      await tx.$executeRaw`INSERT INTO "Fact" (id, text, "updatedAt") VALUES ('late', 'New fact', NOW())`;
    });
    const edit = () => prisma().$transaction(async (tx) => {
      await tx.$executeRaw`SET LOCAL lock_timeout = '200ms'`;
      await tx.$executeRaw`UPDATE "Profile" SET headline = 'New headline'`;
    });
    let checked = false;
    await writeDocumentJob.run({ applicationId: "app-1", kind: "COVER_LETTER" }, {
      ...context,
      completeInTransaction: async () => {
        for (const write of [insert, edit]) {
          await expect(write()).rejects.toMatchObject({ meta: { driverAdapterError: { cause: { originalCode: "55P03" } } } });
        }
        checked = true;
      },
    });
    expect(checked).toBe(true);
    await insert();
    await edit();
    expect(await prisma().documentVersion.count()).toBe(1);
  });

  it.skipIf(testsUseSqlite())("rejects the save when a fact writer already holds the table", async () => {
    await prisma().$transaction(async (tx) => {
      await tx.fact.create({ data: { text: "Uncommitted" } });
      await expect(writeDocumentJob.run({ applicationId: "app-1", kind: "COVER_LETTER" }, context))
        .rejects.toMatchObject({ kind: "stale", retryable: false });
    });
    expect((provider.current as MockProvider).calls).toHaveLength(1);
    expect(await prisma().documentVersion.count()).toBe(0);
    expect(await prisma().document.count({ where: { kind: "COVER_LETTER" } })).toBe(0);
  });

  it("discards a letter written from a superseded live profile", async () => {
    const mock = new MockProvider({ reply: () => {
      const profile = demoProfile();
      own.profile = { ...profile, basics: { ...profile.basics, headline: "New headline" } };
      return { recipient: "Ledgerly", greeting: "Hello,", paragraphs: [{ label: "Opening", text: "Outdated." }], signOff: "Regards," };
    } });
    provider.current = mock;
    await expect(writeDocumentJob.run({ applicationId: "app-1", kind: "COVER_LETTER" }, context))
      .rejects.toMatchObject({ kind: "stale" });
    expect(mock.calls).toHaveLength(1);
    expect(await prisma().document.count({ where: { kind: "COVER_LETTER" } })).toBe(0);
    expect(await prisma().documentVersion.count()).toBe(0);
  });

  it("rejects a queued rewrite with a stale document revision before delegation", async () => {
    const letter = await prisma().document.create({ data: {
      applicationId: "app-1", kind: "COVER_LETTER", units: [],
    } });
    await expect(writeDocumentJob.run({
      applicationId: "app-1", kind: "COVER_LETTER", rewrite: true,
      original: { id: letter.id, revision: new Date(0).toISOString() },
    }, context)).rejects.toMatchObject({ kind: "stale", retryable: false });
    expect((provider.current as MockProvider).calls).toHaveLength(0);
  });

  it.each([false, true])("rolls back content, history and attribution on failed completion (rewrite=%s)", async (rewrite) => {
    if (rewrite) await prisma().document.create({ data: {
      applicationId: "app-1", kind: "COVER_LETTER", units: [], writtenWith: "original",
    } });
    const where = { applicationId_kind: { applicationId: "app-1", kind: "COVER_LETTER" as const } };
    const before = await prisma().document.findUnique({ where });
    await expect(writeDocumentJob.run({ applicationId: "app-1", kind: "COVER_LETTER", rewrite }, {
      ...context,
      completeInTransaction: async (tx, result) => {
        expect(result).toEqual({ applicationId: "app-1" });
        expect(await tx.document.findUniqueOrThrow({ where })).toMatchObject({ writtenWith: "write-cover-letter@8" });
        expect(await tx.documentVersion.count()).toBe(1);
        throw new Error("lost claim");
      },
    })).rejects.toThrow("lost claim");
    expect(await prisma().document.findUnique({ where })).toEqual(before);
    expect(await prisma().documentVersion.count()).toBe(0);
    expect((provider.current as MockProvider).calls).toHaveLength(1);
  });

  it("preserves an edit made while the provider rewrites the letter", async () => {
    const letter = await prisma().document.create({ data: {
      applicationId: "app-1", kind: "COVER_LETTER", units: [], writtenWith: "original",
    } });
    const edited = [{ id: "paragraph:1", label: "Opening", text: "Keep my wording." }];
    const mock = new MockProvider({ reply: async () => {
      await prisma().document.update({ where: { id: letter.id }, data: { units: edited } });
      return { recipient: "Ledgerly", greeting: "Hello,", paragraphs: [{ label: "Opening", text: "Rewritten." }], signOff: "Regards," };
    } });
    provider.current = mock;
    await expect(writeDocumentJob.run({ applicationId: "app-1", kind: "COVER_LETTER", rewrite: true }, context))
      .rejects.toMatchObject({ kind: "stale" });
    expect(mock.calls).toHaveLength(1);
    expect(await prisma().document.findUniqueOrThrow({ where: { id: letter.id }, include: { versions: true } }))
      .toMatchObject({ units: edited, writtenWith: "original", versions: [] });
  });

  it("does not create a missing letter from a superseded application", async () => {
    provider.current = new MockProvider({ reply: async () => {
      await prisma().application.update({ where: { id: "app-1" }, data: { language: "Dutch" } });
      return { recipient: "Ledgerly", greeting: "Hello,", paragraphs: [{ label: "Opening", text: "Outdated." }], signOff: "Regards," };
    } });
    await expect(writeDocumentJob.run({ applicationId: "app-1", kind: "COVER_LETTER" }, context))
      .rejects.toMatchObject({ kind: "stale" });
    expect(await prisma().document.count({ where: { kind: "COVER_LETTER" } })).toBe(0);
    expect(await prisma().documentVersion.count()).toBe(0);
  });

  it("writes the cover letter an application was created without, with its frame and a first version", async () => {
    await writeDocumentJob.run({ applicationId: "app-1", kind: "COVER_LETTER" }, context);
    const letter = await prisma().document.findUniqueOrThrow({ where: { applicationId_kind: { applicationId: "app-1", kind: "COVER_LETTER" } }, include: { versions: true } });
    expect(letter.writtenWith).toBe("write-cover-letter@8");
    expect((letter.units as { id: string }[]).map((unit) => unit.id)).toEqual(["sender", "date", "recipient", "greeting", "paragraph:1", "sign-off", "signature"]);
    expect(letter.versions.map((version) => [version.cause, version.writtenWith])).toEqual([["WRITTEN", "write-cover-letter@8"]]);
  });

  it("writes from the application's own copy of the profile once it has one (E36-4)", async () => {
    const { demoProfile } = await import("@/lib/demo-profile");
    const profile = demoProfile();
    const copy = { profile: { ...profile, photo: undefined, basics: { ...profile.basics, name: "Jane A. Doe" } }, edited: ["header"], added: [] };
    await prisma().application.update({ where: { id: "app-1" }, data: { frozen: copy } });
    await writeDocumentJob.run({ applicationId: "app-1", kind: "COVER_LETTER" }, context);
    const letter = await prisma().document.findUniqueOrThrow({ where: { applicationId_kind: { applicationId: "app-1", kind: "COVER_LETTER" } } });
    // The sender and the signature are the name as this application has it.
    expect((letter.units as { id: string; text: string }[]).find((unit) => unit.id === "signature")?.text).toBe("Jane A. Doe");
  });

  it("leaves a document that's there alone", async () => {
    const mock = new MockProvider({ reply: () => ({}) });
    provider.current = mock;
    await writeDocumentJob.run({ applicationId: "app-1", kind: "RESUME" }, context);
    expect(mock.calls).toHaveLength(0);
    expect(await prisma().document.count({ where: { applicationId: "app-1" } })).toBe(1);
  });

  it("writes the letter again over the one there, in its tone and language, as a version of its own (E30-9)", async () => {
    await prisma().document.create({ data: { applicationId: "app-1", kind: "COVER_LETTER", units: [{ id: "paragraph:1", label: "Opening", text: "Old letter." }] } });
    await prisma().application.update({ where: { id: "app-1" }, data: { tone: "FORMAL", language: "Dutch" } });
    const mock = new MockProvider({ reply: () => ({ recipient: "Ledgerly", greeting: "Beste team,", paragraphs: [{ label: "Opening", text: "Graag kom ik bij Ledgerly werken." }], signOff: "Met vriendelijke groet," }) });
    provider.current = mock;
    await writeDocumentJob.run({ applicationId: "app-1", kind: "COVER_LETTER", rewrite: true }, context);
    expect(mock.calls).toHaveLength(1);
    const letter = await prisma().document.findUniqueOrThrow({ where: { applicationId_kind: { applicationId: "app-1", kind: "COVER_LETTER" } }, include: { versions: true } });
    expect(JSON.stringify(letter.units)).toContain("Graag kom ik bij Ledgerly werken.");
    expect(letter.versions.map((version) => [version.cause, version.detail, version.writtenWith])).toEqual([["REGENERATED", "the letter, in Dutch and a formal tone", "write-cover-letter@8"]]);
  });

  it("says on the document and its version when the user's own guidance wrote the letter (E39-4)", async () => {
    // What the formal tone means is the user's; the letter is written in it.
    changed.guidance = { "tone:FORMAL": "Plain and respectful." };
    await prisma().document.create({ data: { applicationId: "app-1", kind: "COVER_LETTER", units: [{ id: "paragraph:1", label: "Opening", text: "Old letter." }], writtenWith: "write-cover-letter@8" } });
    await prisma().application.update({ where: { id: "app-1" }, data: { tone: "FORMAL" } });
    await writeDocumentJob.run({ applicationId: "app-1", kind: "COVER_LETTER", rewrite: true }, context);
    const letter = await prisma().document.findUniqueOrThrow({ where: { applicationId_kind: { applicationId: "app-1", kind: "COVER_LETTER" } }, include: { versions: true } });
    expect(letter.writtenWith).toBe("write-cover-letter@8+own");
    expect(letter.versions.map((version) => version.writtenWith)).toEqual(["write-cover-letter@8+own"]);

    // In a tone whose meaning is Vitae's own, nothing of the user's wrote it.
    await prisma().application.update({ where: { id: "app-1" }, data: { tone: "WARM" } });
    await writeDocumentJob.run({ applicationId: "app-1", kind: "COVER_LETTER", rewrite: true }, context);
    const again = await prisma().document.findUniqueOrThrow({ where: { applicationId_kind: { applicationId: "app-1", kind: "COVER_LETTER" } }, include: { versions: { orderBy: { createdAt: "asc" } } } });
    expect(again.writtenWith).toBe("write-cover-letter@8");
    expect(again.versions.map((version) => version.writtenWith)).toEqual(["write-cover-letter@8+own", "write-cover-letter@8"]);
  });

  it("chooses what goes on a resume written later, as a new application's does (E36-13)", async () => {
    const profile = demoProfile();
    const [tokens] = profile.projects;
    own.profile = {
      ...profile,
      projects: [{ ...tokens, id: "garden", name: "Allotment planner", bullets: "Planned crop rotation", skillIds: [] }, tokens, { ...tokens, id: "zine", name: "Photo zine", bullets: "Printed a zine", skillIds: [] }],
    };
    own.settings = { projectsOnResume: 1, sectionItemsOnResume: 5 };
    await prisma().document.deleteMany({ where: { applicationId: "app-1" } });
    await prisma().application.update({ where: { id: "app-1" }, data: { postingText: "Ledgerly is hiring a Designer for its design system and its design tokens." } });
    const mock = new MockProvider({ reply: () => ({ summary: "Designer.", roles: [], projects: [], skills: [], education: [] }) });
    provider.current = mock;
    await writeDocumentJob.run({ applicationId: "app-1", kind: "RESUME" }, context);

    const resume = await prisma().document.findUniqueOrThrow({ where: { applicationId_kind: { applicationId: "app-1", kind: "RESUME" } }, include: { versions: true } });
    expect((resume.units as { id: string }[]).map((unit) => unit.id).filter((id) => id.startsWith("project:"))).toEqual([`project:${tokens.id}`]);
    expect(resume.trimmed).toMatchObject([{ kind: "unit", lessRelevant: true, unit: { id: "project:garden" } }, { kind: "unit", lessRelevant: true, unit: { id: "project:zine" } }]);
    expect(resume.versions[0].state).toMatchObject({ trimmed: [{ unit: { id: "project:garden" } }, { unit: { id: "project:zine" } }] });
    expect(mock.calls[0].messages[0].content).not.toContain("Allotment planner");
  });
});
