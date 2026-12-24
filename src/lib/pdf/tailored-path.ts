import { z } from "zod";
import { ThemeFont } from "@/generated/prisma/enums";

export const pdfThemeId = z.string().regex(/^[a-zA-Z0-9_-]{1,100}$/);
export const pdfStyle = z.object({
  themeId: pdfThemeId.optional(),
  headFont: z.enum(ThemeFont).optional(),
  bodyFont: z.enum(ThemeFont).optional(),
});

// Print tokens bind query order as well as the document path.
export function tailoredPath(doc: string, id: string, style: z.infer<typeof pdfStyle>) {
  const query = new URLSearchParams();
  if (style.themeId) query.set("themeId", style.themeId);
  if (style.headFont) query.set("headFont", style.headFont);
  if (style.bodyFont) query.set("bodyFont", style.bodyFont);
  return `/print/${doc}/${id}${query.size ? `?${query}` : ""}`;
}
