// Only loaded by the opt-in Go/Prisma fixture. No production HTTP endpoint.
import { readFile, writeFile, mkdir } from "node:fs/promises";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { chromium } from "playwright-core";
import { extractText } from "unpdf";
import { expect } from "vitest";
import { TailoredLetter, TailoredResume } from "@/components/documents/tailored-documents";
import styles from "@/components/documents/document.module.css";
import type { loadDocuments, DocumentData } from "@/lib/application-documents";
import type { Unit } from "@/lib/application-data";
import { followsLayout, printCss } from "@/lib/themes";

type Web = Awaited<ReturnType<typeof loadDocuments>>;
type Render = {
  printCss: string;
  profile: Omit<Web["profile"], "photo">;
  photo: string | null;
  language: string;
  layout: Pick<Web, "sections" | "entrySkills" | "includeReferences"> &
    Pick<Web["settings"], "paper" | "dateFormat"> & Pick<DocumentData, "theme">;
  units: Unit[];
  trimmed: DocumentData["trimmed"] | null;
  followThemeLayout: boolean | null;
  /** Complete offline HTML produced directly by Go in the independence fixture. */
  standalone?: string;
  resumeColumns?: { key: string; titleOverride: string }[][];
  letter: (Pick<Web["application"], "company" | "tone" | "location"> & { date: string }) | null;
};
export type PrintPair = { name: string; web: string; go: string; standalone?: string };

export function printPair(sample: string, web: Web, go: Render, letterUnits?: Unit[]): PrintPair {
  const { application, profile, settings, letterDate, sections, includeReferences, entrySkills } = web;
  const { language, company, location, tone, showPhoto } = application;
  const { paper, dateFormat } = settings;
  const baseline = go.letter ? createElement(TailoredLetter, {
    profile, language, paper, dateFormat, letter: web.letter!, date: letterDate, company, location, tone,
  }) : createElement(TailoredResume, {
    profile, language, paper, resume: web.resume!, showPhoto, sections, includeReferences, entrySkills,
    followThemeLayout: followsLayout(application.followThemeLayout, web.resume!.theme),
  });
  const source = {
    profile: { ...go.profile, photo: go.photo ? { src: go.photo, onResumes: true } : null },
    language: go.language, paper: go.layout.paper,
  };
  const visible = go.resumeColumns?.flat() ?? [];
  const candidate = go.letter ? createElement(TailoredLetter, {
    ...source, ...go.letter, date: new Date(`${go.letter.date}T00:00:00Z`), dateFormat: go.layout.dateFormat,
    letter: { theme: go.layout.theme, units: letterUnits!, trimmed: go.trimmed ?? undefined },
  }) : createElement(TailoredResume, {
    ...source, resume: { theme: go.layout.theme, units: go.units }, showPhoto: !!go.photo,
    sections: {
      ...go.layout.sections, order: visible.map(({ key }) => key),
      titles: Object.fromEntries(visible.map(({ key, titleOverride }) => [key, titleOverride])),
    },
    followThemeLayout: go.followThemeLayout!, entrySkills: go.layout.entrySkills, includeReferences: go.layout.includeReferences,
  });
  return {
    name: `${sample}-${go.letter ? "letter" : "resume"}`,
    web: `<style>${printCss((go.letter ? web.letter : web.resume)!.theme, paper)}</style>${renderToStaticMarkup(baseline)}`,
    go: `<style>${go.printCss}</style>${renderToStaticMarkup(candidate)}`,
    standalone: go.standalone,
  };
}

// Use only bundled faces needed by the fixture. Restrict script fallbacks
// so their Latin glyphs cannot mask a missing theme font.
const faces = [
  ["geist", "geist/Geist", ""], ["inter", "inter/Inter", ""], ["lora", "lora/Lora", ""],
  ["plex-sans-arabic", "ibm-plex-sans-arabic/IBMPlexSansArabic", "U+0600-06FF"],
  ["plex-sans-jp", "ibm-plex-sans-jp/IBMPlexSansJP", "U+3000-30FF,U+4E00-9FFF"],
  ["noto-sans-sc", "noto-sans-sc/NotoSansSC", "U+3000-303F,U+3400-4DBF,U+4E00-9FFF,U+F900-FAFF,U+FF00-FFEF"],
];

export async function comparePrintPairs(pairs: PrintPair[]) {
  expect(pairs).toHaveLength(6);
  const files = new Map<string, string>();
  const rules = ["*{box-sizing:border-box;margin:0;padding:0}", ":root{--typeface-plex-sans-devanagari:unused;--typeface-plex-sans-kr:unused;--typeface-greek-serif:unused;--typeface-greek-sans:unused}"];
  for (const [name, path, range] of faces) {
    rules.push(`:root{--typeface-${name}:${name}}`);
    for (const [weight, suffix] of [[400, "Regular"], [500, "Medium"], [600, "SemiBold"], [700, "Bold"]] as const) {
      if (range && weight === 700) continue;
      const url = `https://fixture.invalid/${name}-${weight}.woff2`;
      files.set(url, `src/fonts/${path}-${suffix}.woff2`);
      rules.push(`@font-face{font-family:${name};font-weight:${weight};src:url(${url});${range ? `unicode-range:${range}` : ""}}`);
    }
  }
  const css = await readFile("src/components/documents/document.module.css", "utf8");
  rules.push(css.replace(/\.([a-zA-Z][\w-]*)/g, (_, key) => `.${styles[key] ?? key}`));
  const browser = await chromium.launch({ executablePath: process.env.DOSSIER_TEST_CHROMIUM || undefined });
  try {
    const capture = async (html: string, name: string) => {
      // Each reference must load its local fixture fonts independently of the
      // preceding Go document's data-only CSP and font cache.
      const page = await browser.newPage({ viewport: { width: 840, height: 1100 }, deviceScaleFactor: 1, locale: "en-US", timezoneId: "UTC" });
      await page.route("**/*", (route) => {
        const path = files.get(route.request().url());
        return path ? route.fulfill({ path, contentType: "font/woff2", headers: { "Access-Control-Allow-Origin": "*" } }) : route.abort();
      });
      await page.setContent(html.startsWith("<!doctype") ? html : `<!doctype html><meta charset="utf-8"><style>${rules.join("\n")}</style>${html}`);
      const metrics = await page.evaluate(async () => {
        const article = document.querySelector("article")!;
        // Force layout to start font selection before reading the ready promise.
        void article.offsetWidth;
        await document.fonts.ready;
        const fonts = Array.from(document.fonts).filter((face) => face.status === "loaded").map((face) => face.family);
        return { fonts: [...new Set(fonts)].sort(), dir: article.dir, width: article.offsetWidth, overflow: article.scrollWidth - article.clientWidth,
          badImages: Array.from(document.images).some((img) => !img.naturalWidth) };
      });
      expect(metrics.fonts.some((font) => font.toLowerCase().includes("inter") || font.toLowerCase().includes("geist")), `${name}: ${metrics.fonts.join(", ")}`).toBe(true);
      expect(metrics.width).toBeGreaterThan(790);
      expect(metrics.width).toBeLessThan(820);
      expect(metrics.overflow).toBe(0);
      expect(metrics.badImages).toBe(false);
      const image = await page.screenshot({ fullPage: true, animations: "disabled" });
      const pdf = await page.pdf({ preferCSSPageSize: true, printBackground: true });
      const pages = await extractText(new Uint8Array(pdf), { mergePages: false });
      expect(pages.text.every((text) => text.trim().length > 0)).toBe(true);
      await page.close();
      return { image, pages, metrics, pdf: new Uint8Array(pdf) };
    };
    const results = [`Chromium ${browser.version()}`];
    const artifacts = process.env.DOSSIER_DOCUMENT_BROWSER_DIFFS;
    if (artifacts) await mkdir(artifacts, { recursive: true });
    for (const pair of pairs) {
      const web = await capture(pair.web, `${pair.name} reference`);
      expect(pair.standalone, pair.name).toContain("<!doctype html>");
      const go = await capture(pair.standalone!, `${pair.name} standalone`);
      expect({ ...go.metrics, fonts: [] }).toStrictEqual({ ...web.metrics, fonts: [] });
      expect(go.metrics.width).toBe(pair.name.startsWith("long") ? 794 : 816);
      expect(go.metrics.dir).toBe(pair.name.startsWith("arabic") ? "rtl" : "ltr");
      const required = pair.name.endsWith("resume") ? ["geist", pair.name.startsWith("long") ? "inter" : "lora"] : ["inter"];
      const referenceText = web.pages.text.join(" ");
      if (pair.name.startsWith("arabic") && /\p{Script=Arabic}/u.test(referenceText)) required.push("plex-sans-arabic");
      if (pair.name.startsWith("sidebar") && /[\u3040-\u30ff]/u.test(referenceText)) required.push("plex-sans-jp");
      const hasFont = (font: string) => go.metrics.fonts.some((name) => name.toLowerCase().replaceAll(" ", "-").includes(font));
      for (const font of required) {
        if (!hasFont(font)) {
          console.error(`${pair.name}: required font ${font}`, { legacy: web.metrics, standalone: go.metrics });
        }
        expect(hasFont(font), `${pair.name}: ${font}`).toBe(true);
      }
      if (artifacts && !go.image.equals(web.image)) {
        await writeFile(`${artifacts}/${pair.name}-legacy.png`, web.image);
        await writeFile(`${artifacts}/${pair.name}-standalone.png`, go.image);
        await writeFile(`${artifacts}/${pair.name}-legacy.pdf`, web.pdf);
        await writeFile(`${artifacts}/${pair.name}-standalone.pdf`, go.pdf);
      }
      expect(go.image.equals(web.image), pair.name).toBe(true);
      expect(go.pages, pair.name).toStrictEqual(web.pages);
      if (pair.name === "long-letter") {
        expect(go.pages.totalPages).toBeGreaterThan(1);
        expect(go.pages.text.join(" ").match(/Entry\d+/g)).toStrictEqual(Array.from({ length: 32 }, (_, i) => `Entry${i}`));
      }
      results.push(`${pair.name}: ${go.pages.totalPages} pages, ${go.metrics.width}px, ${go.metrics.fonts.join(", ")}`);
    }
    await writeFile(process.env.DOSSIER_DOCUMENT_BROWSER_REPORT!, results.join("\n"), { flag: "wx" });
  } finally {
    await browser.close();
  }
}
