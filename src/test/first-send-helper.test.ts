import { expect, it, vi } from "vitest";
import type { PrintPair } from "./document-browser";

// Only the Go integration fixture supplies these. Never fall back to DATABASE_URL.
const url = process.env.DOSSIER_FIRST_SEND_URL;
it.skipIf(!url)("compares Go first send with Prisma and undoes the Go event", async () => {
  const database = process.env.DOSSIER_FIRST_SEND_DB!;
  const id = new URL(url!).pathname.slice(1);
  vi.stubEnv("DATABASE_URL", database);
  const { createPrismaClient } = await import("@/lib/database");
  const db = createPrismaClient(database);
  vi.doMock("@/lib/prisma", () => ({ prisma: db }));
  try {
    const { changeOwnCopy, frozenDataForSend, frozenCopySchema } = await import("@/lib/frozen-copy");
    const { applyStatusChange, undoStatusChange } = await import("@/lib/status-changes");
    const { loadDocuments } = await import("@/lib/application-documents");
    const { followsLayout, hasSidebar, printCss, withoutSidebar } = await import("@/lib/themes");
    const { resumeContent, sectionsWithContent } = await import("@/lib/resume-content");
    const { inSidebar, shownSections, sectionHeading } = await import("@/lib/resume-sections");
    const { createElement } = await import("react");
    const { renderToStaticMarkup } = await import("react-dom/server");
    const { CoverLetterDocument } = await import("@/components/documents/cover-letter-document");
    const { plainUnit } = await import("@/components/documents/document-page");
    const { leftOutOf, defaultFrame, isFrameUnit } = await import("@/lib/letter-frame");
    const { documentLabels } = await import("@/lib/document-labels");
    const { TONES } = await import("@/lib/tones");
    const pairs: PrintPair[] = [];
    const browser = process.env.DOSSIER_TEST_DOCUMENT_BROWSER === "1";
    const checkLetter = (web: Awaited<ReturnType<typeof loadDocuments>>, parts: { id: string; text: string | null }[]) => {
      const { application, profile, settings, letterDate, letter } = web;
      const { company, location, tone, language } = application;
      const props = {
        company, location, tone, language, basics: profile.basics, date: letterDate,
        dateFormat: settings.dateFormat, theme: letter!.theme, paper: settings.paper,
        leftOut: leftOutOf(letter!.trimmed),
      };
      const ids: string[] = [];
      const expected = renderToStaticMarkup(createElement(CoverLetterDocument, {
        ...props, units: letter!.units,
        renderUnit: (unit) => {
          ids.push(unit.id);
          return plainUnit(unit);
        },
      }));
      expect(parts.map((part) => part.id)).toStrictEqual(ids);
      const defaults = defaultFrame({ ...props, labels: documentLabels(language) });
      const units = parts.map(({ id, text }) => {
        const saved = letter!.units.find((unit) => unit.id === id);
        expect(text).toBe(saved ? saved.text.trim() : id === "sign-off" ? TONES[tone].signOff : null);
        return { id, label: id, text: text ?? (isFrameUnit(id) ? defaults[id] : "") };
      });
      expect(renderToStaticMarkup(createElement(CoverLetterDocument, { ...props, units }))).toBe(expected);
      return units;
    };
    const resumeColumns = (web: Awaited<ReturnType<typeof loadDocuments>>) => {
      const { profile, sections, application, resume } = web;
      const theme = resume!.theme;
      const layout = followsLayout(application.followThemeLayout, theme) ? theme.layout : withoutSidebar(theme.layout);
      const content = resumeContent(profile, {
        units: resume!.units, includeReferences: web.includeReferences,
        entrySkills: sections.entrySkills ?? web.entrySkills, skillsOf: sections.skillsOf,
      });
      const order = shownSections(sections, sectionsWithContent(content));
      const sidebar = (key: string) => inSidebar(key, profile.customSections);
      const main = order.filter((key) => !sidebar(key));
      const side = order.filter(sidebar);
      const columns = hasSidebar(layout) ? (layout === "SPLIT_END" ? [main, side] : [side, main]) : order.length ? [order] : [];
      const rows: Record<string, { id: string; skills?: string[] }[]> = {
        experience: content.experience, volunteering: content.volunteering, projects: content.projects,
        education: content.education, certifications: content.certifications, publications: content.publications,
        references: content.references,
      };
      for (const section of content.customSections) rows[`custom:${section.id}`] = section.items;
      return columns.map((column) => column.map((key) => ({
        key, titleOverride: sectionHeading(sections, key, ""),
        entries: (rows[key] ?? []).map(({ id, skills }) => ({ id, skills: skills ?? [] })),
      })));
    };
    const compareLayouts = async (sample?: string) => {
      const web = await loadDocuments(id);
      for (const [kind, document] of [["RESUME", web.resume], ["COVER_LETTER", web.letter]] as const) {
        expect(document).not.toBeNull();
        const response = await fetch(`${url}/layout/${kind}`);
        expect(response.status).toBe(200);
        const { photo, ...profile } = web.profile;
        const visible = web.application.showPhoto ?? photo?.onResumes;
        const { standalone, ...render } = await response.json();
        const { parts, ...frame } = render.letter ?? {};
        const letterUnits = kind === "COVER_LETTER" ? checkLetter(web, parts) : undefined;
        expect({ ...render, letter: render.letter === null ? null : frame }).toStrictEqual({
          // Standalone output has no Next development badge to hide.
          printCss: printCss(document!.theme, web.settings.paper).split("\n").filter((rule) => !rule.includes("nextjs-portal")).join("\n"),
          layout: {
            theme: document!.theme, paper: web.settings.paper, dateFormat: web.settings.dateFormat,
            sections: web.sections, ownSections: web.ownSections, ownCopy: web.ownCopy,
            includeReferences: web.includeReferences, entrySkills: web.entrySkills,
          },
          profile, photo: kind === "RESUME" && visible ? photo?.src ?? null : null,
          language: web.application.language,
          followThemeLayout: kind === "RESUME" ? followsLayout(web.application.followThemeLayout, document!.theme) : null,
          letter: kind === "COVER_LETTER" ? {
            company: web.application.company, location: web.application.location, tone: web.application.tone,
            date: web.letterDate.toISOString().slice(0, 10),
          } : null,
          units: document!.units, trimmed: document!.trimmed ?? null,
          ...(kind === "RESUME" ? { resumeColumns: resumeColumns(web) } : {}),
        });
        if (browser && sample) {
          const { printPair } = await import("./document-browser");
          pairs.push(printPair(sample, web, { ...render, standalone }, letterUnits));
        }
      }
    };
    const read = () => db.application.findUniqueOrThrow({ where: { id }, include: { events: true } });
    const send = (revision: Date) => fetch(`${url}?revision=${revision.toISOString()}`, { method: "POST" });
    const draft = await read();
    expect(draft).toMatchObject({ profileId: "profile-1", status: "DRAFT", events: [] });
    await db.profileField.create({ data: { key: "photo", value: "data:image/jpeg;base64,/9j/" } });
    await db.document.update({ where: { id: "document-resume" }, data: {
      units: [
        { id: "summary", label: "About", text: "Designer 東京", unverified: [] },
        ...["experience:exp-newer", "experience:missing", "experience:exp-manual-first", "project:project-1",
          "skills", "languages", "education:education-1", "custom-entry:item-1", "publication:publication-1",
        ].map((id) => ({ id, label: id, text: "Sample" })),
        { id: "certification:certification-1", label: "Empty", text: " \n" },
        { id: "custom-line:line-1", label: "Award", text: "Design award" },
        { id: "custom-inline:inline", label: "Tools", text: "Figma\n \nSketch" },
      ],
    } });
    await compareLayouts();

    const competing = await db.$transaction(async (tx) => {
      await tx.application.update({
        where: { id },
        data: { company: "Édit 東京", boardSort: 7, updatedAt: new Date(draft.updatedAt.getTime() + 1) },
      });
      return send(draft.updatedAt);
    });
    expect(await competing.text()).toBe("conflict");
    const edited = await read();
    expect(edited).toMatchObject({ company: "Édit 東京", status: "DRAFT", frozen: null, sections: null, events: [] });
    const golden = await frozenDataForSend(db, id);
    expect(await (await send(edited.updatedAt)).text()).toBe("sent");
    const sent = await read();
    expect(sent.frozen).toStrictEqual(golden.frozen);
    expect(sent.sections).toStrictEqual(golden.sections);
    expect(sent).toMatchObject({
      status: "SENT", sentVia: "PORTAL", boardSort: null, furthestStage: "SENT",
      events: [{ from: "DRAFT", to: "SENT", previousBoardSort: 7, at: sent.sentAt }],
    });
    const first = sent.events[0].id;
    await db.profile.update({ where: { id: "profile-1" }, data: { headline: "Updated after send" } });
    await db.profileField.update({ where: { key: "photo" }, data: { value: "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=" } });
    await db.theme.update({ where: { id: "theme-resume" }, data: { headFont: "INTER", accent: "#010203" } });
    await db.setting.update({ where: { key: "paper" }, data: { value: "A4" } });
    const part = (id: string, text: string) => ({ id, label: id, text });
    const cut = (id: string, index: number) => ({ kind: "unit", unit: part(id, "Omitted"), index, byHand: true });
    await db.document.update({ where: { id: "document-letter" }, data: {
      units: [
        part("signature", "  Ada  "), part("paragraph:2", "  Zweiter Absatz  "), part("recipient", "Berlin\nTeam"),
        part("paragraph:empty", " \n "), part("paragraph:1", "Erster Absatz"), part("sender", "Ada\n[Site](example.org)"),
      ],
      trimmed: [cut("date", 1), cut("recipient", 2)],
    } });
    await db.application.update({ where: { id }, data: { language: "German", tone: "FORMAL" } });
    await compareLayouts();
    await db.document.update({ where: { id: "document-letter" }, data: {
      units: [part("sign-off", "Hidden"), part("legacy", "مرحبا"), part("greeting", "")],
      trimmed: [cut("signature", 5), cut("sign-off", 4), cut("sender", 0)],
    } });
    await db.application.update({ where: { id }, data: { language: "Arabic", tone: "DIRECT" } });
    await compareLayouts("arabic");
    await db.document.update({ where: { id: "document-letter" }, data: {
      units: [part("sign-off", "  敬具  "), part("paragraph:1", "本文")], trimmed: [],
    } });
    await db.application.update({ where: { id }, data: { language: "Japanese" } });
    await db.profileField.create({ data: { key: "photoOnResumes", value: "false" } });
    await compareLayouts();
    await db.application.update({ where: { id }, data: { showPhoto: true, followThemeLayout: true } });
    await compareLayouts();
    await db.profileField.update({ where: { key: "photoOnResumes" }, data: { value: "true" } });
    await db.application.update({ where: { id }, data: { showPhoto: false, followThemeLayout: false } });
    await compareLayouts();
    await db.application.update({ where: { id }, data: { showPhoto: true } });
    await db.profileField.update({ where: { key: "photo" }, data: { value: "data:image/jpeg;base64,iVBORw==" } });
    await compareLayouts();
    const saved = frozenCopySchema.parse(sent.frozen);
    const customSection = saved.profile.customSections[0];
    await db.application.update({ where: { id }, data: {
      followThemeLayout: true,
      sections: { order: ["custom:inline", "experience", "summary"], off: ["languages"], entrySkills: true },
      frozen: {
        ...saved,
        themes: { ...saved.themes, RESUME: { ...saved.themes!.RESUME, layout: "SPLIT_END" } },
        profile: {
          ...saved.profile,
          experience: saved.profile.experience.map((entry) => ({ ...entry, volunteering: entry.id === "exp-newer" })),
          customSections: [
            customSection,
            { ...customSection, id: "inline", format: "INLINE", items: [] },
            { ...customSection, id: "lines", format: "LINES", items: [{ ...customSection.items[0], id: "line-1" }] },
          ],
        },
      },
    } });
    await compareLayouts("sidebar");
    // An unreadable resume theme falls back independently. A legacy letter
    // theme keeps its fonts, normalizes its word and defaults missing fields.
    const letter = saved.themes!.COVER_LETTER!;
    await db.application.update({ where: { id }, data: {
      followThemeLayout: false,
      frozen: {
        profile: saved.profile, paper: saved.paper!, dateFormat: saved.dateFormat!,
        themes: {
          RESUME: { ...saved.themes!.RESUME, headFont: "REMOVED" },
          COVER_LETTER: {
            id: letter.id, name: letter.name, builtIn: letter.builtIn, headFont: letter.headFont,
            bodyFont: letter.bodyFont, accent: letter.accent, layout: letter.layout, align: letter.align,
            headingStyle: letter.headingStyle, density: letter.density, highlight: "#AABBCC", word: "  À   東京\n",
          },
        },
      },
      sections: { order: ["references"], withReferences: true },
    } });
    await compareLayouts();
    await db.application.update({ where: { id }, data: {
      frozen: { profile: false, themes: {}, paper: "LETTER" }, sections: { order: "broken" },
    } });
    await compareLayouts();
    await db.application.update({ where: { id }, data: golden });
    const next = await applyStatusChange(db, id, "INTERVIEW", new Date(sent.sentAt!.getTime() + 1000));
    if (next.outcome !== "changed") throw new Error("Expected a web status event");
    expect(await undoStatusChange(db, first)).toEqual({ outcome: "superseded" });
    expect(await undoStatusChange(db, next.event.id)).toEqual({ outcome: "undone", status: "SENT" });
    expect((await read()).frozen).toStrictEqual(golden.frozen);
    expect(await undoStatusChange(db, first)).toEqual({ outcome: "undone", status: "DRAFT" });
    expect(await read()).toMatchObject({
      status: "DRAFT", boardSort: 7, company: edited.company, sentAt: null, sentVia: null,
      furthestStage: null, frozen: null, sections: null, events: [],
    });

    // A draft edited by hand keeps its own profile and layout after undo.
    const own = await changeOwnCopy(id, (profile) => ({
      ...profile, basics: { ...profile.basics, headline: "Équipe 東京 — Go" },
    }), { edited: ["basics:headline"] }, db);
    expect(own.outcome).toBe("changed");
    const custom = await db.application.update({
      where: { id },
      data: { sections: {
        order: ["skills", "summary", "skills", "gone"], off: ["education"], titles: { skills: " 技術 " }, entrySkills: true,
        skillsOf: { "experience:exp-manual-first": ["missing", "skill-1", "skill-1"], "project:project-1": [] },
      } },
    });
    const customGolden = await frozenDataForSend(db, id);
    await compareLayouts();
    expect(await (await send(custom.updatedAt)).text()).toBe("sent");
    const resent = await read();
    expect(resent.frozen).toStrictEqual(customGolden.frozen);
    expect(resent.sections).toStrictEqual(customGolden.sections);
    expect(resent.events).toHaveLength(1);
    await compareLayouts();
    expect(await undoStatusChange(db, resent.events[0].id)).toEqual({ outcome: "undone", status: "DRAFT" });
    const restored = await read();
    expect(restored.frozen).toStrictEqual(custom.frozen);
    expect(restored.sections).toStrictEqual(custom.sections);
    expect(restored.events).toEqual([]);

    // Reverse the writer order. The newer Go send has an earlier clock.
    const declined = await applyStatusChange(db, id, "DECLINED", new Date("2026-12-21T12:00:00Z"));
    if (declined.outcome !== "changed") throw new Error("Expected a web decline");
    expect(await (await send((await read()).updatedAt)).text()).toBe("sent");
    const goSend = await db.statusEvent.findFirstOrThrow({ where: { applicationId: id, to: "SENT" } });
    expect(goSend.at.getTime()).toBeLessThan(declined.event.at.getTime());
    expect(await undoStatusChange(db, declined.event.id)).toEqual({ outcome: "superseded" });
    expect(await undoStatusChange(db, goSend.id)).toEqual({ outcome: "undone", status: "DECLINED" });
    expect(await undoStatusChange(db, declined.event.id)).toEqual({ outcome: "undone", status: "DRAFT" });

    const { createTrackedApplication } = await import("@/lib/application-create");
    const now = new Date("2026-12-19T12:00:00Z");
    const webCreate = (status: "SENT" | "INTERVIEW", sentOn = "2026-12-17") =>
      createTrackedApplication({
        profileId: "profile-1", company: "Équipe 東京", role: "Designer", note: "  私用  ",
        posting: "", postingUrl: "", status, sentOn,
      }, now);
    const goCreate = (scenario: string) => fetch(`${url}/create?case=${scenario}`, { method: "POST" });
    const tracked = (applicationId: string) => db.application.findUniqueOrThrow({
      where: { id: applicationId },
      select: {
        title: true, company: true, role: true, profileId: true, status: true, furthestStage: true,
        sentAt: true, sentVia: true, frozen: true, sections: true, notes: { select: { body: true } },
        events: {
          orderBy: [{ at: "asc" }, { id: "asc" }],
          select: { from: true, to: true, at: true, previousSentAt: true, previousFurthestStage: true, previousBoardSort: true },
        },
      },
    });
    for (const scenario of ["sent", "interview", "tie"]) {
      const goId = await (await goCreate(scenario)).text();
      const webId = await webCreate(scenario === "sent" ? "SENT" : "INTERVIEW",
        scenario === "tie" ? "2026-12-19" : "2026-12-17");
      const go = await tracked(goId);
      expect(go).toStrictEqual(await tracked(webId));
      if (scenario === "tie") {
        const events = await db.statusEvent.findMany({ where: { applicationId: goId }, orderBy: { id: "asc" } });
        expect(events[0].at).toEqual(events[1].at);
        expect(await undoStatusChange(db, events[0].id)).toEqual({ outcome: "superseded" });
        expect(await undoStatusChange(db, events[1].id)).toEqual({ outcome: "undone", status: "SENT" });
      } else {
        // The web event is written last even when its clock ties or trails Go's.
        const last = go.events.at(-1)!;
        const older = await db.statusEvent.findFirstOrThrow({ where: { applicationId: goId, to: last.to } });
        const at = new Date(last.at.getTime() - (scenario === "sent" ? 0 : 1000));
        const change = await applyStatusChange(db, goId, "OFFER", at);
        expect(change.outcome).toBe("changed");
        const beforeUndo = await tracked(goId);
        expect(await undoStatusChange(db, older.id)).toEqual({ outcome: "superseded" });
        expect(await tracked(goId)).toStrictEqual(beforeUndo);
        if (change.outcome !== "changed") throw new Error("Expected a web event");
        expect(await undoStatusChange(db, change.event.id)).toEqual({ outcome: "undone", status: last.to });
        expect(await tracked(goId)).toStrictEqual(go);
        expect(await undoStatusChange(db, older.id)).toEqual({ outcome: "undone", status: last.from });
      }
    }

    const before = await tracked(await webCreate("SENT"));
    const concurrent = await db.$transaction(async (tx) => {
      await tx.profile.update({ where: { id: "profile-1" }, data: { headline: "New headline" } });
      await tx.skill.update({ where: { id: "skill-1" }, data: { name: "New skill" } });
      return goCreate("profile");
    });
    const during = await tracked(await concurrent.text());
    const after = await tracked(await webCreate("SENT"));
    expect(before.frozen).not.toStrictEqual(after.frozen);
    expect(during).toStrictEqual(database.startsWith("file:") ? after : before);
    // Read revisions and retained versions from Go on both sides of the
    // shared Next command. Only the fixture supplies the device identity.
    const { changeMobileDocument } = await import("@/lib/document-command");
    const token = await db.personalToken.create({ data: {
      name: "Edit fixture", hash: "edit-fixture", passwordFingerprint: "fixture",
    } });
    const editState = async () => {
      const response = await fetch(`${url}/edit-state`);
      expect(response.status).toBe(200);
      const { scope, units, history } = await response.json();
      return { scope: { ...scope, tokenId: token.id }, units, history };
    };
    const initial = await editState();
    const edit = { operation: "edit", unitId: "summary", expected: "Designer 東京", text: "  Edited 東京  " };
    await changeMobileDocument(initial.scope, edit, "fixture-document-edit");
    const changed = await editState();
    expect(changed.units[0]).toStrictEqual({ id: "summary", label: "About", text: "Edited 東京" });
    expect(changed.history).toMatchObject([{ Cause: "BY_HAND" }, { Cause: "BY_HAND" }]);
    await expect(changeMobileDocument(initial.scope, edit, "fixture-document-stale")).rejects.toMatchObject({ code: "conflict" });
    await changeMobileDocument(changed.scope, { operation: "restore", versionId: changed.history[1].ID }, "fixture-document-restore");
    expect(await changeMobileDocument(initial.scope, edit, "fixture-document-edit")).toEqual({ replayed: true });
    const back = await editState();
    expect(back.units).toStrictEqual(initial.units);
    expect(back.history).toMatchObject([{ Cause: "RESTORED" }, ...changed.history]);
    if (browser) {
      await db.application.update({ where: { id }, data: { language: "English", showPhoto: false } });
      await db.document.update({ where: { id: "document-letter" }, data: {
        units: Array.from({ length: 32 }, (_, i) => part(`paragraph:${i}`, `Entry${i} I worked with the design team to simplify the application process and helped reviewers find the information they needed.`)),
      } });
      await compareLayouts("long");
      const { comparePrintPairs } = await import("./document-browser");
      await comparePrintPairs(pairs);
    }
  } finally {
    await db.$disconnect();
    vi.doUnmock("@/lib/prisma");
    vi.unstubAllEnvs();
  }
});
