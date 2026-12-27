// Export the web search form's folded names (including aliases) for Go.
// Re-run with full ICU when the web locales, aliases or country list change.
import { readFileSync, writeFileSync } from "node:fs";
import { COUNTRIES, countryNames } from "../src/lib/job-search/countries.ts";

const names = new Map(countryNames());
for (const { code } of COUNTRIES) names.set(code, code);
const path = new URL("../backend/internal/store/search_countries.json", import.meta.url);
const data = JSON.stringify(Object.fromEntries([...names].sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))), null, 2) + "\n";
if (process.argv.includes("--check")) {
  if (readFileSync(path, "utf8").replaceAll("\r\n", "\n") !== data) {
    throw new Error("Search country names differ. Review web locale or ICU changes and regenerate.");
  }
} else {
  writeFileSync(path, data);
}
console.log(`Checked ${names.size} country names and codes.`);
