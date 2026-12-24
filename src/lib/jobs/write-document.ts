import "server-only";

import { z } from "zod";

import { Prisma } from "@/generated/prisma/client";
import { DocumentKind, VersionCause } from "@/generated/prisma/enums";
import { getAiProvider } from "@/lib/ai";
import { AiError } from "@/lib/ai/errors";
import { loadTaskOptions } from "@/lib/ai/task-options";
import { tailorResume, writeCoverLetter } from "@/lib/ai/tasks";
import { calendarDay } from "@/lib/application-documents";
import { extractedOf, matchSchema, type Trimmed, type Unit } from "@/lib/application-data";
import { documentLabels } from "@/lib/document-labels";
import { documentLanguage } from "@/lib/document-language";
import { updateDocuments } from "@/lib/document-units";
import { saveVersion } from "@/lib/document-versions";
import { newFrame, withFrame } from "@/lib/letter-frame";
import { prisma } from "@/lib/prisma";
import { profileOfApplication } from "@/lib/frozen-copy";
import { loadFactTexts } from "@/lib/profile-data";
import { chooseForResume } from "@/lib/resume-choice";
import { linksAs, sectionLayoutSchema, withoutSectionsOff } from "@/lib/resume-sections";
import { loadProfileSettings } from "@/lib/profiles";
import { loadSettings } from "@/lib/settings-data";
import { TONES } from "@/lib/tones";

import { applicationSource, checkSource, lockSource } from "./document-guard";
import { beginAI, checkAI, documentScope } from "./document-ai-scope";
import { defineJob } from "./runner";

/** The key of writing an application's missing document, to find it again after a reload. */
export const writeDocumentJobKey = (applicationId: string, kind: WritableKind) => `document:${applicationId}:${kind}`;

const WRITABLE = [DocumentKind.RESUME, DocumentKind.COVER_LETTER] as const;
export type WritableKind = (typeof WRITABLE)[number];

/**
 * Writes the tailored resume or cover letter an application was created
 * without (#367), from what it was written for: the posting as read and
 * corrected, the match, the tone and its facts. With `rewrite`, it writes
 * the letter again over the one there, e.g. in another tone or language
 * (E30-9, AP3), and keeps the old one as a version.
 */
export const writeDocumentJob = defineJob({
  type: "write-document",
  input: z.object({
    applicationId: z.string().min(1), kind: z.enum(WRITABLE), rewrite: z.boolean().optional(),
    source: applicationSource.optional(),
    mobileScope: documentScope.optional(),
    original: z.object({ id: z.string().min(1), revision: z.iso.datetime() }).optional(),
  }),
  result: z.object({ applicationId: z.string() }),
  async run({ applicationId, kind, rewrite = false, source, original, mobileScope }, { id, attempt, step, signal, completeInTransaction }) {
    if (!!mobileScope !== !!attempt || (mobileScope && (attempt?.jobId !== id || !completeInTransaction ||
        mobileScope.applicationId !== applicationId || mobileScope.kind !== kind || mobileScope.original || rewrite ||
        source?.profileId !== mobileScope.profileId))) throw AiError.of("stale");
    await step(kind === DocumentKind.RESUME ? "Tailoring your resume" : "Writing your cover letter");
    signal.throwIfAborted();
    const application = await prisma.application.findUniqueOrThrow({
      where: { id: applicationId }, include: { documents: { where: { kind }, select: { id: true, updatedAt: true } } },
    });
    const written = application.documents[0];
    if (written && mobileScope) throw AiError.of("stale");
    if (written && !rewrite) return { applicationId };
    checkSource(application, source);
    if (rewrite && (!written || (original && (original.id !== written.id || original.revision !== written.updatedAt.toISOString())))) {
      throw AiError.of("stale");
    }

    const [provider, options, fullProfile, settings, facts] = await Promise.all([
      attempt ? getAiProvider("mobile-regeneration") : getAiProvider(),
      loadTaskOptions(),
      // From its own copy once it has one (E36-4), as Regenerate and the chat write.
      profileOfApplication(application.frozen, application.profileId),
      loadSettings(),
      loadFactTexts(applicationId),
    ]);
    const own = await loadProfileSettings(application.profileId);
    // Its own sections when it has them, or the base resume's (#297).
    const sections = sectionLayoutSchema.safeParse(application.sections);
    const preferences = (value: typeof own) => JSON.stringify({
      sections: sections.success ? undefined : value.resumeSections,
      theme: written ? undefined : value.baseThemeId,
      ...(kind === DocumentKind.RESUME && {
        projects: value.projectsOnResume,
        items: value.sectionItemsOnResume,
        skillOrder: value.skillOrder,
      }),
    });
    const expectedPreferences = preferences(own);
    const guard = async (tx: Prisma.TransactionClient) => {
      if (mobileScope) await checkAI(tx, mobileScope);
      await lockSource(tx, application, signal, fullProfile, facts);
      const current = await loadProfileSettings(application.profileId, tx);
      if (preferences(current) !== expectedPreferences) throw AiError.of("stale");
    };
    const profile = withoutSectionsOff(fullProfile, sections.success ? sections.data : own.resumeSections);
    const extracted = extractedOf(application);
    const parsedMatch = matchSchema.safeParse(application.match);
    const match = parsedMatch.success ? parsedMatch.data : { items: [] };
    const posting = application.postingText;
    // In the language of the document it goes with.
    const taskOptions = { ...options, language: application.language || options.language, signal };

    let units: Unit[];
    let writtenWith: string;
    // What tailoring leaves out of a resume as less relevant (E36-13); a letter has none.
    let leftOut: Trimmed = [];
    if (mobileScope && attempt) await beginAI(mobileScope, attempt, signal);
    if (kind === DocumentKind.RESUME) {
      const choice = chooseForResume(profile, { extracted, match, posting }, { projects: own.projectsOnResume, items: own.sectionItemsOnResume });
      const resume = await tailorResume(provider, { profile: choice.profile, extracted, match, facts, posting, keepSkillOrder: own.skillOrder === "manual" }, taskOptions);
      units = resume.data;
      writtenWith = resume.promptVersion;
      leftOut = choice.trimmed;
    } else {
      const letter = await writeCoverLetter(provider, { profile, extracted, match, tone: application.tone, facts, posting }, taskOptions);
      const language = application.language || settings.docLanguage || extracted.language || "English";
      // The sender and signature from the profile, and today's date, as a new application's letter has (E8-11).
      units = withFrame(
        letter.data,
        newFrame({
          basics: profile.basics,
          company: application.company,
          location: application.location,
          date: calendarDay(),
          dateFormat: settings.dateFormat,
          lang: documentLanguage(language, letter.data.map((unit) => unit.text).join(" ")).lang,
          labels: documentLabels(language),
          links: linksAs(sections.success ? sections.data : own.resumeSections),
        }),
      );
      writtenWith = letter.promptVersion;
    }

    if (written) {
      // Over the one there, which stays in the history.
      const detail = kind === DocumentKind.RESUME ? "the whole resume" : `the letter, in ${application.language || "English"} and a ${TONES[application.tone].label.toLowerCase()} tone`;
      await updateDocuments(
        applicationId,
        async (documents, _tx, extras) => {
          documents[kind] = units;
          // Written again, it's a new document: what was left out of the old one (E36-8) isn't left out of it,
          // and a resume has what tailoring chose this time.
          extras.trimmed[kind] = leftOut.length > 0 ? leftOut : null;
          return { applicationId };
        },
        {
          guard: async (tx) => {
            await guard(tx);
            // Compare against the document from before the provider call,
            // including on any retry of the optimistic update.
            await tx.$executeRaw`UPDATE "Document" SET id = id WHERE id = ${written.id} AND "applicationId" = ${applicationId}`;
            const current = await tx.document.findUnique({
              where: { applicationId_kind: { applicationId, kind } }, select: { id: true, updatedAt: true },
            });
            signal.throwIfAborted();
            if (current?.id !== written.id || current.updatedAt.getTime() !== written.updatedAt.getTime()) throw AiError.of("stale");
          },
          rewrite: { documentId: written.id, writtenWith },
          complete: completeInTransaction,
          version: { cause: VersionCause.REGENERATED, detail, writtenWith, of: kind },
        },
      );
      return { applicationId };
    }

    try {
      await prisma.$transaction(async (tx) => {
        await guard(tx);
        if (await tx.document.count({ where: { applicationId, kind } })) return;
        signal.throwIfAborted();
        const document = await tx.document.create({ data: { applicationId, kind, units, themeId: own.baseThemeId, writtenWith, ...(leftOut.length > 0 ? { trimmed: leftOut } : {}) } });
        // The first version knows what was left out, so going back to it brings that back too.
        await saveVersion(tx, document.id, units, { cause: VersionCause.WRITTEN, writtenWith }, leftOut.length > 0 ? { trimmed: leftOut } : undefined);
        await completeInTransaction?.(tx, { applicationId });
      });
    } catch (error) {
      // Written meanwhile, by another click: that one stays.
      if (!mobileScope && error instanceof Prisma.PrismaClientKnownRequestError && error.code === "P2002" &&
          await prisma.document.count({ where: { applicationId, kind } })) return { applicationId };
      throw error;
    }
    return { applicationId };
  },
});
