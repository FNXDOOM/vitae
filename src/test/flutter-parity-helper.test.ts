import { expect, it, vi } from "vitest";

// Only the Go harness supplies this migrated, disposable database.
const url = process.env.VITAE_FLUTTER_TEST_DB;
it.skipIf(!url)("reads native changes in the web app and compares manual tracking", async () => {
  const profileId = process.env.VITAE_FLUTTER_TEST_PROFILE!;
  const id = process.env.VITAE_FLUTTER_TEST_APPLICATION!;
  expect(profileId).toBe("mixed-journey-profile");
  expect(id).toBe("mixed-journey-application");
  vi.stubEnv("DATABASE_URL", url!);
  const { createPrismaClient } = await import("@/lib/database");
  const db = createPrismaClient(url!);
  vi.doMock("@/lib/prisma", () => ({ prisma: db }));
  try {
    const { loadApplication, loadDocuments } = await import("@/lib/application-documents");
    const { loadConversation } = await import("@/lib/google/inbox-data");
    const { createTrackedApplication } = await import("@/lib/application-create");
    const { listLibrary } = await import("@/lib/library");
    const { DEFAULT_FILTERS } = await import("@/lib/job-search/search");
    const library = await listLibrary({ ...DEFAULT_FILTERS, fits: profileId, show: "applied" });
    const linked = library.postings.find((p) => p.company === "Harbor Studio")!;
    const sent = await loadDocuments(linked.state.applicationId!);
    expect(sent.application).toMatchObject({ profileId, status: "SENT", sentVia: "PORTAL" });
    expect(sent.ownCopy).toBe("sent");
    expect(sent.letter?.units.map((unit) => unit.text)).toContain("I design accessible products.");
    const original = await loadApplication(id);
    expect(original.interviews).toMatchObject([{ id: "native-round", prep: [{ text: "Review portfolio", done: true }] }]);
    expect(await loadConversation(id)).toMatchObject([{ id: "reply-1", replyDraft: "Tuesday works.", handled: false }]);

    const tracked = await db.application.findMany({ where: { profileId, company: "Native Tracking" } });
    expect(tracked).toHaveLength(1);
    const outcome = async (key: string) => {
      const row = await loadApplication(key);
      return {
        profileId: row.profileId, title: row.title, role: row.role, company: row.company,
        postingUrl: row.postingUrl, postingText: row.postingText, deadline: row.deadline,
        status: row.status, sentAt: row.sentAt, sentVia: row.sentVia, furthestStage: row.furthestStage,
        notes: row.notes.map((n) => n.body), events: row.events.map(({ to, at }) => ({ to, at })),
        documents: row.documents.length, messages: row.messages.length,
      };
    };
    const webId = await createTrackedApplication({
      profileId, company: "Native Tracking", role: "Engineer", posting: "", postingUrl: "",
      status: "SENT", sentOn: "2025-01-01", note: "Follow up soon",
    });
    expect(await outcome(tracked[0].id)).toEqual(await outcome(webId));
  } finally {
    await db.$disconnect();
  }
});
