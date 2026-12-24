// Puts the top bar, the start screen, their fonts and the icon next to the compiled code.
import { cpSync, mkdirSync } from "node:fs";
import path from "node:path";

const desktop = path.join(import.meta.dirname, "..");
const fonts = path.join(desktop, "..", "src", "fonts");
const out = path.join(desktop, "dist", "start");

mkdirSync(path.join(out, "fonts"), { recursive: true });
cpSync(path.join(desktop, "start"), out, { recursive: true });
cpSync(path.join(desktop, "bar"), path.join(desktop, "dist", "bar"), { recursive: true });
cpSync(path.join(desktop, "assets", "icon.png"), path.join(desktop, "dist", "icon.png"));
for (const name of ["LICENSE", "NOTICE.md"]) {
  cpSync(path.join(desktop, "..", name), path.join(desktop, "dist", name));
}
for (const name of ["geist", "newsreader"]) {
  cpSync(path.join(fonts, name, "OFL.txt"), path.join(out, "fonts", `${name}-OFL.txt`));
}
for (const file of ["geist/Geist-Regular.woff2", "geist/Geist-Medium.woff2", "geist/Geist-SemiBold.woff2", "newsreader/Newsreader-Regular.woff2"]) {
  cpSync(path.join(fonts, file), path.join(out, "fonts", path.basename(file)));
}
