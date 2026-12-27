# Dossier Mobile — Flutter implementation plan

**Opt-in workflows:** Find can search enabled portals and request a score for one profile and complete posting. External scoring services require a separate opt-in. Searches populate the shared library. Score status checks are explicit and unresolved scores remain blocked. Track → Agent drafts can request preparation for a complete candidate scored for an explicitly assigned profile, then show prepared text and unverified claims before a decision. Skills supports adding, regrouping and removing entries. Saved matches offer skill confirmation with optional role evidence. Inbox can page through linked or shared unlinked saved mail, move threads, handle or reopen incoming messages, and dismiss unlinked messages. Web and mobile initial sends and follow-ups reserve delivery before Gmail dispatch. See [configuration and rollout constraints](BACKEND.md).

**Decision:** Build one Android and iOS app. Open on **Daybook** and use the other five approved designs for their respective tasks. Keep Dossier’s warm paper, dark ink, serif headings, handwritten notes and application-stage colours. Let the user change fonts without changing their exported documents.

**Status:** Native Flutter opens paired sessions in Track or directly in Docs. Today, Week, Inbox and Find share the selected live profile. Inbox and Find require server capabilities. The six-screen demo stays separate. Next.js serves `/pair` and an opt-in `/api/mobile/v1` bridge in the original configuration. The [standalone Go pilot](STANDALONE.md) can pair devices, host live Flutter Web, edit and restore documents, review prepared drafts and manage [saved mail](STANDALONE.md#saved-mail). Next legacy web jobs remain separately owned; opted-in Go workers execute unit and whole-document native commands. See [service flags and limits](BACKEND.md#optional-mobile-services-in-080) and [the mobile contract](../backend/openapi.yaml).

On both databases, Go first-send snapshots matched Prisma for drafts following the profile and for hand-edited drafts. Tests also verified direct Sent and Interview creation, an open profile edit, a stale send during a web application edit and web undo of Go sends. PostgreSQL first sends from Go and Next now keep a consistent snapshot when a profile edit commits between reads. New status events share an undo order across both writers, including backdated and equal-time events. [Legacy history and coordinated upgrades](BACKEND.md#status-history-compatibility) still require a rollout rehearsal. Device handoff, native rendering, live-provider and Google account verification, and store release remain pending.

**AI execution decision:** Both runtimes can coexist with explicit ownership. Go's independently configured standalone workers execute only registered Go-created unit or whole-document commands. Legacy `write-document`, `refine` and `regenerate-unit` jobs retain their original Next executor. `MobileRegenerationAttempt` still records attempts without replacing `Job` or the v1 response. Provider reservation precedes discovery, message loading and export coordination, and recovery never retries unknown outcomes. Never overlap old/new writers for an unsupported legacy operation during upgrades or rollback.

The internal adapter uses purpose-separated HMAC authentication and post-await nonce checks with retention up to 61 seconds. `DOSSIER_MOBILE_INTERNAL` and public Go regeneration default off. Only explicitly configured writable devices can start work. Flutter persists attempt keys and quarantine across viewer/process recreation. Manual retry and restored polling remain disabled. On SQLite and PostgreSQL, killing the Node executor during generation or after document commit preserved quarantine without duplicate calls or versions on restart. The standalone Next App Router also passed the loopback HTTPS journey through Go and signed RPC to a local OpenAI-compatible HTTP fake. After a mid-request kill, startup instrumentation quarantined the job by the first successful health check.

Mobile regeneration disables automatic SDK transport retries. On both databases, a timeout, HTTP 503 or lost connection produced one provider request and no document writes. A schema correction after a received answer produced one version.

Job cleanup retains regeneration keys while either the job or token exists. Once both rows are gone, the sweep removes up to 500 orphan bindings per pass. Attempt history and quarantine survive until application deletion. After job expiry, replay returns 410 and status returns 404; neither authorizes retry. Remaining gates include live-provider parity, native-device handoff over deployed HTTPS and retention performance on production-sized data.

The Go store resolves layout settings, profile text, resume photo visibility, cover letter dates and saved document units in one transaction. It arranges resume sections into columns and orders cover letter parts, preserving edits and omissions. The standalone renderer creates offline Go HTML with bundled static fonts and prints it through a bounded local Chromium worker. The original React components remain available for comparison but are not a production dependency of this export. Actual native rasterization and sharing retain the downloaded bytes and require device verification.

The opt-in Chromium fixture compares six resume and cover letter previews and PDF text per page on SQLite and PostgreSQL. Chrome 159 produces matching screenshots and a three-page A4 letter with all 32 paragraphs in order. The reference uses the web renderer; the candidate is the independent Go renderer. The standalone HTTPS test also downloads a real resume PDF without a legacy server. The browser executable is configured explicitly, not installed by Vitae. Live device rasterization and native sharing remain device release checks.

**0.6.0 implementation:** The live viewer supports opt-in generation and refinement with explicit status checks, PDF sharing, synced Gmail headers, reply drafts and Calendar interview management. Tests use a local AI provider and simulated Google results. Live accounts, native handoff and mobile mail delivery remain open. See [server gates and rollback](BACKEND.md#optional-mobile-services-in-080).

**Gmail reply delivery:** Apply `20261222120000_gmail_reply_delivery` and `20261222130000_mobile_reply_receipt` and regenerate both clients before enabling the updated web sender. Drain older senders first. Do not roll back to a sender that ignores receipts. Existing deliveries are not backfilled. Preserve the database during recovery: receipts survive inbox and application deletion and are retained indefinitely. Each stores hashes of the incoming Gmail ID and normalized reply body, reservation time, an optional device-scoped receipt hash and, on success, the outgoing Gmail ID.

An unresolved reservation blocks all further replies to that incoming Gmail message, including edited drafts. This includes a crash before dispatch, a provider refusal or a failed local save. Check Gmail Sent; there is no automatic retry or reset. Confirmed deliveries block the same body, even after reopening. Separate reservations cover initial applications and application follow-ups. Native replies require `gmail.reply`; native initial and follow-up sends require `gmail.delivery`. Both require explicit confirmation and a writable device. Keep disabled pending live testing.

Flutter saves the incoming message ID and receipt handle in secure storage before sending, scoped by server, paired device ID, profile and application. It never persists the message body or approval with the receipt. Restoring the application exposes **Check reply status** without polling. Each tap issues one authenticated GET. A matching `SENT` clears the local handle; `UNKNOWN` and failed lookups retain it. A confirmation rejected with 409 clears its local reservation. A crash between local persistence and dispatch can leave an unresolved handle even if Gmail received nothing. Re-pairing does not transfer receipt access.

**Calendar creation recovery (Next.js):** Before inserting a Google event, the web writer reserves `pending:<32 lowercase hex digits>` in `Application.interviewEventId` alongside the target calendar. Google receives only the hex ID. The next explicit sync reads that ID and confirms the link only for the same calendar, application and start time. Background pulls skip reservations and mobile Calendar reads return 409. If Google cannot confirm the event, including after a crash before dispatch, the reservation stays blocked. Check the target Google account and calendar before any manual reconciliation. There is no automatic reset or second insert.

**Moves, deletions and replacements:** Next saves `pending:change:` plus the operation, attempt ID, original event ID and applicable target times or destination calendar before dispatch. An explicit sync checks an uncertain move against the exact event, application and time interval. A cancellation record or HTTP 410 confirms an uncertain deletion. A 404 alone leaves it blocked. For a replacement, confirmed removal allows a separately reserved insert only if the destination and start still match. No recovery request repeats the original PATCH or DELETE.

Drain older Calendar writers and background readers before upgrade. Do not roll back to older workers while reservations exist: they can treat unresolved changes as deleted events. Preserve the database during recovery; application exports omit Google links.

**Mobile scheduling:** The opt-in `calendar.create` flow supports review and confirmation for applications without an interview date or Calendar link. The separate `calendar.change` capability supports moving and deleting future, non-recurring linked events without attendees. Next checks device write access after Google token refresh and commits the date, round and event reservation together before dispatch. Event changes use the reviewed Google event version as a precondition. Live verification is pending.

OpenAPI 0.5.0 adds a default-off `documents.change` capability. The Flutter viewer supports persisted unit edits and confirmed version restoration. Standalone loopback HTTPS tests through the bridge, Go API and signed Next.js handler on SQLite and PostgreSQL verify that replaying an edit after restoration leaves the restored text and history intact. Native device verification and deployed HTTPS remain pending.

### Whole-document generation and refinement

Web generation and refinement check application ownership, revisions, profile content and facts before committing job results with document or chat writes. Mobile access remains disabled. Before enabling it, measure PostgreSQL lock contention and verify single-device replay, interrupted provider calls and scoped status reads. Keep the existing fact checks and private letter fields in Next.js.

### Check a saved regeneration

The live viewer offers **Check status** when the user reopens a document with a saved `pending` record and a known job ID. One tap makes one authenticated status GET after validating the saved record. Restoring the viewer makes no regeneration requests. The control never calls start, replays a POST, generates a key or schedules a timer. The original active viewer keeps its existing bounded polling.

- Require a current document-reading session, a visible matching unit and an exact device ID, origin, profile, application, kind and unit match. The server verifies the job binding for that token. A read-only device may check its own job; write controls still require `documents.regenerateUnit`. A disabled endpoint cannot unlock the attempt.
- Allow one check at a time. Before sending and after each await, verify viewer generation, active session, scope and ownership. Cancel on disposal, account or profile change, or loss of document access. Ignore late responses. Disable starts while resolving. Keep `starting` without a job ID, `failed`, `ambiguous`, malformed records and storage failures blocked.
- Decode the existing ten fields and require the saved job ID. For `QUEUED` or `RUNNING`, show the observed state and leave `pending` in storage. A timeout, offline state, 429 or 5xx leaves the record pending for another explicit check. On 401 or 403 stop and require valid access. Never infer completion from elapsed time or a newer document.
- For `FAILED`, persist failure; for an unknown outcome, invalid projection, wrong job or 404/410, preserve uncertainty and direct the user to the saved document. A missing job can mean retention or lost visibility. Never downgrade final quarantine. A record with no job ID cannot be resolved through v1.
- Only a matching, confirmed `DONE` can clear the saved record. Inside the shared storage queue, re-read and compare scope, key, expected revision, job ID and `pending` phase before any mutation. A stale result must not overwrite or clear another attempt. Reload document summaries, detail, history and expanded versions. Distinguish `changed` (the part was left alone) from `rewritten`; show a separate refresh error if reads fail.

Widget and storage tests cover viewer recreation with zero automatic requests, double taps, read-only access, expired jobs, both success outcomes, malformed data, storage failures and a delayed response racing a newer attempt or quarantine. Restored checks send zero POSTs. The v1 schema and secure-storage format are unchanged. Native secure-storage and deployed HTTPS handoff remain unverified.

**Target location:** `mobile/` in this repository. Live data stays separate from demo state. See `backend/openapi.yaml` for the implemented contract, `BACKEND.md` for bridge configuration and `MOBILE.md` for pairing instructions.

## Contents

1. [Navigation and core journeys](#1-navigation-and-core-journeys)
2. [Six screen specifications](#2-six-screen-specifications)
3. [Appearance, fonts and assets](#3-appearance-fonts-and-assets)
4. [Motion and performance](#4-motion-and-performance)
5. [Client architecture and data](#5-client-architecture-and-data)
6. [Server integration](#6-server-integration)
7. [Delivery milestones](#7-delivery-milestones)
8. [Verification and release](#8-verification-and-release)

## 1. Navigation and core journeys

On first launch, offer **Connect to Dossier** and **Explore demo**. For a live connection, enter the server address, check availability, authenticate and choose a profile if several exist. Return signed-in users to Daybook. Keep a persistent demo indicator when using sample data.

```text
Dossier                                      Calendar   Inbox   Profile
                                                │         │        └─ Appearance / Connection
                                                │         └─ Reply Desk
                                                └─ Week Ahead

Today             Track             +              Find              Docs
Daybook           File Cabinet      New            Match Deck        Proof Room
```

- **Phone:** Four labelled destinations and a central create action. Calendar, inbox and the profile menu stay reachable in the header. Use bottom sheets for short choices, full screens for editing and reading.
- **Tablet:** Move destinations to a side rail when content fits. Show list and detail together for applications, mail and documents. Start testing the split at 840 logical pixels; use available space and text size to decide.
- **Back:** Close the keyboard or top sheet before leaving a detail view. Restore the originating list, selected date, filters and scroll position. Ask before discarding unsaved edits.
- **Context:** A link from an interview or message opens the correct application and profile. A document opened from an application must never silently switch to the last document viewed.

### Journeys to prove end to end

1. **Find and apply:** Find → inspect a match → save → start application → review extracted facts and gaps → generate documents → edit → export → record when and how it was sent.
2. **Track without AI:** + → Just track it → enter company and role → select stage → save → reopen in Track. This must work without a model or Google account.
3. **Prepare:** Today → next interview → preparation notes → tailored resume → return to the same interview.
4. **Respond:** Inbox → employer thread → draft and edit → check recipient and attachments → explicitly confirm send, or copy the text.
5. **Personalize:** Profile → Appearance → choose fonts, weight, size and theme → preview → save → relaunch. The previous PDF layout must remain intact.

## 2. Six screen specifications

### 01 · Daybook — Today

**Question:** What needs my attention first?

- Lead with the local date, time-aware greeting and a short optional handwritten note. Draw the approved lighthouse, distant hills, sunrise and water as a small ink illustration.
- Feature the next interview with time, company, role and a labelled stage marker. Open its brief, preparation checklist, documents and calendar entry.
- Below it, show **Needs you** in the server’s priority order: offer decisions, unfinished drafts, follow-ups and other due items. Each row opens the relevant action directly.
- Keep New application within reach. Place the search summary and period filters below urgent work. Show sent, heard back, interview and offer figures with accessible labels.
- No interview: promote the next due item without duplicating it. No applications: offer profile setup, Find work and Just track it. No pending tasks: show a quiet all-caught-up state.

**Acceptance:** The next interview is readable without opening a chart. Changing an application or interview updates Today, Track and Week Ahead consistently.

### 02 · File Cabinet — Track

**Question:** Where is each application, and what changed?

- Show overlapping index folders with a raised tab, status label, count and representative company. Default order: Offer, Interview, Screening, Sent, Draft. Provide a Closed section for Accepted, Rejected and Declined, preserving each outcome.
- Open a folder into a searchable list. Offer a compact all-applications view with stage filters and sorting. Preserve the last view.
- Application detail contains posting, match and gaps, documents, private notes, interviews, offer information, email and history. Reveal relevant actions for the current state.
- Offer an explicit **Change stage** control alongside gestures. Collect any required dates, outcomes or sending method. Respect server rules for history and furthest stage. Restore the previous UI if saving fails.
- Keep agent drafts awaiting review separate until approved. Empty folders show a count of zero and a relevant next action.

**Acceptance:** A tracked-only role can move from Draft to Sent to Interview. The same history and counts appear after refresh and in the web app.

### 03 · Match Deck — Find

**Question:** Is this role worth pursuing?

- Provide Positions, Saved and, when enabled, Agent picks and Startups. Show search location, remote preference and source filters without burying them in settings.
- One foreground card shows company, role, location, work mode, source and posting date. Display a score only if calculated. Explain matches, missing requirements and evidence; never fabricate a percentage.
- Swipe right to save, left to skip. Provide the same labelled buttons. A short drag springs back. Make skipping reversible where supported; require confirmation before permanent dismissal.
- Open the posting for full requirements and source link. **Start application** carries the selected posting and profile into the creation flow. Surface an existing application before creating a duplicate.
- Distinguish no sources configured, no matches, end of deck, unavailable provider and pending scoring. Preserve saved jobs across refreshes.

**Acceptance:** Gestures and buttons produce identical results, a rapid double tap cannot save twice, and reviewing the last card never loops back to dismissed jobs.

### 04 · Proof Room — Docs

**Question:** What exactly will the employer receive?

- Select the base resume or an application. For a tailored application, switch between Resume and Cover letter using the fanned-paper preview. Show company, version and saved state.
- Tap a page to read, zoom or switch to accessible text. Provide section editing, refinement instructions, version history, undo and restore. Show proposed changes before replacing text.
- Use profile facts only. Present missing experience as a gap, with a path to update the profile. Never add unsupported qualifications.
- Keep document theme, heading font and body font separate from app appearance. Offer existing server themes and preview the actual server-rendered PDF before sharing.
- Handle missing documents with Create or Write manually. For long generation jobs, show real progress and permit navigation away. Retain the last saved version if generation fails.

**Acceptance:** Editing, restoring and exporting use the chosen application and document kind. Changing the app’s reading font does not alter the PDF.

### 05 · Week Ahead — Calendar

**Question:** When is the next commitment, and what do I need for it?

- Use a seven-day strip with a moving ink selection, previous/next week controls and Today. Show dated events in chronological order with time, duration, company and type.
- Open a round to view or edit date, time, attendees, location, notes and preparation. Support an interview with a date still to be decided.
- Show local Dossier interviews even without Google. When connected, mark external events and avoid duplicating linked interviews. Respect the server’s sync and edit permissions.
- Render timed events in the chosen time zone. Keep date-only deadlines on their original calendar day. Provide clear empty-day, reconnect and partial-sync states.

**Acceptance:** Changing a round’s time updates the Daybook card. Week boundaries, daylight-saving changes and date-only deadlines have test coverage.

### 06 · Reply Desk — Inbox

**Question:** Who needs a response?

- Lead with the most urgent employer message as a letter with a subtle envelope edge and postmark. Below it, list other threads, drafts and unlinked messages.
- Open the full conversation, link it to an application, inspect requested actions and propose available times where supported.
- Draft manually or request assistance. Keep the text editable. Show recipients, subject, body and attachments together before explicit send confirmation.
- If mail is disconnected, show how to connect and retain the copy/open-in-mail path for application correspondence. Never imply that a copied draft was sent.
- On ambiguous send failure, check delivery state before offering a retry. Avoid sending twice.

**Acceptance:** Opening, saving or generating a draft cannot send mail. The user can exit and return to a saved draft for the same thread.

## 3. Appearance, fonts and assets

Use [the web design tokens](../src/app/globals.css) as the source of truth. Use semantic names throughout the client, so switching themes updates sheets, controls, text and illustrations together.

| Token | Light | Dark |
|---|---|---|
| Paper / shell | `#EEEBE4` | `#1A1917` |
| Main surface | `#F4F2ED` | `#22201D` |
| Card | `#FBFAF7` | `#2A2825` |
| Preview canvas | `#E8E5DE` | `#141311` |
| Input | `#FFFFFF` | `#1E1C1A` |
| Ink | `#1D1C1A` | `#F0EDE7` |
| Secondary text | `#69655D` | `#AAA59C` |
| Primary action / label | `#222222` / `#FBFAF7` | `#EBE7DF` / `#1D1C1A` |
| Handwritten note | `#6B5A3A` | `#EADFC6` |

**Stage accents:** Draft warm grey, Sent blue, Screening teal, Interview violet, Offer ochre, Accepted green, Rejected clay and Declined neutral. Convert the source OKLCH values once into tested client tokens. Always include a text label. Use soft tints for folder stock, stronger accents for dots and rules.

**Layout:** Use a 4-unit base, 8-unit spacing rhythm, 16–20-unit phone gutters and safe-area padding. Start with radii of 8 for controls, 12 for cards and 16 for dialogs. Use warm, restrained shadows only for raised paper, selections and overlays.

### Profile → Appearance

| Setting | Initial value | Behaviour |
|---|---|---|
| Theme | System | System, Light or Dark; preview immediately |
| Heading | Newsreader regular | Independent family and available weight |
| Body | Geist regular | Independent family and available weight |
| Daily note | Caveat medium | Handwriting or body font; allow hiding the note |
| Text size | 100% | Preview 90–130% in app; preserve OS accessibility scaling |
| Motion | Follow system | Optional Reduce motion; always honour OS reduction |
| Document fonts | Current document theme | Change only in Proof Room with a PDF preview |

Show **Aa** samples in each font and a live preview containing a greeting, long company name, stage, date, note and primary button. Provide Save, Cancel and Restore defaults. Persist appearance locally across restarts. Test font fallbacks for missing characters and right-to-left text.

**Font catalogue:** Newsreader, EB Garamond, Source Serif 4, Lora, Libre Caslon Text, Playfair Display, Fraunces, Geist, IBM Plex Sans, Inter, Manrope, Work Sans, Space Grotesk, Jost, Archivo Wide, IBM Plex Mono and JetBrains Mono. Use Caveat separately for notes. Source compatible assets and their licence files from the [font inventory](FONTS.md). Check size and glyph coverage before packaging.

**Assets:** Reuse the [Dossier monogram](../src/app/icon.svg). Use one coherent Icons8 outline family for navigation. The preview used Home `6AGHyLA8bTw4`, Briefcase `482`, Search `e4NkZ7kWAD7f`, Resume `23877`, Calendar `3RCqOpFguMLz`, Inbox `2879` and Bookmark `7a15LKYzKNgi`. Verify usage rights, bundle permitted assets locally and include [Icons8 attribution](https://icons8.com/). Draw the lighthouse, paper plane, folders and stationery as original scalable artwork.

## 4. Motion and performance

These are initial tuning values, not measured results. Trigger motion on entry or interaction, not on each data refresh. Allow a new gesture or Back to interrupt transitions.

| Moment | Motion | Starting duration |
|---|---|---|
| Tap / destination change | Press feedback, then move the active underline | 90–180 ms |
| Daybook | Ink paths draw, sun rises, priority rows settle with a 40 ms stagger | 650–950 ms for art; 220 ms for rows |
| File Cabinet | Selected tab lifts; folder opens into its list | 280–360 ms |
| Match Deck | Track the finger, tilt slightly, release by distance or velocity | 220–320 ms to settle |
| Proof Room | Pages pivot around their lower edge and swap depth | 320–420 ms |
| Week Ahead | Selection slides; agenda fades in below the stable strip | 180–260 ms |
| Reply Desk | Postmark settles once; letter expands into the reader | 260–350 ms |

- Keep controls usable while art animates. Use one subtle haptic on a committed action, never continuously during a drag.
- Reduce motion to immediate state changes or short fades. Replace page rotations and moving artwork with static final states.
- Target **60 Hz (16.7 ms)** and **120 Hz (8.3 ms)** where supported. Measure UI and raster work separately on physical devices in profile mode. Record p50, p95, p99 and missed frames for each critical journey.
- Isolate artwork repaints, cache static paths, build long lists lazily, limit simultaneous page previews and avoid full-screen blur. Stop animation and network listeners when no longer needed.
- Profile cold launch, fast scrolling, repeated swipes, document switching and live font changes. Compare with [Flutter’s performance guidance](https://docs.flutter.dev/perf/ui-performance). No frame-rate claim until measured.

## 5. Client architecture and data

Proposed structure, with one repository interface per domain and interchangeable demo/live implementations:

```text
mobile/
  android/  ios/
  assets/                  fonts, licences, icons, artwork
  lib/
    main.dart
    app/                   startup, navigation, authenticated shell
    design/                tokens, typography, motion, shared controls
    data/                  typed models, repositories, demo fixtures
    services/              connection, session, storage, requests, progress
    features/
      daybook/  applications/  discovery/  documents/
      calendar/ inbox/         profile/    settings/
  test/                    unit, widget and visual regression tests
  integration_test/        cross-screen and live-server journeys
```

- **State ownership:** Keep transient gesture state local. Share the active profile, application summaries, selected record and session through repositories. Derive counts from authoritative data rather than maintaining one counter per screen.
- **Demo mode:** Adapt the [sample applications](../prisma/seed/prototype-sample.json). Include Northstar Health, Oaken Studio and Brightline Transit, with dates relative to the test clock. Clearly identify simulated AI and mail. Keep demo changes separate from live data.
- **Live mode:** Start online-first. Keep server data in memory by default. Store session credentials in platform-protected storage and non-sensitive appearance settings separately. Clear account state on logout or server change.
- **Failure handling:** Distinguish initial load, refreshing, empty, disconnected, expired session, conflicting edit and failed write. Preserve unsaved text while recovering. Never silently replace a failed live request with demo data.
- **Long work:** Track server job IDs. On resume, fetch current status before reconnecting to progress. Ignore stale responses from a previous account, profile or screen selection.

## 6. Server integration

### What exists today

| Repository reference | Implication for mobile |
|---|---|
| [Health](../src/app/api/health/route.ts) | `GET /api/health` reports availability and version; it does not authenticate the user. |
| [Session](../src/app/api/session/route.ts) and [route guard](../src/lib/route.ts) | `GET /api/session` checks an existing browser session. Private routes use session and origin checks. |
| [Dashboard](../src/app/%28app%29/page.tsx) and [board actions](../src/app/%28app%29/applications/actions.ts) | Some web features call server code directly. Expose the required operations through a documented mobile contract. |
| [Job progress](../src/app/api/jobs/%5Bid%5D/events/route.ts) | Background jobs have server-sent progress events. These IDs identify work, not job vacancies. |
| [PDF rendering](../src/app/api/pdf/route.ts) | Reuse the existing rendering logic for base resume, tailored resume and cover letter. Temporary download links can expire. |
| [Domain schema](../prisma/schema.prisma) | Preserve application statuses, profile ownership, interview rounds, document versions and agent review rules. |

### Target mobile contract — partially implemented

A versioned `/api/mobile/v1` boundary now exists with browser-approved pairing, explicit profile scope, capability flags, validation errors, and revision checks. Go, the Next.js bridge, and Flutter currently implement the operations marked ready in `backend/openapi.yaml`; the table below remains the target contract, not a claim that every operation is ready. Browser session and origin protections remain intact.

| Resource | Operations required |
|---|---|
| Session and capabilities | Pair or sign in, refresh, revoke, discover compatible features and provider availability |
| Profiles and dashboard | List profiles, select the active one, retrieve greeting, priorities, funnel and date range |
| Applications | List by stage, search, create, read detail, edit, change status, save notes and retrieve history |
| Positions and agent | Search, inspect source, score, save, skip, review agent drafts and start an application |
| Documents and work | Read, edit, generate, refine, restore, monitor progress, render and download PDFs |
| Interviews and calendar | Fetch date range, create or update a round, return linked event and sync state |
| Inbox | List threads, link application, read, draft, save, confirm send and check send result |

**Implemented scope:** pairing, revocation, profiles, application sync, draft creation and stage changes, dashboard funnels, deadlines, private notes, recent history, interview details, adding an undated next round and recording offer terms at the Offer stage. Activity also shows saved requirement coverage and lets writable devices mark and undo known gaps for one application. Optional workflows include stored posting discovery, saved positions, tracked drafts from postings, agent draft approval and dismissal, document versions and edits, generation and refinement, PDF preview and sharing, linked Gmail drafts and replies, and eligible Calendar changes. The web app still handles adding skills to profiles, scoring requests, external searches, full pending-document inspection, unlinked mail, initial emails and separate follow-ups. Mobile Skip can be undone on the current page and never dismisses a posting on the server. Reply priority uses the latest 20 linked unanswered messages.

**Track edits:** With `applications.edit`, a writable device can change the company, role, location, work mode, posted salary, posting link and deadline. Sent letters use the live company and location, so both fields lock after sending. Conflicts leave the draft available for copying. Unconfirmed saves allow explicit retry with the original fields and request key while the editor is open.

**Authentication proposal:** Use a browser-approved, short-lived, single-use pairing flow with a revocable device session. Validate the design against Dossier’s existing authentication model before implementation. Keep AI keys and Google credentials on the server. Require encrypted transport for live remote connections. Never put personal document or message content in diagnostic logs.

**Contract rules:** Use stable IDs, explicit profile scope, cursor pagination, documented timestamps and date-only fields, validation errors tied to fields, and revision checks for edits. Prevent duplicate creates and sends using request identifiers and server-side deduplication. Return actionable errors for expired sessions, conflicts, rate limits and provider failures.

**Initial integration proof:** Connect to a test instance, authenticate, load Today, create a tracked application, change its stage, confirm the change on the web, revoke the session and verify the phone loses access. Complete this before building out provider-dependent workflows.

## 7. Delivery milestones

| Phase | Work | Exit criterion |
|---|---|---|
| 0 · Contract | Confirm pairing, supported server versions, profile scope, optional capabilities and test devices | A documented live connection path and fixtures |
| 1 · Foundation | Create `mobile/`, navigation, light/dark tokens, fonts, appearance preview, icon assets and demo repositories | App launches; settings persist; six destinations are reachable |
| 2 · First live journey | Connect, build Daybook and File Cabinet, add Just track it and application detail | Mobile and web show the same newly tracked role |
| 3 · Discovery | Implement Match Deck, saved list, source filters and creation from a posting | A saved position opens the correct draft |
| 4 · Documents | Implement Proof Room, editing, progress, version restore, PDF and sharing | A tailored document can be reviewed, restored and exported |
| 5 · Schedule and mail | Implement Week Ahead, Reply Desk, optional integration states and send confirmation | Calendar updates are consistent; draft and send are distinct |
| 6 · Release | Tune motion, test accessibility, profile devices, verify packaging and write setup instructions | Release checklist below passes with recorded evidence |

The first release focuses on these six journeys. Full desktop administration, backup management, advanced provider configuration and the complete custom resume theme builder can remain on the web unless separately prioritized.

## 8. Verification and release

**Recorded development environment:** Windows, Flutter 3.44.2 and Dart 3.12.2. Recheck the toolchain when starting. Android and iOS need separate device and packaging validation; arrange a macOS runner for the iOS build.

### Test matrix

- [ ] **Unit:** Status mappings, sorting, date boundaries, saved-job decisions, stale responses, server errors, appearance persistence and document selection.
- [ ] **Widget:** Six screens in both themes, empty/loading/error states, reduced motion, keyboard visibility, narrow screens, landscape, tablet layouts and large text.
- [ ] **Accessibility:** Screen-reader labels and focus order, visible focus, 4.5:1 normal text contrast, 3:1 meaningful controls, 48-unit touch targets and a button alternative to every drag.
- [ ] **Integration:** Run the five journeys in section 1 against fixtures and an isolated server. Include a disconnected Google account, unavailable AI, expired session, lost connection during generation and uncertain send outcome.
- [ ] **Visual:** Compare Daybook, open folder, mid-swipe deck, document preview, selected calendar day and expanded letter against approved designs. Check long names and non-Latin scripts.
- [ ] **Performance:** Attach frame timings, startup measurements, memory observations and device details. Test both standard and high-refresh displays where available.
- [ ] **Release:** Verify Android and iOS builds, app icons, attribution, font licences, demo separation, logout cleanup and installation instructions. Do not send test mail to real employers.

### Local checks from `mobile/`

See [mobile verification and screenshots](MOBILE.md#23-december-2026). The widget suite uses demo data and mocked network responses. The [native desktop journeys](../mobile/integration_test/journeys_test.dart) use the Go harness to start the standalone Next bridge with disposable databases. See [local Phase 2 checks](MIGRATION_CHECKLIST.md#local-phase-2-checks) for prerequisites, coverage and exclusions. Physical device and isolated provider account checks remain open.

```sh
flutter doctor -v
flutter pub get
dart format --output=none --set-exit-if-changed lib test
flutter analyze
flutter test
flutter build apk --release --target-platform android-arm64
flutter build web --release
```

On macOS, also validate `flutter build ios --no-codesign`, then test signed builds on real devices before distribution.

### Handoff

Deliver the Flutter source, required server changes, API contract, setup guide, demo fixtures, test results, representative screenshots and device performance report. Identify unsupported server versions or optional features explicitly. A working preview alone does not satisfy the live integration milestone.
