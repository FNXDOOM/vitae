// Where Vitae's releases are published, for the update check and its
// notice (update-check.ts, the sidebar). Safe to use in the browser.

export const RELEASES_REPOSITORY = "FNXDOOM/vitae";
/** The repository's page, for credits and support (the sidebar). */
export const REPOSITORY_URL = `https://github.com/${RELEASES_REPOSITORY}`;
/** Donations to the upstream Dossier maintainer. */
export const COFFEE_URL = "https://buymeacoffee.com/aientech";
/** The upstream Dossier community. */
export const DISCORD_URL = "https://discord.gg/4pfxADVSf9";
/** Build and upgrade instructions for this fork. */
export const UPGRADE_GUIDE_URL = `${REPOSITORY_URL}#upgrades`;

/** A published release: its version, without the "v", and its page on GitHub. */
export type Release = { version: string; url: string };

/** 1.10.0 is newer than 1.9.2; anything after "-" (a pre-release) is ignored. */
export function isNewer(candidate: string, current: string): boolean {
  const parts = (version: string) => version.replace(/^v/i, "").split("-")[0].split(".").map((part) => Number(part) || 0);
  const [a, b] = [parts(candidate), parts(current)];
  for (let index = 0; index < Math.max(a.length, b.length); index++) {
    const difference = (a[index] ?? 0) - (b[index] ?? 0);
    if (difference !== 0) return difference > 0;
  }
  return false;
}
