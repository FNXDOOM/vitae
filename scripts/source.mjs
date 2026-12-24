// Vitae, 2026-12-25. Run from the repository root. Normal builds can only
// publish bytes approved in the manifest, including when Git is unavailable.
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { existsSync, lstatSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { zipSync } from "fflate";

const manifest = "source-manifest.json";
const review = process.argv[2] === "--review";
const stage = process.argv[2] === "--stage";
const examples = new Set([".env.example", "backend/.env.example"]);
const privatePath = /(^|\/)(?:\.git|\.auth|\.ssh|\.next|\.dart_tool|node_modules|\.npmrc|\.netrc|\.env[^/]*|local\.properties|credentials\.json|secrets?\.json|id_rsa|id_ed25519)(\/|$)|\.(?:pem|key|p12|pfx|jks|keystore|log|zip|tar|bak|db|sqlite3?)(?:$|-)/i;
const credential = /-----BEGIN (?:RSA |EC |OPENSSH )?PRIVATE KEY-----|(?:github_pat_|gh[pousr]_|sk-|xox[baprs]-)[\w-]{28,}|AKIA[A-Z0-9]{16}|AIza[\w-]{35}/;

function read(path) {
  const parts = path.split("/");
  if (parts.some(p => !p || p === "." || p === ".." || /[:\\\0]/.test(p)) ||
      (!examples.has(path) && privatePath.test(path))) throw Error(`Unsafe source path: ${path}`);
  let current = "";
  for (const part of parts) {
    current = join(current, part);
    if (lstatSync(current).isSymbolicLink()) throw Error(`Refusing symlink: ${path}`);
  }
  if (!lstatSync(path).isFile()) throw Error(`Expected a file: ${path}`);
  const bytes = readFileSync(path);
  if (/\.(png|gif|ico|woff2|ttf|jpg)$/i.test(path)) return bytes;
  const text = bytes.toString("utf8");
  if (!bytes.equals(Buffer.from(text)) || text.includes("\0")) throw Error(`Unreviewed binary: ${path}`);
  if (credential.test(text)) throw Error(`Possible credential in ${path}`);
  return Buffer.from(text.replaceAll("\r\n", "\n"));
}

const sha = bytes => createHash("sha256").update(bytes).digest("hex");
const entries = Object.create(null);
const files = Object.create(null);
const expected = review ? null : JSON.parse(read(manifest));
if (review || existsSync(".git")) {
  const git = (...args) => execFileSync("git", args, { encoding: "utf8" });
  if (git("ls-files", "--others", "--exclude-standard", "-z")) {
    throw Error("Untracked files present. Review source inputs and stage only intended changes.");
  }
  if (review) git("diff", "--quiet", "--", ".", `:(exclude)${manifest}`);
  for (const line of git("ls-files", "--stage", "-z").split("\0").filter(Boolean)) {
    const [, mode, path] = /^(100644|100755) [a-f0-9]+ 0\t(.+)$/.exec(line) ?? [];
    if (!path) throw Error("Unsupported Git entry or unresolved conflict");
    if (path !== manifest) entries[path] = mode;
  }
  if (!review && JSON.stringify(entries) !== JSON.stringify(Object.fromEntries(
    Object.entries(expected).map(([path, [mode]]) => [path, mode])
  ))) throw Error("Source inventory changed. Review and update source-manifest.json.");
} else {
  for (const [path, [mode]] of Object.entries(expected)) entries[path] = mode;
}

const inventory = Object.create(null);
for (const [path, mode] of Object.entries(entries)) {
  const bytes = read(path);
  const hash = sha(bytes);
  if (!review && hash !== expected[path][1]) throw Error(`Source changed since review: ${path}`);
  inventory[path] = [mode, hash];
  files[path] = bytes;
}
for (const path of ["LICENSE", "NOTICE.md", "README.md", "Dockerfile", "docker/start.sh",
  "package.json", "yarn.lock", "prisma7.config.ts", "scripts/source.mjs", "backend/go.mod", "mobile/pubspec.yaml"]) {
  if (!files[path]) throw Error(`Missing source input: ${path}`);
}
if (review) {
  writeFileSync(manifest, JSON.stringify(inventory, null, 2) + "\n");
  console.log(`Review ${manifest} before committing. No source published.`);
} else {
  files[manifest] = read(manifest);
  const archive = Object.create(null);
  for (const [path, bytes] of Object.entries(files)) {
    const mode = entries[path] === "100755" ? 0o100755 : 0o100644;
    if (stage) {
      const target = join("/reviewed", path);
      mkdirSync(dirname(target), { recursive: true });
      writeFileSync(target, bytes, { mode: mode & 0o777, flag: "wx" });
    } else {
      archive[`vitae/${path}`] = [bytes, { os: 3, attrs: (mode << 16) >>> 0 }];
    }
  }
  if (!stage) {
    const zip = zipSync(archive, { level: 6, mtime: new Date(2026, 11, 25) });
    writeFileSync("public/vitae-source.zip", zip);
    writeFileSync("public/vitae-license.txt", Buffer.concat([files["NOTICE.md"], Buffer.from("\n"), files.LICENSE]));
    console.log(`Vitae source: ${Object.keys(files).length} files, SHA-256 ${sha(zip)}`);
  }
}
