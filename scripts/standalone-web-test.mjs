// Launched by TestStandaloneFlutterHTTPS with a disposable HTTPS server.
import { readFileSync } from "node:fs";
import { chromium } from "playwright-core";

const origin = process.argv[2];
const receiver = process.argv[3];
if (!/^https:\/\/127\.0\.0\.1:\d+$/.test(receiver)) throw Error("Expected local webhook fixture");
if (!/^https:\/\/127\.0\.0\.1:\d+$/.test(origin)) throw Error("Expected local Go fixture");
const browser = await chromium.launch();
try {
  const page = await browser.newPage({ ignoreHTTPSErrors: true });
  const errors = [];
  page.on("pageerror", error => errors.push(error.message));
  page.on("console", msg => {
    if (msg.type() === "error" && msg.text().includes("fonts.gstatic.com")) errors.push("External fallback font requested");
    if (msg.type() === "error") console.error(msg.text().slice(0, 250));
  });
  await page.route("**/*", route => {
    const url = new URL(route.request().url());
    if (url.origin === origin) return route.continue();
    errors.push(`Unexpected external request to ${url.origin}`);
    return route.abort();
  });
  await page.goto(origin);
  await page.getByLabel("Password").fill(readFileSync(0, "utf8"));
  const synced = () => page.waitForResponse(response =>
    response.url().startsWith(`${origin}/api/mobile/v1/applications?`) &&
    response.status() === 200
  );
  const [response] = await Promise.all([synced(), page.getByRole("button", { name: "Sign in" }).click()]);
  const headers = response.request().headers();
  if (headers.authorization || !headers["x-vitae-web-session"]) throw Error("Incorrect browser credentials");
  await Promise.all([synced(), page.reload()]);
  await page.locator("flt-glass-pane").waitFor({ state: "attached" });
  // Enable Flutter's accessibility tree so the test acts on named controls.
  await page.locator("flt-semantics-placeholder").evaluate(node => node.click());
  const button = name => page.getByRole("button", { name, exact: true });
  const click = name => button(name).click({ timeout: 10000 });
  const select = name => page.getByRole("menuitem", { name, exact: true }).click({ timeout: 10000 });
  await click("Profile sections");
  await select("Writing settings");
  const timeoutField = page.getByLabel("Timeout, in seconds", { exact: true });
  await timeoutField.click({ timeout: 10000 });
  await timeoutField.pressSequentially("37", { timeout: 10000 });
  await click("Review changes");
  const writingResponse = method => page.waitForResponse(res =>
    res.url() === `${origin}/api/browser/v1/writing-settings` && res.request().method() === method);
  const [savedDefaults, freshDefaults] = await Promise.all([
    writingResponse("POST"), writingResponse("GET"), click("Save for all profiles"),
  ]);
  const saveHeaders = savedDefaults.request().headers();
  const submitted = JSON.parse(savedDefaults.request().postData());
  if (savedDefaults.status() !== 204 || !saveHeaders["idempotency-key"] || saveHeaders.authorization ||
      saveHeaders["x-vitae-web-session"] !== headers["x-vitae-web-session"] || !submitted.confirm ||
      JSON.stringify(submitted.changes) !== '{"aiTimeoutSeconds":"37"}' ||
      (await freshDefaults.json()).values.aiTimeoutSeconds !== "37") throw Error("Writing defaults failed");
  await page.getByRole("button", { name: "Reload writing settings", disabled: false }).waitFor({ timeout: 10000 });
  await click("Back");
  await click("Profile sections");
  await select("Writing guidance");
  await page.getByText(/Résumé.*Tailor a résumé/s).first().click({ timeout: 10000 });
  await button("Back to list").waitFor({ timeout: 10000 });
  const guidance = page.getByRole("textbox", { name: /How to write it/ });
  await guidance.click({ timeout: 10000 });
  const wording = "Use concise examples.";
  // Wait for Flutter to populate the native editor before replacing the default.
  await page.waitForFunction(() => document.activeElement?.matches("textarea") &&
    document.activeElement.value.length > 0, null, { timeout: 10000 });
  await page.locator("textarea:focus").selectText({ timeout: 10000 });
  await page.keyboard.insertText(wording);
  await click("Review and save");
  await page.getByText(wording, { exact: true }).first().waitFor({ timeout: 10000 });
  const guidanceResponse = method => page.waitForResponse(res =>
    res.url() === `${origin}/api/browser/v1/writing-guidance` && res.request().method() === method);
  const guidanceKeys = new Set();
  for (const restore of [false, true]) {
    if (restore) await click("Restore default");
    const [saved, refreshed] = await Promise.all([
      guidanceResponse("POST"), guidanceResponse("GET"),
      click(restore ? "Restore for all profiles" : "Save for all profiles"),
    ]);
    const h = saved.request().headers();
    const body = JSON.parse(saved.request().postData());
    const item = (await refreshed.json()).items.find(row => row.key === "tailor-resume");
    if (saved.status() !== 204 || !h["idempotency-key"] || h.authorization ||
        h["x-vitae-web-session"] !== headers["x-vitae-web-session"] || !body.confirm ||
        body.key !== item.key || body.text !== (restore ? "" : wording) ||
        (restore ? item.mine !== null : item.mine.text !== wording || item.mine.from !== item.version)) {
      throw Error(`Guidance ${restore ? "restore" : "save"} status=${saved.status()} key=${body.key} length=${body.text.length} expected=${wording.length} matched=${item.mine?.text === wording}`);
    }
    guidanceKeys.add(h["idempotency-key"]);
    await page.getByRole("button", { name: "Reload writing guidance", disabled: false }).waitFor({ timeout: 10000 });
  }
  if (guidanceKeys.size !== 2) throw Error("Guidance restore reused the save key");
  await click("Back");
  const notificationResponse = method => page.waitForResponse(res =>
    res.url() === `${origin}/api/browser/v1/notification-preferences` && res.request().method() === method);
  await click("Profile sections");
  const [initialNotifications] = await Promise.all([notificationResponse("GET"), select("Notification preferences")]);
  let channel = (await initialNotifications.json()).channels[0];
  const notificationKeys = new Set();
  async function confirmNotification(change, confirm) {
    const [saved, refreshed] = await Promise.all([
      notificationResponse("POST"), notificationResponse("GET"), click(confirm),
    ]);
    const h = saved.request().headers();
    const body = JSON.parse(saved.request().postData());
    const expected = { ...change, revision: channel.revision, id: channel.id, confirm: true };
    if (saved.status() !== 204 || !h["idempotency-key"] || h.authorization ||
        h["x-vitae-web-session"] !== headers["x-vitae-web-session"] ||
        Object.entries(expected).some(([key, value]) => body[key] !== value)) {
      throw Error(`Unexpected notification request: ${change.action}`);
    }
    notificationKeys.add(h["idempotency-key"]);
    const next = (await refreshed.json()).channels[0];
    if (next.revision === channel.revision || next.id !== channel.id ||
        next.paused !== (change.action === "resume" ? false : channel.paused) ||
        next.failures !== (change.action === "resume" ? 0 : channel.failures) ||
        next.onlyNew !== (change.onlyNew ?? channel.onlyNew) ||
        next.events["agent.run.finished"] !== (change.on ?? channel.events["agent.run.finished"])) {
      throw Error(`Notification preference did not persist: ${change.action}`);
    }
    channel = next;
  }
  await click("Resume channel");
  await confirmNotification({ action: "resume" }, "Resume for all profiles");
  await page.getByRole("switch", { name: /Only when/ }).click({ timeout: 10000 });
  await confirmNotification({ action: "onlyNew", onlyNew: false }, "Turn off for all profiles");
  await page.getByRole("switch", { name: /Agent run finished/ }).click({ timeout: 10000 });
  await confirmNotification({ action: "event", event: "agent.run.finished", on: false }, "Turn off for all profiles");
  if (notificationKeys.size !== 3) throw Error("Notification changes reused a key");
  await page.getByRole("switch", { name: /Agent run finished/, checked: false, disabled: false }).waitFor({ timeout: 10000 });
  await click("Rotate signing key");
  const [rotation, rotatedPreferences] = await Promise.all([
    page.waitForResponse(res => res.url() === `${origin}/api/browser/v1/webhook-key/rotate`),
    notificationResponse("GET"), click("Rotate for all profiles"),
  ]);
  const rotationBody = rotation.request().postDataJSON();
  const rotatedChannel = (await rotatedPreferences.json()).channels[0];
  if (rotation.status() !== 204 || !rotation.request().headers()["idempotency-key"] ||
      !rotationBody.confirm || rotationBody.id !== channel.id || rotationBody.revision !== channel.revision ||
      rotatedChannel.revision === channel.revision || rotatedChannel.id !== channel.id) {
    throw Error("Webhook rotation failed");
  }
  await click("Copy signing key");
  const [disclosure] = await Promise.all([
    page.waitForResponse(res => res.url() === `${origin}/api/browser/v1/webhook-key`),
    click("Continue"),
  ]);
  if (disclosure.status() !== 200 || !disclosure.headers()["cache-control"]?.includes("no-store") ||
      disclosure.request().postDataJSON().revision !== rotatedChannel.revision ||
      !/^whsec_[A-Za-z0-9_-]{43}$/.test((await disclosure.json()).secret)) {
    throw Error("Webhook signing key request failed");
  }
  // Leave the host clipboard untouched, even for the disposable test key.
  await button("Copy to clipboard").waitFor({ timeout: 10000 });
  await click("Cancel");
  await click("Back");
  await click("Profile sections");
  await select("Delivery log");
  await page.getByText(/Send a test.*Fixture alerts.*Failed.*4 attempts/s).first().waitFor({ timeout: 10000 });
  await click("Back");
  await click("Profile sections");
  const channelResponse = method => page.waitForResponse(res =>
    res.url() === `${origin}/api/browser/v1/notification-channels` && res.request().method() === method,
  { timeout: 12000 });
  const [list] = await Promise.all([channelResponse("GET"), select("Notification channels")]);
  const initialChannels = await list.json();
  const changeChannel = async (label, action, revision) => {
    const [write, read] = await Promise.all([channelResponse("POST"), channelResponse("GET"), click(label)]);
    const body = write.request().postDataJSON();
    const view = await read.json();
    if (write.status() !== 204 || !body.confirm || body.action !== action || body.revision !== revision ||
        !write.request().headers()["idempotency-key"] || view.channels.some(c => "config" in c || "secret" in c)) {
      throw Error(`Channel ${action} failed`);
    }
    await page.getByRole("button", { name: "Reload notification channels", disabled: false }).waitFor({ timeout: 10000 });
    return view.channels;
  };
  await click("Add channel");
  await page.getByRole("checkbox", { name: "Webhook" }).click({ timeout: 10000 });
  const channelInput = async (name, text) => {
    await page.getByRole("textbox", { name, exact: true }).click({ timeout: 10000 });
    await page.locator("input:focus").fill(text, { timeout: 10000 });
  };
  await channelInput("Name", "Temporary channel");
  await channelInput("Address", `${receiver}/events`);
  await click("Add channel");
  const createdChannels = await changeChannel("Add for all profiles", "create", initialChannels.revision);
  if (createdChannels.length !== 2 || createdChannels[1].name !== "Temporary channel" || !createdChannels[1].hasSecret) throw Error("Missing channel");
  await page.getByRole("group", { name: /^Temporary channel/ }).getByRole("button", { name: "Edit" }).click({ timeout: 10000 });
  await page.getByRole("switch", { name: /Replace destination/ }).focus({ timeout: 10000 });
  await page.keyboard.press("Shift+Tab");
  await page.waitForFunction(() => document.activeElement?.value === "Temporary channel", null, { timeout: 10000 });
  await page.locator("input:focus").selectText({ timeout: 10000 });
  await page.keyboard.insertText("Renamed channel");
  await click("Save changes");
  const renamed = await changeChannel("Save for all profiles", "update", createdChannels[1].revision);
  if (renamed[1].name !== "Renamed channel" || renamed[1].id !== createdChannels[1].id) throw Error("Rename failed");
  const sampleButton = page.getByRole("group", { name: /^Renamed channel/ }).getByRole("button", { name: "Send a test" });
  await sampleButton.click({ timeout: 10000 });
  await click("Cancel");
  await sampleButton.click({ timeout: 10000 });
  const [sample, afterSample] = await Promise.all([
    page.waitForResponse(res => res.url() === `${origin}/api/browser/v1/notification-test`, { timeout: 12000 }),
    channelResponse("GET"), click("Send once"),
  ]);
  const tested = (await afterSample.json()).channels[1];
  if (sample.status() !== 200 || (await sample.json()).status !== "SENT" || !sample.request().headers()["idempotency-key"] ||
      sample.request().postDataJSON().revision !== renamed[1].revision || tested.deliveries !== 1 || tested.active !== 0) {
    throw Error("Sample delivery failed");
  }
  await page.getByRole("group", { name: /^Renamed channel/ }).getByRole("button", { name: "Delete" }).click({ timeout: 10000 });
  const remaining = await changeChannel("Delete for all profiles", "delete", tested.revision);
  if (remaining.length !== 1 || remaining[0].id !== channel.id) throw Error("Channel removal failed");
  await click("Back");
  await click("Profile sections");
  await select("Résumé settings");
  const fit = page.getByRole("switch", { name: /Fit to one page/ });
  await fit.click({ timeout: 10000 });
  const [preferences] = await Promise.all([
    page.waitForResponse(res => res.url().startsWith(`${origin}/api/mobile/v1/profile/resume-settings?`) &&
      res.request().method() === "POST"),
    click("Save changes"),
  ]);
  if (preferences.status() !== 204 || !preferences.request().headers()["idempotency-key"]) {
    throw Error(`Browser résumé settings failed: ${preferences.status()}`);
  }
  await page.getByRole("switch", { name: /Fit to one page/, checked: true, disabled: false }).waitFor({ timeout: 10000 });
  await click("Back");
  await click("Profile sections");
  await select("Résumé sections");
  const [layout] = await Promise.all([
    page.waitForResponse(res => res.url().startsWith(`${origin}/api/mobile/v1/profile/resume-sections?`) &&
      res.request().method() === "POST"),
    page.getByRole("switch", { name: /Print link addresses/ }).click({ timeout: 10000 }),
  ]);
  if (layout.status() !== 204 || !layout.request().headers()["idempotency-key"]) {
    throw Error(`Browser résumé layout failed: ${layout.status()}`);
  }
  await page.getByRole("switch", { name: /Print link addresses/, checked: true, disabled: false }).waitFor({ timeout: 10000 });
  await click("Back");
  await click("Profile sections");
  await select("Résumé themes");
  const [copy] = await Promise.all([
    page.waitForResponse(res => res.url().startsWith(`${origin}/api/mobile/v1/profile/themes?`) &&
      res.request().method() === "POST"),
    click("Duplicate theme"),
  ]);
  if (copy.status() !== 204 || !copy.request().headers()["idempotency-key"]) {
    throw Error(`Theme copy failed: ${copy.status()}`);
  }
  await button("Delete theme").waitFor({ timeout: 10000 });
  const [themeDownload] = await Promise.all([page.waitForEvent("download", { timeout: 10000 }), click("Export theme")]);
  const themeBytes = readFileSync(await themeDownload.path());
  const file = JSON.parse(themeBytes.toString("utf8"));
  if (file.format !== "dossier-theme" || file.version !== 4 || file.theme.name !== "Editorial copy" ||
      "id" in file.theme || "builtIn" in file.theme || !themeDownload.suggestedFilename().endsWith(".dossier-theme.json")) {
    throw Error("Invalid theme file");
  }
  const [chooser] = await Promise.all([page.waitForEvent("filechooser", { timeout: 10000 }), click("Import theme")]);
  await chooser.setFiles({ name: themeDownload.suggestedFilename(), mimeType: "application/json", buffer: themeBytes });
  await themeDownload.delete();
  const [imported, reloaded] = await Promise.all([
    ...["POST", "GET"].map(method => page.waitForResponse(res =>
      res.url().startsWith(`${origin}/api/mobile/v1/profile/themes?`) && res.request().method() === method)),
    click("Import"),
  ]);
  const library = await reloaded.json();
  const copies = library.themes.filter(theme => !theme.builtIn && theme.name === file.theme.name);
  if (imported.status() !== 204 || JSON.parse(imported.request().postData()).file !== themeBytes.toString("utf8") ||
      copies.length !== 2 || !copies.some(theme => theme.id === library.baseId)) {
    throw Error("Theme import did not select a new copy");
  }
  await button("Delete theme").waitFor({ timeout: 10000 });
  await click("Back");
  await click("Profile sections");
  await select("Custom sections");
  await click("Original custom section");
  await page.getByRole("button", { name: /Edit section/ }).click({ timeout: 10000 });
  await page.getByRole("button", { name: /How it looks on resumes/ }).click({ timeout: 10000 });
  await page.getByLabel("Inline", { exact: true }).click({ timeout: 10000 });
  await click("Save");
  const [formatResult] = await Promise.all([
    page.waitForResponse(res => res.url().includes("/profile/custom-section-format?") && res.request().method() === "POST"),
    click("Change format"),
  ]);
  if (formatResult.status() !== 204 || !formatResult.request().headers()["idempotency-key"] ||
      !JSON.parse(formatResult.request().postData()).confirmDrafts) throw Error("Custom format change failed");
  await page.getByRole("button", { name: /Edit section.*Inline/s, disabled: false }).waitFor({ timeout: 10000 });
  await page.getByRole("button", { name: "All sections", disabled: false }).waitFor({ timeout: 10000 });
  await click("All sections");
  await page.getByRole("button", { name: "Add section", exact: true, disabled: false }).waitFor({ timeout: 10000 });
  // The pointer remains over the replaced leading icon. Its tooltip can
  // contribute a second "Back" to the accessible name while hovered.
  await Promise.all([synced(), click(/^Back(?: Back)?$/)]);
  if (process.env.DOSSIER_TEST_CHROMIUM) {
    const download = async (action, suffix, signature) => {
      const [file] = await Promise.all([page.waitForEvent("download"), action()]).catch(async error => {
        console.error(await page.locator("body").ariaSnapshot(), errors);
        throw error;
      });
      const data = readFileSync(await file.path());
      if (!file.suggestedFilename().endsWith(suffix) || !data.subarray(0, signature.length).equals(Buffer.from(signature))) {
        throw Error(`Invalid ${suffix} download`);
      }
      await file.delete();
      return file.suggestedFilename();
    };
    await click("Profile sections");
    await download(() => select("Base résumé PDF"), ".pdf", "%PDF-");
    await click("Profile sections");
    await select("Export tailored PDFs");
    // The authenticated export renders several PDFs serially with a 120s
    // budget. Allow response transfer within the client's 155s deadline.
    const archiveStart = Date.now();
    const [prepared] = await Promise.all([
      page.waitForResponse(res => res.url().startsWith(`${origin}/api/mobile/v1/profile/documents.zip?`), { timeout: 155000 }),
      click("Prepare ZIP"),
    ]);
    console.log(`PDF archive response: ${Date.now() - archiveStart}ms`);
    if (prepared.status() !== 200) throw Error(`ZIP preparation failed: ${prepared.status()}`);
    await download(() => click("Save ZIP"), ".zip", "PK\x03\x04");
    await page.getByRole("tab", { name: "Docs", exact: true }).click({ timeout: 10000 });
    await page.getByRole("button", { name: /Review documents for Forma Studio/ }).click({ timeout: 10000 });
    await page.getByRole("button", { name: /Resume.*versions/s }).click({ timeout: 10000 });
    await click("PDF style");
    await click("Cancel");
    await click("PDF style");
    await button("Download styled PDF").waitFor({ timeout: 10000 });
    await click("Theme Saved theme");
    await page.getByLabel("Classic", { exact: true }).click({ timeout: 10000 });
    const [filename, styled] = await Promise.all([
      download(() => click("Download styled PDF"), ".pdf", "%PDF-"),
      page.waitForResponse(res => res.url().includes("/app-sent/documents/RESUME/pdf?")),
    ]);
    if (new URL(styled.url()).searchParams.get("themeId") !== "classic" || !filename.includes("Forma Studio")) {
      throw Error("Styled PDF did not use the selected theme and server filename");
    }
    const [, original] = await Promise.all([
      download(() => click("Download PDF"), ".pdf", "%PDF-"),
      page.waitForResponse(res => res.url().includes("/app-sent/documents/RESUME/pdf?")),
    ]);
    if (new URL(original.url()).searchParams.has("themeId")) throw Error("Temporary theme persisted");
    await click("Close documents");
  }
  await page.getByRole("tab", { name: "Docs", exact: true }).click({ timeout: 10000 });
  await page.getByRole("button", { name: /Review documents for Paper Works/ }).click({ timeout: 10000 });
  await click("Draft appearance");
  await click("Document theme Profile theme");
  await page.getByLabel("Classic", { exact: true }).click({ timeout: 10000 });
  const [appearance] = await Promise.all([
    page.waitForResponse(res => res.url().includes("/web-style/draft-appearance?") && res.request().method() === "POST"),
    synced(),
    click("Save appearance"),
  ]);
  if (appearance.status() !== 204 || !appearance.request().headers()["idempotency-key"]) {
    throw Error(`Draft appearance failed: ${appearance.status()}`);
  }
  await click("Draft appearance");
  await button("Document theme Classic").waitFor({ timeout: 10000 });
  await click("Close");
  await click("Draft sections");
  const editDraft = async (action, trigger) => {
    const [result] = await Promise.all([
      page.waitForResponse(res => res.url().includes("/web-style/draft-sections?") && res.request().method() === "POST"),
      trigger(),
    ]);
    if (result.status() !== 204 || JSON.parse(result.request().postData()).action !== action ||
        !result.request().headers()["idempotency-key"]) throw Error(`Draft section ${action} failed`);
  };
  await editDraft("LABEL", () => page.getByRole("switch", { name: /Print link addresses/, checked: true }).click({ timeout: 10000 }));
  await click("Use base résumé layout");
  const [resetLayout] = await Promise.all([
    page.waitForResponse(res => res.url().includes("/web-style/draft-sections?") && res.request().method() === "GET"),
    editDraft("FOLLOW", () => click("Follow base")),
  ]);
  if ((await resetLayout.json()).followsBase !== true) throw Error("Draft did not resume following base layout");
  await page.getByRole("switch", { name: /Print link addresses/, checked: true, disabled: false }).waitFor({ timeout: 10000 });
  await Promise.all([synced(), click("Back")]);
  const changePart = async (operation, versionCount) => {
    await page.getByRole("button", { name: new RegExp(`Resume.*${versionCount} versions`, "s") }).click({ timeout: 10000 });
    if (operation === "putBack") await page.getByRole("button", {name: /Left out \(1\)/}).click({timeout: 10000});
    await click(operation === "putBack" ? "Put back Summary" : "Leave out Summary");
    const refreshed = synced().catch(() => null);
    const [saved] = await Promise.all([
      page.waitForResponse(res => res.url().includes("/web-style/documents/RESUME/changes?")),
      click("Confirm change"),
    ]);
    const body = JSON.parse(saved.request().postData());
    if (saved.status() !== 200 || !saved.request().headers()["idempotency-key"] ||
        body.change.operation !== operation || body.change.unitId !== "summary") {
      throw Error(`Draft ${operation}: HTTP ${saved.status()}, ${body.change.operation}, ${body.change.unitId}, key: ${Boolean(saved.request().headers()["idempotency-key"])}`);
    }
    if (!await refreshed) throw Error("Application revision did not refresh");
  };
  await changePart("leaveOut", 2);
  await changePart("putBack", 3);
  for (const count of [4, 5]) {
    await click("Document history");
    await click("Undo latest change");
    const [saved] = await Promise.all([
      page.waitForResponse(res => res.url().includes("/web-style/document-restore?")),
      synced(),
      click("Confirm restore"),
    ]);
    const targets = JSON.parse(saved.request().postData()).documents;
    if (saved.status() !== 200 || targets.length !== 1 || targets[0].documentId !== "web-resume" ||
        !saved.request().headers()["idempotency-key"] || !saved.request().headers()["x-vitae-web-session"]) {
      throw Error(`History restore failed: ${saved.status()}`);
    }
    await page.getByRole("button", { name: new RegExp(`Resume.*${count + 1} versions`, "s") }).waitFor({ timeout: 10000 });
  }
  await click("Message about posting");
  await page.getByLabel("Message", { exact: true }).fill("Can I edit this posting?", { timeout: 10000 });
  const [postingReply] = await Promise.all([
    page.waitForResponse(res => res.url().includes("/web-style/document-chat/posting?")),
    click("Save message"),
  ]);
  if (postingReply.status() !== 204 || !postingReply.request().headers()["idempotency-key"] ||
      !postingReply.request().headers()["x-vitae-web-session"]) throw Error("Missing posting reply or browser scope");
  await click("Undo reply");
  await click("Cancel");
  await click("Undo reply");
  const [undo] = await Promise.all([
    page.waitForResponse(res => res.url().includes("/web-style/document-chat?") && res.request().method() === "POST"),
    synced(),
    click("Confirm undo"),
  ]);
  const undoBody = JSON.parse(undo.request().postData());
  if (undo.status() !== 204 || undoBody.messageId !== "web-reply" || !undoBody.confirm ||
      !undo.request().headers()["idempotency-key"] || !undo.request().headers()["x-vitae-web-session"]) {
    throw Error(`Reply undo failed: ${undo.status()}`);
  }
  await page.getByRole("button", { name: /Resume.*7 versions/s }).waitFor({ timeout: 10000 });
  await click("Draft sections");
  const additions = method => page.waitForResponse(res => res.url().includes("/web-style/draft-section-additions?") && res.request().method() === method);
  const [preview] = await Promise.all([additions("GET"), click("Add from profile")]);
  const selection = await preview.json();
  const certificate = selection.choices.find(item => item.key === "certifications");
  if (!certificate || JSON.stringify(selection).includes("Accessibility Specialist")) throw Error("Invalid section preview");
  await page.getByText(certificate.name, { exact: true }).click({ timeout: 10000 });
  const [added] = await Promise.all([
    additions("POST"),
    page.waitForResponse(res => res.url().includes("/web-style/draft-sections?") && res.request().method() === "GET"),
    click("Add to draft"),
  ]);
  const addition = JSON.parse(added.request().postData());
  if (added.status() !== 204 || addition.section !== certificate.key || !addition.confirm || addition.revision !== selection.revision ||
      !added.request().headers()["idempotency-key"] || !added.request().headers()["x-vitae-web-session"]) throw Error("Profile section addition failed");
  await page.getByRole("button", { name: "New section for this draft", disabled: false }).waitFor({ timeout: 10000 });
  await Promise.all([synced(), click("Back")]);
  await page.getByRole("button", { name: /Resume.*8 versions/s }).waitFor({ timeout: 10000 });
  await click("Draft sections");
  await click("New section for this draft");
  const fillDraft = async (label, value, initial) => {
    const field = page.getByLabel(label, { exact: true });
    await field.click({ timeout: 10000 });
    if (initial !== undefined) {
      await page.waitForFunction(text => document.activeElement?.value === text, initial, { timeout: 10000 });
      await page.locator("input:focus, textarea:focus").selectText({ timeout: 10000 });
      await page.keyboard.insertText(value);
      await page.waitForFunction(text => document.activeElement?.value === text, value, { timeout: 10000 });
      return;
    }
    // Flutter enables Review on text changes; exercise the actual keyboard
    // path, including replacement of prefilled header values.
    await field.press("ControlOrMeta+a", { timeout: 10000 });
    await field.pressSequentially(value, { timeout: 10000 });
  };
  await fillDraft("Section name", "Local talks");
  await click("Next: first item");
  await fillDraft("Title", "Draft workshop");
  await click("Review section");
  await click("Keep editing");
  await click("Review section");
  const [created, refreshedLayout] = await Promise.all([
    page.waitForResponse(res => res.url().includes("/web-style/draft-custom-sections?") && res.request().method() === "POST"),
    page.waitForResponse(res => res.url().includes("/web-style/draft-sections?") && res.request().method() === "GET"),
    click("Create section"),
  ]);
  if (created.status() !== 204 || !created.request().headers()["idempotency-key"] ||
      !created.request().headers()["x-vitae-web-session"]) throw Error(`Draft-only section failed: ${created.status()}`);
  if (refreshedLayout.status() !== 200 || !(await refreshedLayout.json()).rows.some(row => row.name === "Local talks" && !row.hidden)) {
    throw Error(`Missing custom section after refresh: ${refreshedLayout.status()}`);
  }
  await click("Add item to custom section");
  await page.getByText("Local talks (Entries)", { exact: true }).click({ timeout: 10000 });
  await fillDraft("Title", "Second workshop");
  await click("Review item");
  const [appended] = await Promise.all([
    page.waitForResponse(res => res.url().includes("/web-style/draft-custom-items?") && res.request().method() === "POST"),
    page.waitForResponse(res => res.url().includes("/web-style/draft-sections?") && res.request().method() === "GET"),
    click("Add item"),
  ]);
  if (appended.status() !== 204 || !appended.request().headers()["idempotency-key"] ||
      !appended.request().headers()["x-vitae-web-session"]) throw Error(`Draft item failed: ${appended.status()}`);
  const saveEntry = async (path, label) => {
    const [saved] = await Promise.all([
      page.waitForResponse(res => res.url().includes(`/web-style/${path}?`) && res.request().method() === "POST"),
      page.waitForResponse(res => res.url().includes("/web-style/draft-sections?") && res.request().method() === "GET"),
      click(label),
    ]);
    if (saved.status() !== 204 || !saved.request().headers()["idempotency-key"] ||
        !saved.request().headers()["x-vitae-web-session"]) throw Error(`${path}: ${saved.status()}`);
    if (path === "draft-entry-details") {
      const body = JSON.parse(saved.request().postData());
      if (body.entry.name !== "Private studio" || !body.skillsRevision || !Array.isArray(body.skills) ||
          body.skills.length !== 0) throw Error("Expected title and hidden skills in one request");
    }
  };
  await click("Add a résumé entry");
  await page.getByText("Publications", { exact: true }).last().click({ timeout: 10000 });
  await fillDraft("Citation", "Workshop report");
  await click("Review entry");
  await saveEntry("draft-entries", "Add entry");
  await click("Copy to shared profile");
  await page.getByText('Publications: Publication "Workshop report"', { exact: true }).click({ timeout: 10000 });
  await saveEntry("draft-profile-push", "Copy entry");
  await click("Copy to shared profile");
  await page.getByText("Local talks: Second workshop · new section", { exact: true }).click({ timeout: 10000 });
  await saveEntry("draft-profile-push", "Copy entry");
  await click("Update from profile");
  await page.getByText("Add · Projects: Open studio project", { exact: true }).click({ timeout: 10000 });
  await saveEntry("draft-profile-pull", "Add to draft");
  await click("Edit résumé header");
  await fillDraft("Headline", "Studio designer");
  await click("Review");
  await saveEntry("draft-header", "Save header");
  await click("Edit résumé header");
  await click("Use profile header");
  await saveEntry("draft-header", "Replace header");
  await click("Edit entry details");
  await page.getByText("Projects: Open studio project", { exact: true }).click({ timeout: 10000 });
  await fillDraft("Project name", "Private studio", "Open studio");
  await click("Edit linked skills");
  await click("Hide all skills");
  await click("Use selection");
  await click("Review details");
  await saveEntry("draft-entry-details", "Save details");
  await click("Choose entry skills");
  await page.getByText("Skills: Private studio project", { exact: true }).click({ timeout: 10000 });
  await click("Use entry order");
  await saveEntry("draft-entry-skills", "Save skills");
  await click("Sync résumé from profile");
  await page.getByText("Add: Workshop project", { exact: true }).waitFor({ timeout: 10000 });
  await saveEntry("draft-profile-sync", "Apply sync");
  await page.getByRole("button", { name: "New section for this draft", disabled: false }).waitFor({ timeout: 10000 });
  await Promise.all([synced(), click("Back")]);
  await page.getByRole("button", { name: /Resume.*19 versions/s }).waitFor({ timeout: 10000 });
  await click("Close documents");
  await page.getByRole("button", { name: /Review documents for Forma Studio/ }).click({ timeout: 10000 });
  await click("Edit sent copy");
  await click("Saved résumé layout");
  await page.getByRole("switch", { name: /Print link addresses/, checked: false }).click({ timeout: 10000 });
  const [sentLayout] = await Promise.all([
    page.waitForResponse(res => res.url().includes("/app-sent/sent-sections?") && res.request().method() === "POST"),
    page.waitForResponse(res => res.url().includes("/app-sent/sent-sections?") && res.request().method() === "GET"),
    click("Update layout"),
  ]);
  if (sentLayout.status() !== 204 || !sentLayout.request().headers()["idempotency-key"] ||
      !sentLayout.request().headers()["x-vitae-web-session"] ||
      JSON.parse(sentLayout.request().postData()).confirm !== true) throw Error("Sent layout failed");
  await page.getByRole("switch", { name: /Print link addresses/, checked: true, disabled: false }).waitFor({ timeout: 10000 });
  await click("Back");
  await click("Choose entry skills");
  await page.getByText("Skills: Role", { exact: true }).click({ timeout: 10000 });
  await click("Hide all skills");
  const [sentSkills] = await Promise.all([
    page.waitForResponse(res => res.url().includes("/app-sent/sent-entry-skills?") && res.request().method() === "POST"),
    click("Save skills"),
  ]);
  if (sentSkills.status() !== 204 || !sentSkills.request().headers()["idempotency-key"] ||
      !sentSkills.request().headers()["x-vitae-web-session"] ||
      JSON.stringify(JSON.parse(sentSkills.request().postData()).skills) !== "[]") throw Error("Sent skills failed");
  await click("Edit résumé header");
  await fillDraft("Headline", "Web correction");
  await click("Review");
  const [sentHeader] = await Promise.all([
    page.waitForResponse(res => res.url().includes("/app-sent/sent-header?") && res.request().method() === "POST"),
    click("Save header"),
  ]);
  if (sentHeader.status() !== 204 || !sentHeader.request().headers()["idempotency-key"] ||
      !sentHeader.request().headers()["x-vitae-web-session"]) throw Error("Sent copy save failed");
  // Flutter also announces this status in a separate live region.
  await page.getByText("Sent copy updated. Nothing was resent.", { exact: true }).last().waitFor({ timeout: 10000 });
  await click("Update from profile");
  await page.getByText("Add · Projects: Workshop project", { exact: true }).click({ timeout: 10000 });
  const [sentImport] = await Promise.all([
    page.waitForResponse(res => res.url().includes("/app-sent/sent-profile-pull?") && res.request().method() === "POST"),
    click("Add to saved copy"),
  ]);
  if (sentImport.status() !== 204 || !sentImport.request().headers()["idempotency-key"] ||
      !sentImport.request().headers()["x-vitae-web-session"] ||
      JSON.parse(sentImport.request().postData()).unitId !== "project:web-extra") throw Error("Sent import failed");
  await page.getByRole("button", { name: "Update from profile", disabled: false }).waitFor({ timeout: 10000 });
  await click("Sync résumé from profile");
  await click("Cancel");
  await click("Sync résumé from profile");
  const [sentSync] = await Promise.all([
    page.waitForResponse(res => res.url().includes("/app-sent/sent-profile-sync?") && res.request().method() === "POST"),
    click("Apply sync"),
  ]);
  if (sentSync.status() !== 204 || !sentSync.request().headers()["idempotency-key"] ||
      !sentSync.request().headers()["x-vitae-web-session"] ||
      JSON.stringify(JSON.parse(sentSync.request().postData()).take) !== "[]") throw Error("Sent sync failed");
  await page.getByRole("button", { name: "Sync résumé from profile", disabled: false }).waitFor({ timeout: 10000 });
  for (const first of [true, false]) {
    if (first) {
      await click("New section for this copy");
      await fillDraft("Section name", "Saved talks");
      await click("Next: first item");
    } else {
      await click("Add item to custom section");
      await page.getByText("Saved talks (Entries)", { exact: true }).click({ timeout: 10000 });
    }
    await fillDraft("Title", first ? "Opening talk" : "Closing talk");
    await click(first ? "Review section" : "Review item");
    const path = first ? "sent-custom-sections" : "sent-custom-items";
    const [response] = await Promise.all([
      page.waitForResponse(res => res.url().includes(`/app-sent/${path}?`) && res.request().method() === "POST"),
      click(first ? "Create section" : "Add item"),
    ]);
    if (response.status() !== 204 || !response.request().headers()["idempotency-key"] ||
        !response.request().headers()["x-vitae-web-session"]) throw Error(`Failed ${path}`);
    await page.getByRole("button", { name: "Add item to custom section", disabled: false }).waitFor({ timeout: 10000 });
  }
  await click("Back");
  await click("Close documents");
  await page.getByRole("tab", { name: "Track", exact: true }).click({ timeout: 10000 });
  await click("Agent drafts");
  await click("Dismiss");
  await click("Cancel");
  await click("Dismiss");
  const [dismissal] = await Promise.all([
    page.waitForResponse(res => res.url().startsWith(`${origin}/api/mobile/v1/agent-drafts/web-dismiss?`)),
    click("Delete draft"),
  ]);
  if (dismissal.status() !== 204 || !dismissal.request().headers()["idempotency-key"]) {
    throw Error(`Browser dismissal failed: ${dismissal.status()}`);
  }
  await page.getByText("No drafts awaiting review", { exact: true }).waitFor({ timeout: 10000 });
  await click("Close agent drafts");
  await page.getByRole("tab", { name: "Inbox", exact: true }).click({ timeout: 10000 });
  await page.getByRole("button", { name: /Forma Studio correspondence/ }).click({ timeout: 10000 });
  await click("Clear interview date");
  const [date] = await Promise.all([
    page.waitForResponse(res => res.url().includes("/app-sent/interview-date?")),
    click("Clear date"),
  ]);
  if (date.status() !== 204 || !date.request().headers()["idempotency-key"] ||
      !date.request().headers()["x-vitae-web-session"] || JSON.parse(date.request().postData()).at !== null) {
    throw Error(`Local interview removal failed: ${date.status()}`);
  }
  await Promise.all([synced(), click("Done")]);
  await button("Set interview date").waitFor({ timeout: 10000 });
  await click("Saved message");
  const messageBody = page.getByRole("textbox", { name: /Message body/ });
  await messageBody.click({ timeout: 10000 });
  await messageBody.fill("Checking in on the role", { timeout: 10000 });
  const [message] = await Promise.all([
    page.waitForResponse(res => res.url().includes("/app-sent/message-draft?") && res.request().method() === "POST"),
    synced(),
    click("Save message"),
  ]);
  if (message.status() !== 204 || !message.request().headers()["idempotency-key"] ||
      !message.request().headers()["x-vitae-web-session"] || message.request().headers().authorization) {
    throw Error(`Browser draft change failed: ${message.status()}`);
  }
  await click("Draft latest reply");
  const editor = page.getByRole("textbox", { name: /Your reply/ });
  await editor.fill("Wednesday works.", { timeout: 10000 });
  const [saved] = await Promise.all([
    page.waitForResponse(res => res.url().includes("/app-sent/gmail/draft?") && res.request().method() === "POST"),
    click("Save draft"),
  ]);
  if (saved.status() !== 200) throw Error(`Browser reply save failed: ${saved.status()}`);
  await editor.waitFor({ state: "hidden", timeout: 10000 });
  await click("Close");
  await click("Manage saved mail");
  const openMail = () => page.getByRole("button", { name: /Portfolio review/ }).click({ timeout: 10000 });
  await openMail();
  await click("No reply needed");
  await click("Cancel");
  await click("No reply needed");
  const [handled] = await Promise.all([
    page.waitForResponse(res => res.url().startsWith(`${origin}/api/mobile/v1/inbox/messages?`) &&
      res.request().method() === "POST"),
    click("Confirm"),
  ]);
  if (handled.status() !== 204 || !handled.request().headers()["idempotency-key"]) {
    throw Error(`Browser mail update failed: ${handled.status()}`);
  }
  await openMail();
  await button("Reopen").waitFor({ timeout: 10000 });
  const pairing = await page.request.post(`${origin}/api/mobile/v1/pairings`, {
    data: { deviceName: "Browser test phone" },
  });
  if (pairing.status() !== 201) throw Error("Pairing creation failed");
  const { id, code, secret } = await pairing.json();
  await page.goto(`${origin}/pair?id=${id}`);
  await page.getByLabel(/Six-digit code/).fill(code);
  await page.getByRole("button", { name: "Approve device" }).click();
  await page.getByRole("heading", { name: "Approved" }).waitFor();
  const exchange = await page.request.post(`${origin}/api/mobile/v1/pairings/${id}/exchange`, {
    data: { secret },
  });
  if (exchange.status() !== 200) throw Error("Approved phone could not connect");
  await page.getByRole("button", { name: "Sign out" }).click();
  await page.getByLabel("Password").waitFor();
  if ((await page.request.get(`${origin}/api/browser/v1/session`)).status() !== 401) {
    throw Error("Sign out left the browser connected");
  }
  if (errors.length) throw Error(errors.join("\n"));
} finally {
  await browser.close();
}
