// Exercise a lost response on a disposable loopback server with a local provider.
import { readFileSync } from "node:fs";
import { chromium } from "playwright-core";

const origin = process.argv[2];
if (!/^https:\/\/127\.0\.0\.1:\d+$/.test(origin)) throw Error("Expected local Go fixture");
const browser = await chromium.launch();
try {
  const context = await browser.newContext({ ignoreHTTPSErrors: true });
  const page = await context.newPage();
  const errors = [];
  let starts = 0, status, key, scope;
  const question = "/api/mobile/v1/applications/app-sent/document-chat/questions";
  page.on("pageerror", error => errors.push(error.message));
  await context.route("**/*", async route => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.origin !== origin) {
      errors.push("External request");
      return route.abort();
    }
    if (url.pathname !== question) return route.continue();
    const headers = req.headers();
    if (headers.authorization || !headers["x-vitae-web-session"] || !headers["idempotency-key"]) {
      errors.push("Missing browser request scope");
      return route.abort();
    }
    if (req.method() === "POST") {
      if (++starts !== 1) return route.abort();
      key = headers["idempotency-key"];
      scope = headers["x-vitae-web-session"];
      const response = await route.fetch({ maxRedirects: 0 });
      status = response.status();
      return route.abort();
    }
    if (req.method() !== "GET" || req.postData() || key !== headers["idempotency-key"] || scope !== headers["x-vitae-web-session"]) {
      errors.push("Recovery changed the original key or session");
      return route.abort();
    }
    return route.continue();
  });
  const button = name => page.getByRole("button", { name, exact: true });
  const click = name => button(name).click({ timeout: 10000 });
  const open = async tab => {
    await tab.locator("flt-semantics-placeholder").evaluate(node => node.click());
    await tab.getByRole("tab", { name: "Docs", exact: true }).click({ timeout: 10000 });
    await tab.getByRole("button", { name: /Review documents for Forma Studio/ }).click({ timeout: 10000 });
  };
  await page.goto(origin);
  await page.getByLabel("Password").fill(readFileSync(0, "utf8"));
  await click("Sign in");
  await open(page);
  // In a restricted browser, failure to reserve local storage must stop a
  // fresh request before POST. Restore normal browser APIs by reloading.
  await page.evaluate(() => {
    Object.defineProperty(navigator, "locks", { value: undefined });
  });
  await click("Ask about this job");
  await page.getByRole("textbox", { name: /Your question/ }).fill("Do not send without a lock.", { timeout: 10000 });
  await click("Ask");
  await page.getByText(/Could not save the request\. Nothing was sent/).waitFor({ timeout: 10000 });
  if (starts || await button("Find request").count()) throw Error("Unreserved request escaped");
  await page.reload();
  await open(page);
  const other = await context.newPage();
  other.on("pageerror", error => errors.push(error.message));
  await other.setViewportSize({ width: 390, height: 844 });
  await other.goto(origin);
  await open(other);
  await other.getByRole("button", { name: "Ask about this job", exact: true }).click({ timeout: 10000 });
  await other.getByRole("textbox", { name: /Your question/ }).fill("Do not submit this stale tab.", { timeout: 10000 });
  await page.bringToFront();
  await click("Ask about this job");
  await page.getByRole("textbox", { name: /Your question/ }).fill("What should I ask at interview?", { timeout: 10000 });
  await click("Ask");
  await button("Find request").waitFor({ timeout: 10000 });
  if (status !== 202) throw Error(`Expected an accepted question, received ${status}`);
  await other.bringToFront();
  await other.getByRole("button", { name: "Ask", exact: true }).press("Enter", { timeout: 10000 });
  await other.getByRole("button", { name: "Find request", exact: true }).waitFor({ timeout: 10000 });
  await other.close();
  await page.reload();
  await open(page);
  const [lookup] = await Promise.all([
    page.waitForResponse(r => new URL(r.url()).pathname === question, { timeout: 12000 }),
    click("Find request"),
  ]);
  if (lookup.status() !== 200) throw Error(`Lookup failed: ${lookup.status()}`);
  if ((await lookup.json()).status !== "DONE") await click("Check status");
  await page.getByText("Answer saved in Document conversation.").waitFor({ timeout: 10000 });
  const [chat] = await Promise.all([
    page.waitForResponse(r => new URL(r.url()).pathname === question.replace("/questions", ""), { timeout: 10000 }),
    click("Document conversation"),
  ]);
  if (chat.status() !== 200 || !(await chat.json()).items.some(item => item.role === "AI" && item.text === "Ask about team size.")) {
    throw Error(`Missing answer in conversation: ${chat.status()}`);
  }
  await page.getByText("Latest messages first").waitFor({ timeout: 10000 });
  await page.getByRole("group", { name: /^Vitae.*Ask about team size\.$/s }).waitFor({ timeout: 10000 });
  await click("Back");
  await click("Close documents");
  await page.getByRole("button", { name: /Review documents for Tile Workshop/ }).click({ timeout: 10000 });
  await page.getByRole("button", { name: /Email.*versions/s }).click({ timeout: 10000 });
  await click("Refine with AI");
  await page.getByRole("textbox", { name: /What should change/ }).fill("Revise the application email", { timeout: 10000 });
  const [email] = await Promise.all([
    page.waitForResponse(r => r.url().includes("/app-empty/documents/EMAIL/ai?") && r.request().method() === "POST"),
    click("Start"),
  ]);
  if (email.status() !== 202 || email.request().postData().includes("private@example.invalid")) throw Error("Invalid email request");
  // A successful edit reloads the detail, then syncs the application revision
  // and reopens it. Controls from the first render can disappear mid-click.
  const checkEmail = async () => {
    const refreshed = page.waitForResponse(r => new URL(r.url()).pathname === "/api/mobile/v1/applications", { timeout: 15000 })
      .then(() => page.waitForResponse(r => new URL(r.url()).pathname.endsWith("/app-empty/documents/EMAIL"), { timeout: 10000 }));
    const finish = async () => {
      for (let i = 0; i < 4; i++) {
        const [response] = await Promise.all([
          page.waitForResponse(r => r.url().includes("/app-empty/documents/EMAIL/ai/"), { timeout: 10000 }),
          click("Check status"),
        ]);
        const { status } = await response.json();
        if (status === "DONE") return;
        if (!["QUEUED", "RUNNING"].includes(status)) throw Error(`Unexpected email status: ${status}`);
      }
      throw Error("Email job did not finish");
    };
    const [detail] = await Promise.all([refreshed, finish()]);
    if (detail.status() !== 200) throw Error("Updated email unavailable");
  };
  await checkEmail();
  await click("Rewrite email");
  const [rewrite] = await Promise.all([
    page.waitForResponse(r => r.url().includes("/app-empty/documents/EMAIL/ai?") && r.request().method() === "POST"),
    click("Start"),
  ]);
  const body = JSON.parse(rewrite.request().postData());
  if (rewrite.status() !== 202 || body.operation !== "writeEmail" || body.original?.id !== "draft-email" || Object.keys(body).length !== 3) throw Error("Invalid rewrite request");
  await checkEmail();
  await click("Undo email rewrite");
  const [undo] = await Promise.all([
    page.waitForResponse(r => r.url().includes("/app-empty/documents/EMAIL/changes?") && r.request().method() === "POST"),
    click("Confirm change"),
  ]);
  if (undo.status() !== 200 || JSON.parse(undo.request().postData()).change.operation !== "undoEmailRewrite") throw Error("Email undo failed");
  await click("Refine drafts together");
  await page.getByRole("textbox", { name: /What should change/ }).fill("Shorten these drafts together", { timeout: 10000 });
  const groupResponse = method => page.waitForResponse(r => r.url().includes("/app-empty/document-chat/changes?") && r.request().method() === method, { timeout: 12000 });
  const [group] = await Promise.all([groupResponse("POST"), click("Start")]);
  const command = JSON.parse(group.request().postData());
  if (group.status() !== 202 || command.confirm !== true || Object.keys(command.originals).length !== 3) throw Error("Missing confirmed document set");
  const [checked] = await Promise.all([groupResponse("GET"), click("Check status")]);
  if ((await checked.json()).status !== "DONE") await click("Check status");
  await click("Document conversation");
  await page.getByRole("group", { name: /Shortened all three\./ }).waitFor({ timeout: 10000 });
  await click("Back");
  await click("Close documents");
  await page.getByRole("tab", { name: "Inbox", exact: true }).click({ timeout: 10000 });
  await page.getByRole("button", { name: /Forma Studio correspondence/ }).click({ timeout: 10000 });
  await click("Notes, interviews and history");
  await click("Prepare for interview");
  const prep = method => page.waitForResponse(r => r.url().includes("/app-sent/interview-preparation?") && r.request().method() === method, { timeout: 12000 });
  const [accepted] = await Promise.all([prep("POST"), click("Create checklist")]);
  const payload = JSON.parse(accepted.request().postData());
  if (accepted.status() !== 202 || payload.round?.id !== "local-round" || payload.confirm !== true ||
      accepted.request().headers()["x-vitae-web-session"] !== scope) throw Error("Invalid interview request");
  const [receipt] = await Promise.all([prep("GET"), click("Check checklist status")]);
  if (receipt.request().headers()["idempotency-key"] !== accepted.request().headers()["idempotency-key"]) throw Error("Interview request key changed");
  let outcome = (await receipt.json()).status;
  if (outcome === "QUEUED" || outcome === "RUNNING") {
    const [latest] = await Promise.all([prep("GET"), click("Check checklist status")]);
    outcome = (await latest.json()).status;
  }
  if (outcome !== "DONE") throw Error(`Checklist did not finish: ${outcome}`);
  await page.getByRole("checkbox", { name: /Review the job.*From the posting/s, checked: false }).waitFor({ timeout: 10000 });
  await click("Check requirements");
  const check = method => page.waitForResponse(r => r.url().includes("/app-sent/requirements-check?") && r.request().method() === method, { timeout: 12000 });
  const [started] = await Promise.all([check("POST"), click("Run check")]);
  const headers = started.request().headers();
  if (started.status() !== 202 || !headers["idempotency-key"] || headers["x-vitae-web-session"] !== scope) throw Error("Invalid requirements request");
  for (let i = 0; i < 4; i++) {
    const [result] = await Promise.all([check("GET"), click("Check requirements status")]);
    if (result.request().headers()["idempotency-key"] !== headers["idempotency-key"]) throw Error("Requirements key changed");
    if ((await result.json()).status === "DONE") break;
  }
  await button("1 of 2 requirements covered").waitFor({ timeout: 10000 });
  if (starts !== 1 || errors.length) throw Error(`Unexpected starts or browser errors: ${starts}, ${errors.join("; ")}`);
} finally {
  await browser.close();
}
