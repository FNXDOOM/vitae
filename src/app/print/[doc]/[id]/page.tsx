import type { Metadata } from "next";
import { notFound } from "next/navigation";

import { TailoredLetter, TailoredResume } from "@/components/documents/tailored-documents";
import { DocumentKind } from "@/generated/prisma/enums";
import { loadDocuments } from "@/lib/application-documents";
import { verifyPrintAccess } from "@/lib/pdf/print-access";
import { printMetadata } from "@/lib/pdf/print-title";
import { followsLayout, printCss } from "@/lib/themes";
import { loadTheme } from "@/lib/theme-data";
import { pdfStyle, tailoredPath } from "@/lib/pdf/tailored-path";

async function printRequest({ params, searchParams }: PageProps<"/print/[doc]/[id]">) {
  const { doc, id } = await params;
  if (doc !== "resume" && doc !== "letter") notFound();
  const style = pdfStyle.safeParse(await searchParams ?? {});
  if (!style.success) notFound();
  await verifyPrintAccess(tailoredPath(doc, id, style.data));
  return { doc, id, ...style.data };
}

export async function generateMetadata(props: PageProps<"/print/[doc]/[id]">): Promise<Metadata> {
  const { doc } = await printRequest(props);
  return printMetadata(doc === "resume" ? DocumentKind.RESUME : DocumentKind.COVER_LETTER);
}

/**
 * An application's tailored resume (/print/resume/{id}) or cover letter
 * (/print/letter/{id}) on its own, for the PDF renderer (E8-8) to print.
 */
export default async function PrintTailoredDocumentPage(props: PageProps<"/print/[doc]/[id]">) {
  const { doc, id, themeId, headFont, bodyFont } = await printRequest(props);
  const { application, profile, settings, resume, letter, includeReferences, entrySkills, sections, letterDate } = await loadDocuments(id);
  const saved = doc === "resume" ? resume : letter;
  if (!saved) notFound();
  const theme = themeId ? await loadTheme(themeId) : saved.theme;
  if (!theme) notFound();
  const document = { ...saved, theme: { ...theme, headFont: headFont ?? theme.headFont, bodyFont: bodyFont ?? theme.bodyFont } };

  return (
    <>
      <style>{printCss(document.theme, settings.paper)}</style>
      {doc === "resume" ? (
        <TailoredResume
          resume={document}
          profile={profile}
          paper={settings.paper}
          followThemeLayout={followsLayout(application.followThemeLayout, document.theme)}
          showPhoto={application.showPhoto}
          language={application.language}
          includeReferences={includeReferences}
          entrySkills={entrySkills}
          sections={sections}
        />
      ) : (
        <TailoredLetter
          letter={document}
          profile={profile}
          paper={settings.paper}
          company={application.company}
          location={application.location}
          tone={application.tone}
          date={letterDate}
          dateFormat={settings.dateFormat}
          language={application.language}
        />
      )}
    </>
  );
}
