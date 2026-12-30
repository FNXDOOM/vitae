import { readFileSync } from "node:fs";
import { chromium } from "playwright-core";

const origin = process.argv[2];
if (!/^https:\/\/127\.0\.0\.1:\d+$/.test(origin)) throw Error("Expected local Go fixture");
const browser = await chromium.launch();
try {
  const context = await browser.newContext({ ignoreHTTPSErrors: true });
  const page = await context.newPage();
  const errors = [];
  let key, session, starts = 0;
  page.on("pageerror", e => errors.push(e.message));
  await context.route("**/*", async route => {
    const request = route.request(), url = new URL(request.url());
    if (url.origin !== origin) {
      errors.push("External request");
      return route.abort();
    }
    if (!url.pathname.endsWith("/app-sent/message-writing")) return route.continue();
    const headers = request.headers();
    if (request.method() === "POST") {
      starts++;
      key = headers["idempotency-key"];
      session = headers["x-vitae-web-session"];
      const payload = JSON.parse(request.postData());
      if (!key || !session || !payload.confirm || !payload.draftRevision || payload.kind !== "more" ||
          (await route.fetch()).status() !== 202) errors.push("Invalid draft start");
      return route.abort();
    }
    if (key !== headers["idempotency-key"] || session !== headers["x-vitae-web-session"]) errors.push("Changed scope");
    return route.continue();
  });
  const click = name => page.getByRole("button", { name, exact: true }).click({ timeout: 10000 });
  const open = async () => {
    await page.locator("flt-semantics-placeholder").evaluate(node => node.click());
    await page.getByRole("tab", { name: "Inbox", exact: true }).click({ timeout: 10000 });
    await page.getByRole("button", { name: /Forma Studio correspondence/ }).click({ timeout: 10000 });
    await click("Saved message");
  };
  await page.goto(origin);
  await page.getByLabel("Password").fill(readFileSync(0, "utf8"));
  await click("Sign in");
  await open();
  await click("Ask for more");
  await click("Create draft");
  await page.getByRole("button", { name: "Find draft request" }).waitFor({ timeout: 10000 });
  await page.reload();
  await open();
  const [receipt] = await Promise.all([
    page.waitForResponse(r => r.url().includes("/message-writing?"), { timeout: 10000 }),
    click("Find draft request"),
  ]);
  if ((await receipt.json()).status !== "DONE") await click("Check draft status");
  await page.getByRole("button", { name: "I sent it", exact: true }).waitFor({ timeout: 10000 });
  if (starts !== 1 || errors.length) throw Error(`Draft starts ${starts}: ${errors.join("; ")}`);
} finally {
  await browser.close();
}
