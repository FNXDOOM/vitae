# Vitae Go backend

The shared Go service handles mobile pairing, application sync, persisted document/version reads, and a default-disabled unit-regeneration start/status adapter. In bridge mode Next.js serves the browser approval page and the same-origin API bridge. The [standalone pilot](STANDALONE.md) provides Go sign-in, approval, direct native API access and live Flutter Web. Other AI services retain their original bridge and protocol boundaries unless separately enabled and verified. Independently opted-in unit regeneration, whole-document creation/refinement, profile translation and mobile position scoring use real standalone workers. Legacy web rewriting and other AI jobs remain separately gated.

## Current state

Implemented in the current worktree:

- PostgreSQL and SQLite storage against the existing Vitae schema.
- Additive, idempotent migration for Go-owned pairing and idempotency tables.
- Existing browser-cookie compatibility using compact JWE dir/A256GCM and the existing HKDF labels.
- Device pairing with hashed six-digit codes, hashed pairing secrets, atomic single-use exchange, expiry, and rate limits.
- Device bearer tokens stored as SHA-256 hashes in the existing PersonalToken table; existing Settings revocation also revokes phones.
- Profile listing, explicitly scoped application reads, keyset pagination, literal-wildcard search, and idempotent application creation.
- Payload-aware idempotency, optimistic status revisions, atomic StatusEvent history, and monotonic revision timestamps.
- First-send snapshots matching the web app's frozen-copy contract: profile data without the photo, existing edited/added marks, document or base themes, paper/date settings, references and entry-skills choices, and base sections. Existing copies and section layouts are schema-validated before normalization. Non-draft creation and draft-to-sent transitions write the snapshot and status event atomically; sentVia is optional and remains readable after later transitions.
- Scoped document summaries/details and newest-first version metadata/detail for RESUME, COVER_LETTER, and EMAIL. Reads preserve valid empty arrays, return null for unreadable legacy JSON, omit version bodies from lists, and never expose archived, review-pending, orphaned, or cross-profile records.
- Internal `GetDocumentLayout` resolves the resume or cover letter theme, section layout, paper, date format, reference and entry-skill settings. It returns presentation settings only. The mobile v1 responses are unchanged.
- Default-disabled public unit-regeneration start/status routes, scoped whole-document generation/refinement, profile translation and mobile scoring. Each provider-backed capability has its own real worker and enablement gate; unit readiness never implies whole-document or score readiness. Legacy bridge requests retain the signed provider boundary.
- A Flutter viewer with lazy document and version reads. Manual edits and restoration share the optional `documents.change` capability. Unit regeneration is independently gated.
- Bounded HTTP/server pools, strict JSON decoding, security headers, same-origin browser approval, optional HTTPS enforcement, and graceful shutdown.

The OpenAPI contract is in [openapi.yaml](../backend/openapi.yaml). Environment names and safe defaults are in [.env.example](../backend/.env.example).

## Deliberate boundaries

This is a migration foundation, not a production cutover.

- Document reads return persisted units and trimming data. Rendering context remains private. Optional capabilities include document editing and AI, PDF sharing, activity, interviews, Gmail replies, initial sends and follow-ups, portal searches, scoring and agent preparation. See [service flags](#optional-mobile-services-in-080) before testing on an isolated deployment. Manual provider retry and session refresh remain unavailable.
- Native Flutter has a paired Proof Room separate from the demo workspace. Next.js still uses its TypeScript server actions for existing web workflows.
- Tests use disposable databases built from the repository's SQL migrations. First-send tests compare Go snapshots with the web Prisma client on both drivers. Loopback tests cover standalone Next startup, the HTTPS bridge, Go and Next writes, and Node executor restarts. Production data, deployed HTTPS and live-provider parity remain acceptance gates.
- The rate limiter is in-memory and per process. A multi-replica deployment needs a shared limiter.
- The Next job sweep removes finished `Job` payloads according to Settings. It keeps `regenerate-unit:` bindings in `MobileRequest` while the token or job row exists. Every sweep removes up to 500 bindings whose token and job are both gone. Token expiry alone leaves the binding intact. Application-creation keys retain their existing indefinite lifetime. Monitor table growth for long-lived tokens; the batch limit bounds deletes, not rows scanned.
- After job cleanup the original device receives 410 on same-payload replay, 409 for a changed payload and 404 on status lookup. New keys can request work after success. Quarantine survives job and binding cleanup until application deletion. Mobile starts recheck token presence, write access and expiry inside the transaction before consulting the binding. Flutter offers a single status GET on demand for a saved pending job. Automatic restored polling and manual provider retry remain disabled.

## Optional web application preferences

`rememberListView` and `reorderBoard` remain authenticated Next.js server actions. Each defaults to its existing Prisma writer. To test Go on an isolated installation:

1. Run the Prisma migrations before starting Go. Give both processes the same database, `DOSSIER_SECRET` and `DOSSIER_PASSWORD`. Set `DOSSIER_GO_WEB_APPLICATIONS=true` on Go. Keep `/api/web/v1/` private; the mobile bridge does not forward these routes.
2. Set `DOSSIER_GO_URL` on Next to a trusted HTTPS origin with no credentials, path, query or fragment. Plain HTTP is accepted only on loopback for local testing with Go's TLS requirement off. If Go requires TLS, use a private HTTPS endpoint with the correct host and scheme.
3. Enable `DOSSIER_WEB_GO_VIEW=true` on Next for `POST /api/web/v1/applications/view`. Verify global view, per-status board choices and shared sort after reload. Enable `DOSSIER_WEB_GO_ORDER=true` independently for `POST /api/web/v1/applications/order`. Verify hidden cards keep their slots and `updatedAt` stays unchanged.

Next forwards only `dossier_session` as a credential and sets the upstream Origin. Go validates both. A non-204 or lost response reports failure without a retry or a second write. Refresh before retrying. If the stored results differ or errors increase, turn off the affected Next flag and restart Next. Drain in-flight requests before disabling the Go handlers. Both writers use the same data; no schema rollback is needed. Neither operation is exposed to Flutter.

## Native unit-generation execution

`DOSSIER_GO_DOCUMENT_REGENERATION=true`, with standalone and `DOSSIER_GO_REGENERATION_ENABLED`, uses the real configured Go provider client. The web unit command remains the legacy signed bridge path. A configured factory is required; adapter liveness is not inferred from a flag. Go starts no provider request at startup.

Every start commits the durable request/job/attempt before the worker wake. Claims are restricted to `GoJobExecution`, which prevents legacy job adoption. An attempt goes `QUEUED → PREPARING → PROVIDER_STARTED → COMMITTED → SUCCEEDED`; only fenced compare-and-swap transitions are valid. Provider calls begin after the provider-start reservation commits. Final document mutation, version history, prompt attribution, job result and terminal phase commit atomically. Provider failures remain unknown; pre-provider failures are distinct. Caller cancellation does not transfer the worker to the HTTP request's limited lifetime.

Provider preferences, profile choices, verification guidance, cutoff behavior, token usage and structured unit content are kept. The local fixtures cover replay, fresh-edit races, two claimers, pre-provider stops, restart classification, provider protocols, structured r�sum�/letter tasks, refinement undo and cancelled HTTP clients. These are not live-service or physical-device assurances. Independently gated r�sum�/letter generation and scoped refinement are now implemented; searches, Google jobs and all remaining migration phases retain separate gates.

## Independent mobile position scoring

The independent `DOSSIER_GO_POSITION_SCORE_WORKER` opt-in runs native `mobile-position-score` work only. It also requires standalone, `DOSSIER_GO_REGENERATION_ENABLED` and the existing `DOSSIER_GO_POSITION_SCORE` permission. A real AI scorer is mandatory; JEV, OpenAI Decisions and OpenRouter remain on their existing paths. Scoring-only startup can use the saved scoring provider and its separate key purpose without configuring the main provider. Keep `DOSSIER_GO_POSITION_STATUS=true` to read the result in Flutter.

Only newly issued jobs carry the Go ownership registry marker. Legacy `posting-score`, portal searches, paste reads and pre-existing RUNNING jobs are not adopted. The original position/profile slot keeps `score:queued`, `score:started` and `score:done`; no resettable or inferred success phase exists. The final transaction writes the profile score, breakdown and job result together. Client cancellation does not cancel worker ownership, and unknown provider outcomes never auto-retry.

`score-posting@3` requests tied factors from the model. Go judges them independently with the established six-factor weights, requirement cap behavior and report formatting. The posting is sanitized and bounded to 40 numbered lines, with contact/private details, references, photo and links omitted. Provider output can be incomplete, clamped or schema-rejected; the model does not directly assign a saved final score. A dedicated scoring provider’s key is never substituted with the main provider’s key.

See [STANDALONE.md](STANDALONE.md#independent-mobile-position-scoring-standalone) for operator and rollback rules. Local focused store, actual worker and HTTPS replay checks use synthetic data only; live model quality, physical-device use and coordinated production retirement remain unverified.

## Independent FREEHIRE first-page search

`DOSSIER_GO_PORTAL_WORKER=true` enables the standalone `portal-search` worker only when `DOSSIER_GO_POSITIONS=true`, `DOSSIER_GO_POSITION_SEARCH=true` and a real FREEHIRE adapter are present. This ordinary portal worker does not require the AI regeneration flag and runs separately from AI workers. Set `DOSSIER_GO_POSITION_STATUS=true` for explicit status reads. Only one enabled built-in FREEHIRE is supported; other enabled providers, installed portal configurations and portal withdrawals are never bypassed. A saved ports setting takes precedence over `DOSSIER_JOBS_SOURCE`; otherwise `DOSSIER_JOBS_SOURCE=freehire` selects the built-in.

The request commits `PostingSearch`, `Job`, `GoJobExecution` and its `portal-search:` receipt without provider I/O. Replay uses the original request/profile/token/query scope and no second request. Queued work advances through guarded job transitions. The configured provider requires HTTPS except for a controlled loopback test harness; it receives the typed first-page query, no main-AI credential, a 120-second timeout, at most three redirects and a five-megabyte response. Redirects to another host are refused, and result links are not fetched.

The final transaction applies the original exclusion and conservative source-merge rules. Repeated IDs do not create extra rows, and a complete existing description is not replaced by a snippet. A sum is committed only together with the updated portal state and job result. Per-provider failures/quota skips have redacted states; shutdown marks interrupted native work failed without adopting pre-existing legacy work. The initiating client’s cancellation is not the provider worker’s context.

This milestone does not implement later pages, JSearch, Adzuna, BA, installed portal templates, agent runs or generic queue retirement. Do not run another portal executor against the same active jobs. To roll back, stop and drain Go, reconcile failed records, retain searches/findings/jobs/receipts, clear `DOSSIER_GO_PORTAL_WORKER`, then restore a coordinated legacy worker.

## Optional mobile services in 0.8.0

See [Workspace operations](WORKSPACE.md) for the eight default-off areas on `GET` and `POST /api/mobile/v1/workspace`, including exact command fields, deletion permissions, manual tracking, status Undo and rollback. The [inventory](MIGRATION_INVENTORY.md) tracks direct implementations and the [parity review](MIGRATION_PARITY.md) records differences from web actions.

Additional controls for existing services:

- `DOSSIER_GO_INBOX_MOVE=true` adds `inbox.move` to writable devices already allowed to manage saved mail. Flutter confirms the two applications. Send `MOVE` with the message ID and revision, `sourceId`, `sourceRevision`, destination `applicationId` and `applicationRevision`. Both applications must be visible in one profile. Move and unlink refuse unresolved replies and threads over 500 visible messages. A successful move changes the whole visible thread atomically. No Gmail request is made.
- `profile.photo.restore` allows Undo after removal while the screen retains the original source and visibility. Send `RESTORE` with a fresh revision and key, `confirmShared:true`, `removalKey`, `src` and `onResumes`. Only the original device can consume the removal receipt, and both shared photo fields must still be absent. New uploads retain the crop requirement.
- Activity history pages contain at most 50 entries **per section**. Pass `historyAfter` from the previous response, alone or with the required scope, never alongside `roleAfter`. On a shifted boundary reload the first page. Only the first page offers `NEXT_ROUND`; omit the round ID and item revision to create round one in an empty history. A future interview or pending calendar reservation blocks creation.

- `DOSSIER_GO_PROFILE_MANAGEMENT=true` enables **Profile sections → Manage profiles**. Deploy the bridge for `GET` and `POST /api/mobile/v1/profiles/manage?profileId=…` and the browser deletion guard first. `profiles.manage.read` returns the selected name, revision, application and agent search counts, and the fallback name. `canDelete` means another profile exists. Writers receive `profiles.manage.change`; permanent deletion also requires `DOSSIER_GO_PROFILE_DELETION=true` and `profiles.manage.delete`. Both flags default to off. This service can copy or delete profile-owned data even when individual section editors are off.

  POST accepts up to 4 KiB of JSON, the current `revision`, and an `Idempotency-Key` header. Names are trimmed and limited to 60 UTF-16 units. The actions are:

  - `CREATE`: `name` and `levels` (`from` and `to`). Appends an empty profile with the ordered range. Basics, languages and facts remain shared.
  - `COPY`: `name`. Appends a plain copy of the selected profile, including references, preferences, workplace answers and owned sections. New IDs preserve links within the copy, including skill assignments and custom résumé layout keys. Applications, scores, agent searches and startups stay with their original profile. File import stays on the existing Next path. Opt-in independent `TRANSLATE` is separate from a normal `COPY`, and is documented in `STANDALONE.md`; do not enable it through the ordinary copy parser or legacy Job runner.
  - `RENAME`: `name`. Leaves the remembered browser selection unchanged.
  - `DELETE`: `confirm: true`. Removes sections, settings and posting scores, moves searches to the first remaining profile, and clears the profile link on applications and startups. Documents and frozen snapshots stay with their applications. The last profile cannot be deleted.

  A 200 returns the `profileId` to select. Creation, copying and deletion also update `openProfileId` in the write transaction. Flutter remembers its own selection per pairing. If delivery is uncertain, retry the identical body and key in the open screen. A replay returns the original ID, even after deletion, without changing selection on the server. Refreshing the list after a confirmed write only issues reads. If the ID no longer exists, Flutter falls back to the first profile.

  On 409, reload before making another change. A revision covers profile order, owned data, links and affected records. Management refuses inconsistent cross-profile skill links and snapshots exceeding 20,000 rows total; copy also refuses unreadable custom layout JSON. PostgreSQL uses non-waiting exclusive table locks on `Profile` and, for deletion, its affected tables. Check contention before rollout. To roll back, disable deletion first, then management, and refresh sessions before reverting the bridge. Keep the browser deletion guard while mobile deletion is enabled. No schema changes are required. Turning off a flag cannot restore deleted profiles; verify backups before enabling deletion.

- `DOSSIER_GO_PROFILE_TARGET=true` enables **Profile sections → Job preferences**. Deploy the bridge for `GET` and `POST /api/mobile/v1/profile/target?profileId=…` first. The flag defaults to off. `profile.target.read` lets a device inspect levels, workplace answers and the reminder state without changing them. Only writable devices receive `profile.target.change`.

  POST takes a 32 KiB maximum JSON body with the current `revision`, an `Idempotency-Key` header and one action:

  - `LEVELS` takes `levels.from` and `levels.to` from `intern`, `junior`, `mid`, `senior`, `lead`. Go orders the range. Levels remain null until chosen. Existing scoring reads these preferences; AI suggestions not explicitly listed here stay in Next.js.
  - `SEEN` marks the workplace reminder once. Flutter sends it when a writer first opens Workplace and reloads before editing. Viewing the overview or opening Workplace on a read-only device never acknowledges it.
  - `WORKPLACE` replaces all seven [workplace fields](../backend/openapi.yaml) and marks the profile seen. The form uses an explicit save. Hidden choices survive changes to work modes and relocation. Home city and country still come from shared basics.

  A successful write and its receipt commit together. Reload after a 204. For uncertain delivery, retry the identical submission and key or reload to check the current answers. A 409 requires comparison with the current profile. Flutter keeps the last rejected or unconfirmed submission for review in the open screen. To roll back, turn off the flag and refresh device capabilities. The browser keeps using the same profile fields; no database migration or data reversal is required.

- `DOSSIER_GO_PROFILE_ASKED_SKILLS=true` enables **Profile sections → What employers ask for**. Deploy the bridge for `GET` and `POST /api/mobile/v1/profile/asked-skills?profileId=…` first. This independent flag defaults to off. It grants `profile.askedSkills.read` and, for writable devices, `profile.askedSkills.change`. Enabling it allows adding skills and linking evidence to paid roles even when the general skills and experience editors are disabled.

  The read counts saved or applied-for postings scored for this profile and its applications from the last 90 days. A valid posting score takes precedence over the linked application. A known application gap can still hide a suggestion. Profile-less applications belong to the first profile; drafts awaiting review are excluded. Skills are grouped by normalized name, with one vote per posting. Five qualifying postings unlock the top eight skills and up to three priority gaps. The response includes up to three recent companies per skill and up to 1,000 paid roles. Larger role lists or malformed dismissal settings return 409. The most recent paid role gets the question in Flutter.

  POST accepts a 16 KiB JSON body, with `Idempotency-Key` in the headers. Supply the current `revision`, a suggestion `key` and one action:

  - `ADD` adds the skill by its server-provided name. To attach a role, include `roleId` and `did` (empty for no evidence, up to 500 UTF-16 units). The skill, link, optional appended line and receipt commit together. The resulting role text must fit 10,000 units.
  - `HIDE` with `on: true` dismisses the gap for the profile. `NOT_HERE` with `roleId` and `on: true` skips that question for one role. Undo uses `on: false`, the refreshed revision and a new request key. Flutter offers Undo for the latest confirmed dismissal in the open screen.

  Reload after success or conflict. For uncertain delivery retry the same key and body on the same device. PostgreSQL locks the profile row and, for additions, takes non-waiting locks on `Skill`, `Experience` and `ExperienceSkill`. Measure contention and the cost of recounting 90 days of history before rollout. Resolve outstanding writes before disabling the flag, restarting Go and refreshing mobile sessions. Revert the bridge last. Browser actions, existing application matches and sent documents remain unchanged.

- `DOSSIER_GO_PROFILE_ENTRY_ORDER=true` enables **Change order** for enabled Experience, Projects and Education sections. Deploy the bridge for `GET` and `POST /api/mobile/v1/profile/entry-order` first. The default is off. Each section requires its own read flag. Experience includes volunteer roles and does not require role management. Read-only devices receive `profile.entryOrder.read`; writers also receive `profile.entryOrder.change`.

  For example, `GET /api/mobile/v1/profile/entry-order?profileId=profile-1&section=projects` returns the mode, section revision and ordered IDs with timestamps. Flutter checks them against all pages of the existing list. The paginated endpoints still return ID order. For more than 1,000 entries, use the web editor to reorder; Flutter keeps the original list available.

  POST to the same URL with `Idempotency-Key` and either `{"order":"manual","revision":"<section revision>","ids":["b","a"]}` for a complete two-entry list or `{"order":"date","revision":"<section revision>"}`. The request limit is 128 KiB. Manual ordering updates every rank and entry revision atomically with the preference. Date order puts the newest start date first, uses saved ranks to break ties and places entries without a start year last. Reload after success or conflict. Retry an unconfirmed change only with the same device, key and body.

  PostgreSQL locks the selected section table without waiting and takes a row lock on the profile. Monitor conflicts and latency in staging. To roll back, resolve outstanding writes, disable the flag, restart Go and refresh sessions before reverting the bridge. Saved ranks and preferences remain available to the web editor.

- `DOSSIER_GO_PROFILE_REFERENCES=true` enables **Profile sections → References** after deploying the bridge for `GET` and `POST /api/mobile/v1/profile/references`. The default is off. Enabling `profile.references.read` gives paired devices, including read-only devices, access to names, relationships, companies, email addresses and phone numbers for the selected profile. Review paired devices before enabling this flag. The app shows phone and email only in the contact form. Responses are private and must never be cached. Reference edits leave document inclusion, AI sharing and sent snapshots unchanged.

  Writable devices receive `profile.references.change`. The list returns 25 entries per page in saved order. **Add reference** immediately appends a blank contact. Save requires the complete row and revision, including empty fields. Remove requires the unchanged row. Undo appends the contact with its original ID and requires the same device, profile, removal key and snapshot. Flutter retains the last removal while the screen is open. Retry an uncertain request with its original key and body or reload to check. Copy any unconfirmed edit before leaving.

  POST accepts up to 16 KiB. PostgreSQL takes a non-waiting lock on the reference table. If staging shows increased conflicts or latency, resolve pending changes and Undo, disable the flag, restart Go and refresh sessions before rolling back the bridge. Browser reference actions remain in Next.js.

- `DOSSIER_GO_PROFILE_CUSTOM_SECTIONS=true` enables **Profile sections → Custom sections**. `profile.customSections.read` lists headings by `profileId`; add `sectionId` to load one section and its ordered items. Writable devices receive `profile.customSections.change`. Choose Entries, Lines or Inline on creation. You can edit the title and scoring category on mobile. In bridge mode deploy the matching `GET` and `POST /api/mobile/v1/profile/custom-sections` routes first. In standalone mode add `DOSSIER_GO_CUSTOM_SECTION_FORMAT=true` for [confirmed format changes](STANDALONE.md#custom-section-formats).

  **Add item** immediately appends a blank, visible item. Saving preserves fields hidden by the format. The revision covers the heading and all items in order. **Move up** and **Move down** send every item ID. Deleting a section requires its full unchanged snapshot. Undo restores all child IDs and their order together; Undo for a single item appends it. Only the original device, profile, removal key and snapshot can restore a deletion. Flutter holds the latest removal while Custom sections is open. Retry an uncertain write with the same key and body or reload to check. Copy unconfirmed edits before leaving.

  Mobile supports up to 500 items per section and an 8 MiB POST body. Manage larger sections in the web app. PostgreSQL takes a non-waiting lock on both custom tables. Monitor conflicts and latency in staging. To roll back, resolve pending changes and Undo, disable the flag, restart Go and refresh mobile sessions before reverting the bridge. Browser actions remain in Next.js.

- `DOSSIER_GO_PROFILE_CERTIFICATIONS=true` enables **Profile sections → Certifications** for `profile.certifications.read`. Writable devices receive `profile.certifications.change`. Send all date components, using `null` for unknown issue or expiry dates.
- `DOSSIER_GO_PROFILE_PUBLICATIONS=true` enables **Profile sections → Publications** for `profile.publications.read`. Writable devices receive `profile.publications.change`. Citation text retains its line breaks and formatting marks.

  Deploy the bridge for `GET` and `POST /api/mobile/v1/profile/certifications` and `/api/mobile/v1/profile/publications` before enabling either flag. Each list returns 25 entries per page in saved order, including entries hidden from resumes. **Add** immediately inserts a blank entry first with **Show on resumes** enabled. Saving requires the complete entry and revision. Undo appends the last removed entry and requires its original snapshot, device, profile and removal key. Flutter retains Undo while the section is open.

  **Move up** and **Move down** send the full observed order (`previousIds`) and desired order (`ids`). If membership or order changed, reload before trying again. A successful move advances every entry revision. After an uncertain reply, retry with the exact same key and request or reload to check. The POST body limit is 256 KiB. PostgreSQL takes a non-waiting table lock on the affected section. Check conflict rates and latency against the staging baseline before expanding access. If either rises, resolve pending edits and Undo, disable the affected flag, restart Go and refresh sessions before reverting the bridge. Older clients ignore the new capabilities. Browser writes remain in Next.js.

- `DOSSIER_GO_PROFILE_PROJECTS=true` enables **Profile sections → Projects** after deploying the bridge for `GET` and `POST /api/mobile/v1/profile/projects`. `profile.projects.read` lists projects and linked IDs. `profile.projects.change` allows creating, editing, removing and restoring entries. Enabling `DOSSIER_GO_PROFILE_SKILLS=true` also gives writable devices `profile.projects.linkSkills`. The first page then includes available skill choices (up to 1,000). Project edits must include the original ordered `skillIds`, even when linking is off. A changed link invalidates the edit.
- `DOSSIER_GO_PROFILE_EDUCATION=true` independently enables **Profile sections → Education** after deploying the bridge for `GET` and `POST /api/mobile/v1/profile/education`. `profile.education.read` lists degrees, courses and certificates. `profile.education.change` allows creating, editing, removing and restoring them.

  Both sections use 25 entries per page in ID order. Adding an entry creates a blank row immediately, then opens its form. It goes first in manual order and last in date order. `SAVE` requires a complete row and the current revision. Use explicit `null` to clear a date component. `REMOVE` requires the unchanged row. Undo appends the original entry with surviving same-profile links and requires the removal snapshot, device, profile and key. Flutter keeps Undo for the latest removal in the open section. After an uncertain reply retry only with the original request and key, or reload to check. Copy any unconfirmed edits before leaving the section.

  PostgreSQL uses non-waiting table locks on `Education` or on `Project`, `ProjectSkill` and `Skill`. Monitor conflicts and latency before wider use. To roll back either section, resolve pending edits and Undo first, disable its flag, restart Go and refresh sessions before reverting the bridge. Browser edits remain in Next.js.

- `DOSSIER_GO_PROFILE_EXPERIENCE=true` enables **Profile sections → Experience**. Install the updated bridge first. `profile.experience.read` lists existing roles and volunteering entries for the selected profile in pages of 25 by ID. `profile.experience.change` allows writable devices to edit text, dates and current-role status. Every editable field must be sent, including null dates. The server checks the entry revision and request key. Save pending role edits before changing the order. Sent snapshots stay frozen.
- `DOSSIER_GO_EXPERIENCE_MANAGE=true` additionally requires `DOSSIER_GO_PROFILE_EXPERIENCE=true`. Writable devices with `profile.experience.manage` can add a work or volunteer role, move between the two, remove a role and undo the latest removal while the view is open. New roles go first in manual order and last in date order. Undo appends the original ID and restores surviving links in the same profile. `DOSSIER_GO_PROFILE_SKILLS=true` also exposes `profile.experience.linkSkills` to link, unlink or add a skill (up to 1,000 profile skills). Without it the management read still includes linked IDs for Undo, with no skill choices.

  Deploy the bridge for `GET` and `POST /api/mobile/v1/profile/experience/manage` before enabling management. `CREATE` returns the ID; retry an uncertain change only with the same device, profile, body and key. Removal and skill changes check the original links as well as the revision. Undo uses the removal key and snapshot with just the action changed to `RESTORE`. A conflict requires a reload. PostgreSQL takes short, non-waiting table locks on skills, roles and links during these transactions; check contention before rollout. To roll back, resolve pending writes and Undo requests first, disable `DOSSIER_GO_EXPERIENCE_MANAGE`, restart Go and refresh device sessions. The basic editor stays available.

- Deploy the Next bridge for `GET` and `POST /api/mobile/v1/profile/languages` before enabling `DOSSIER_GO_PROFILE_LANGUAGES=true`. Devices with `profile.languages.read` can view the shared list under **Profile sections**. Writable devices with `profile.languages.change` can confirm an addition, level change or removal across all profiles. Adding an existing name updates proficiency and preserves spelling, ID and position. New languages append to the end. Lists above 1,000 entries return a conflict. Revisions bind the selected profile and ordered shared entries. Refresh after a conflict or unconfirmed save. PostgreSQL locks `Language` without waiting before checking revisions. Monitor conflicts and latency; disable the flag before reverting the bridge or if contention disrupts editing.

- `DOSSIER_GO_PROFILE_PHOTO=true` enables `profile.photo.read` and writable `profile.photo.change` separately from basics. Deploy the Next bridge for `GET` and `POST /api/mobile/v1/profile/photo` first. The photo is shared across profiles and stays live for saved resume exports subject to document overrides. Flutter crops locally to a 720 × 960 JPEG and asks before saving. The data URL must fit 700,000 characters. Visibility changes preserve existing web photos, including older sizes, PNG and WebP. Removal clears both shared fields. Reload after conflicts or uncertain saves. Keep request bodies out of logs. Monitor upload failures and `ProfileField` lock conflicts; disable this flag before bridge rollback.

- After deploying the Next bridge for `GET` and `POST /api/mobile/v1/profile/basics`, enable `DOSSIER_GO_PROFILE_BASICS=true` to expose `profile.basics.read` and, for writable devices, `profile.basics.change`. Headline and summary belong to the selected profile. Name, contact details, date of birth, age visibility and links are shared. Flutter asks before submitting shared changes. Only submitted fields change; replacing links retires legacy Website and LinkedIn fields. Photos stay outside this endpoint. PostgreSQL takes a non-waiting write lock on `ProfileField` before checking revisions. Monitor conflicts and latency; disable this flag if contention rises or before reverting the bridge.

The paired client checks session capabilities before showing optional destinations. Requests below require a bearer token and an explicit `profileId`.

- `DOSSIER_GO_AGENT_DOCUMENTS=true` with agent review enables `agentDrafts.documents` for read-only and writable devices. `/agent-drafts/{id}/documents` exposes current prepared text and verification warnings, excluding version history, chat and private notes. Check layout on the web. Reject invalid units or more than 500 units or 512 KiB per document.
- In standalone mode `DOSSIER_GO_POSITION_STATUS=true` requires `DOSSIER_GO_POSITIONS=true`. It grants `positions.status` to writable paired devices. Only the original pairing can check `GET /positions/search` with its request key or `GET /positions/{id}/score` for the latest attempt on a complete, visible posting. Missing search jobs return 404. A retained score claim with a missing or failed job returns `UNKNOWN`. These reads never start or resume a job.
- To start Find jobs enable positions, signed internal RPC and a writable device. Set `DOSSIER_GO_POSITION_SEARCH=true` and `DOSSIER_MOBILE_POSITION_SEARCH=true` for `positions.search`. A confirmed search can spend portal quota and adds results to the shared library. Check `GET /positions/search` with the same request key. Flutter keeps the latest key in secure storage for the origin, pairing and profile. A newly submitted search replaces that lookup. Portal-specific errors may coexist with a completed search.
- Set `DOSSIER_GO_POSITION_SCORE=true` and `DOSSIER_MOBILE_POSITION_SCORE=true` for `positions.score`. Configure profile levels and scoring first. Jev, OpenAI Decisions and OpenRouter additionally require `DOSSIER_MOBILE_EXTERNAL_SCORERS=true` on Next. Mobile transport retries are disabled. Only complete postings are eligible. Next checks the posting, profile and prior score before delegation and commit. `GET /positions/{id}/score` reads the latest mobile attempt for this profile and posting only if the device owns it. Unresolved attempts block new mobile scores across pairings, including interrupted jobs before dispatch. Do not reset receipts. The bounded orphan sweep removes search and score request keys and completed score and preparation markers only after both job and pairing deletion. Queued and started reservations survive cleanup.
- `DOSSIER_GO_AGENT_PREPARE=true` and `DOSSIER_MOBILE_AGENT_PREPARE=true` require agent review and signed RPC. A writable pairing can browse complete candidates attributed to a search explicitly assigned to its selected profile with a saved scoring breakdown. The user confirms one preparation. Next reserves the candidate, extracts the posting and writes both documents. Only a committed draft appears in review. Refresh Candidates and Drafts manually after a lost acknowledgment. Interrupted mobile claims remain pending, including after a restart. Drain all earlier schedulers and writers before enabling; older restart handlers could reset a pending claim. Keep disabled during rollback and reconcile pending claims before switching versions.

- `DOSSIER_GO_GMAIL_READ=true` allows standalone clients to read the latest 20 linked headers in a conversation and the latest 20 unanswered incoming headers for the selected profile. `DOSSIER_GO_INBOX_MANAGE=true` additionally allows writable devices and browser sessions to read **shared unlinked mail** across profiles and manage saved messages. In bridge mode also enable the corresponding Next Gmail read and inbox management flags and signed RPC.
- `/inbox/messages` pages through saved incoming content. Link and unlink affect the visible thread and reject mixed ownership. `DOSSIER_GO_INBOX_MOVE=true` allows moving a thread between applications in the same profile. Handle and reopen affect one linked message. Dismiss clears one unlinked message's content in Vitae. No command contacts Gmail. Hashed `inbox:` receipts have no scheduled cleanup.

Browser Gmail sends require coordinated rollout. Drain earlier senders first. Initial applications and follow-ups use separate `application:` and `follow-up:` keys in the existing `GmailReplyDelivery` table. Keep the receipts across deletes, backup and recovery. Never roll back to senders that ignore reservations. An unresolved send blocks another attempt in that category for the application, even after edits. Check Gmail Sent before taking further action. Pre-upgrade deliveries are not backfilled.

- `DOSSIER_GO_PROFILE_SKILLS=true` enables the Skills control beside the live profile selector. Read-only devices can view skills. Writable devices can add skills, change a skill's group or confirm removal (including role and project links). Adding an existing skill updates only its group, using the same database comparison as the web editor. An empty group ungroups it. The complete list is limited to 1,000 entries. A stale list requires a refresh. PostgreSQL takes a short non-waiting write lock on the skill table before reading the revision. Test contention before enabling. Hashed `skills:` receipts are retained.
- Writable devices advertising `profile.skills.renameGroup` can use `RENAME_GROUP` with `fromGroup`, `group` and the list revision. Both labels must be nonempty and fit 60 UTF-16 units. The update preserves IDs, order and evidence links. Flutter asks before merging into an existing group. Older servers omit the capability, so Flutter hides this command. Disable the profile skills flag if lock conflicts or write latency rise during rollout.
- Deploy the Next bridge with `GET` and `POST /api/mobile/v1/profile/skills/order` before advertising `profile.skills.order` to writable devices. The existing skills flag gates both routes. The order endpoint returns its own revision covering the profile, skill identities, labels, groups, sequence and effective `skillOrder`. The original skill list response is unchanged. A manual reorder supplies every original zero-based position once, e.g. `[2,0,1]` moves the third skill to the top. Omit `positions` to change just the preference. `relevance` lets tailored resumes rank skills again while preserving the saved profile order. The preference, optional sort updates and receipt commit together. On conflict or uncertain acknowledgment, reload the saved order before editing. Disable the skills flag before rolling back to a bridge without the order routes.
- `DOSSIER_GO_MATCH_SKILLS=true` with activity enabled allows writable devices to confirm a saved gap suggestion (`profile.addMatchSkill`). `ADD_SKILL` adds or reuses the selected profile's skill and marks partial coverage. An optional revision-bound role links the skill for full coverage and accepts one optional bullet. Use the last handle as `roleAfter` to read the next 100 roles. These changes, the application revision and the receipt commit together. Undo a known gap first. Only when `addable` is absent can a valid legacy extraction provide the skill at the same requirement index. Explicit null prevents fallback.
- `DOSSIER_GO_GMAIL_DELIVERY=true` and `DOSSIER_MOBILE_GMAIL_DELIVERY=true` require signed RPC, both Gmail read flags, a writable pairing and Google send permission. Keep off until verified with a controlled mailbox. The device can review a saved email on an unsent draft or a saved follow-up on an existing thread. One recipient only. The five-minute confirmation covers the message, account, attachment names, saved source and device. PDFs are rendered at send time. Only the receipt is persisted on the phone before confirmation. An unknown outcome remains blocked even after restart. Check Gmail Sent and use the original pairing to check delivery; a replacement pairing cannot retrieve the old receipt.

- `DOSSIER_GO_APPLICATION_DETAILS=true` enables `applications.edit` for writable devices. `POST /applications/{id}/details` requires a revision, a nonempty `changes` object and an idempotency key. Only supplied fields change. Company and location are locked when `sentAt` is set because printed letters use these fields. Role or company edits refresh a blank or derived title and preserve custom titles. Deadlines use `YYYY-MM-DD`; clear one with `""`. Posting links are saved without fetching. Edits advance the application revision and leave documents, posting text, stage, linked postings and saved scores unchanged. Hashed `details:` receipts have no scheduled cleanup. Deploy the Next proxy before enabling the flag; disabling it pauses writes without removing receipts.

- `DOSSIER_GO_AGENT_REVIEW=true` enables `agentDrafts.read`. Track → Agent drafts lists pending items separately, 20 per page. In standalone mode, `DOSSIER_GO_AGENT_DECISIONS=true` requires both review and document access. Go handles confirmed decisions from writable devices and browser sessions. `agentDrafts.web=false` hides the legacy review link. Preparation still requires the bridge.
- In bridge mode, writable devices receive `agentDrafts.decide` when `DOSSIER_NEXT_INTERNAL_URL` is set. Enable `DOSSIER_MOBILE_INTERNAL=true` and `DOSSIER_MOBILE_AGENT_REVIEW=true` on Next to accept decisions. Upgrade and drain older web writers before enabling decisions. Approval links the posting when available and makes the draft visible without sending mail. Dismissal permanently deletes the draft with its documents, notes and chat, and dismisses the shared posting. Both writers check the candidate and application revisions. Hashed `agent-review:` receipts have no scheduled cleanup. An unconfirmed response requires checking Track and refreshing the queue.

- `GET /dashboard` returns three creation-period funnels and priorities. Archived applications count toward stages reached; pending reviews are excluded. Flutter applies the seven-day window using local calendar dates. `GET /inbox` uses the existing Go and Next Gmail read gates and returns up to 20 unanswered linked messages. Today promotes replies from this sample for open applications only.
- `DOSSIER_GO_POSITIONS=true` enables `positions.read` and, on writable devices, `positions.change`. `GET /positions` pages through stored postings; `saved=true` selects the shared saved library. Scores are profile-specific. `/positions/{id}/save` checks the posting revision. Draft creation with `positionId` and `positionRevision` links the shared posting atomically. Skip is local to the current deck page.
- `DOSSIER_GO_POSITION_UNSAVE=true` also requires `DOSSIER_GO_POSITIONS=true`. Writable devices receive `positions.unsave`. `POST /positions/{id}/unsave?profileId=…` takes the current `revision`, clears the shared saved mark and retains the posting and its seen state. A stale or unavailable posting returns 409. Disable the flag to withdraw Unsave; clients refresh capabilities on session reload. The web jobs action continues to use Prisma.
- `DOSSIER_GO_ACTIVITY=true` enables `activity.read` and, on writable devices, `activity.change`. `GET /applications/{id}/activity` returns up to 50 private notes, 50 interview rounds and 50 stage events. Events are shown by occurrence date. POST checks application and edited-item revisions, then writes a hashed `activity:` receipt and the change together. Receipts have no scheduled cleanup. No note text goes in receipts or provider requests. Editing a round's local details does not reschedule a calendar event.
- With activity enabled, `DOSSIER_GO_NOTE_UNDO=true` gives writers `activity.deleteNote`. Deletion checks the exact note and its dates. Undo uses the original request key and payload with `RESTORE_NOTE` on the same device. A separate `restoreNote:` receipt prevents duplicate restores. The app holds the undo data in memory; closing the view or changing the application revision can prevent undo. The restored note has a new ID and the original dates.
- With activity enabled, `DOSSIER_GO_INTERVIEW_PREP=true` shows existing valid checklists (up to 100 items and 64 KiB per round). Writers receive `activity.tickPrep` to check or uncheck an item using the current round revision. Generating preparation material stays in Next.js. Disable each child flag independently for rollback, after allowing users to finish pending undo operations. Reload sessions to refresh capabilities.
  - `nextRound` appears when the highest numbered round has a date at or before server time, the application has no future interview and Calendar has no pending reservation. `NEXT_ROUND` references that round's ID and revision and creates one undated round. Scheduling remains separate.
  - `match` shows saved requirements in order. Covered and partial items count toward coverage. Invalid or oversized matches (over 100 items, 512 KiB of stored JSON text, or a requirement over 2,000 UTF-16 units) are omitted as a whole. `MARK_GAP` and `FORGET_GAP` require the exact current gap text and application revision. Undo also requires the original `knownGapId` in `id`. These changes affect only the application's known gaps. They never add skills or start a scoring job.
  - At the `OFFER` stage, `offer` includes the posted salary and any saved terms. Send `OFFER` with all five fields; omit ID and item revision only for creation. Empty date strings clear saved dates. Offer changes preserve the original email link, posted salary and stage. No reply is drafted or sent.
  - Older clients ignore these optional fields. New clients hide the corresponding controls on older servers. Disable the activity flag to pause access without changing stored records.

`GET /api/mobile/v1/applications/{id}/pdf-styles?profileId=…` returns server theme and font IDs and display names. In standalone mode the [catalog](STANDALONE.md#document-style-catalog) requires `DOSSIER_GO_PDF_STYLES=true` and rechecks the pairing or browser session and application scope. It grants no export access.

In bridge mode the PDF route accepts `themeId`, `headFont` and `bodyFont` for one export. Omitted options use the saved theme and its font defaults. The signed print path includes the selected options. No style changes persist. Deploy Next before Go; older clients can continue using the original PDF route. The standalone Next PDF test copies `.next/static` into the standalone build when missing and verifies embedded fonts.

All switches default off. In bridge mode, pair each Go flag with the corresponding Next flag below, set `DOSSIER_NEXT_INTERNAL_URL` on Go and `DOSSIER_MOBILE_INTERNAL=true` on Next, and configure the HTTPS bridge. A session advertises the Go configuration; it cannot guarantee that Next or an external account is available.

| Device capability | Go flag | Next flag |
| --- | --- | --- |
| `documents.generate`, `documents.refine` (writable devices) | `DOSSIER_GO_DOCUMENT_AI` | `DOSSIER_MOBILE_DOCUMENT_AI` |
| `pdf.export`, `pdf.styles` | `DOSSIER_GO_PDF_READ` | `DOSSIER_MOBILE_PDF_READ` |
| `gmail.read` | `DOSSIER_GO_GMAIL_READ` | `DOSSIER_MOBILE_GMAIL_READ` |
| `gmail.drafts` (writable clients, requires Gmail read, independent of inbox management) | `DOSSIER_GO_GMAIL_DRAFTS` | `DOSSIER_MOBILE_GMAIL_DRAFTS` in bridge mode |
| `gmail.status` (standalone only, requires Gmail read and the original writable pairing; checks reply and application delivery receipts without enabling sends) | `DOSSIER_GO_GMAIL_STATUS` | None |
| `gmail.reply` (writable devices, requires both Gmail read and draft flag pairs) | `DOSSIER_GO_GMAIL_REPLY` | `DOSSIER_MOBILE_GMAIL_REPLY` |
| `calendar.read` | `DOSSIER_GO_CALENDAR_READ` | `DOSSIER_MOBILE_CALENDAR_READ` |
| `calendar.create` (writable devices, requires both Calendar read flags) | `DOSSIER_GO_CALENDAR_CREATE` | `DOSSIER_MOBILE_CALENDAR_CREATE` |
| `calendar.change` (writable devices, requires both Calendar read flags) | `DOSSIER_GO_CALENDAR_CHANGE` | `DOSSIER_MOBILE_CALENDAR_CHANGE` |

`POST .../gmail/reply` reviews the latest saved reply by email ID and draft revision. The device must display the full review and obtain explicit approval before repeating the request with the five-minute confirmation. Only Next contacts Gmail. `GET .../gmail/reply/{receipt}` checks the device-scoped database record without contacting Google. `UNKNOWN` cannot establish that delivery failed. Never automatically repeat a send. Apply both [delivery migrations](MOBILE_PLAN.md) and drain old senders before rollout.

`POST .../calendar/change` independently supports `move` and `delete` for upcoming, single, timed events with no attendees in the selected calendar. Supply the application revision, `previous` UTC time and `start` UTC time (equal to `previous` for deletion). Review first, then include the returned confirmation with the same inputs. The five-minute review binds the event version and operation. Google receives `If-Match` with the reviewed version. A precondition failure restores the previous local date if the reservation still matches. An uncertain result retains the reservation. Inspect the linked event before reconciling on the web.

`POST .../calendar/schedule` reviews a future interview for an application with no scheduled date or Calendar link. The response includes the connected account email, destination calendar, title, duration and a five-minute confirmation bound to the device, application, profile, revision and event details. Submit the same inputs with that confirmation only after explicit approval. A successful confirmation consumes the application revision, saves the date and round, and creates one event without inviting attendees. Status stays unchanged. For a timeout or an uncertain result, refresh Vitae and inspect Calendar before doing anything else. Never retry the POST automatically. See [recovery and rollback](MOBILE_PLAN.md) before enabling writes.

Next owns provider calls, printing and Google access. The signed `document-ai` command uses migration 002 and a single `DOCUMENT_AI` attempt per application. The `document-ai:` receipt binds device, key and payload. `GET .../ai/{jobId}` returns only `jobId` and `status`. The existing unit projection stays unchanged. An unresolved or failed whole-document request blocks new mobile changes and web AI starts on that application, including failures before provider execution. There is no retry or reset endpoint. Do not delete records to bypass the block.

The signed `application-read` command limits PDF downloads to 16 MiB and checks the requested revision before and after printing. Gmail returns the latest 20 visible, synced subjects with direction and time. Calendar reads the linked interview only, verifies its private application ID and checks authorization again after the Google call. Neither endpoint returns mail bodies, attendee lists or account credentials.

The optional `gmail/draft` endpoint opens the latest visible unanswered incoming message for one application. Unlike the header list, the editor receives the sender address and current reply text. `POST` compares the message ID and draft text revision, then saves to Vitae only. No Gmail API call, outgoing message, or AI job results from saving. The revision tracks text, so returning to identical text restores the same revision. Reopen after a conflict or uncertain save; never retry automatically. Web actions now require the original application and draft context. Reload older tabs and drain old Next writers before enabling mobile drafts.

Before enabling a flag, run `TestApplicationReadFullStackHTTPS` and `TestDocumentAIFullStackHTTPS` with the standalone build and disposable databases. Verify live provider and Google account behavior in staging, native sharing, retention and lock contention. Disable the affected Go flag first on unexpected errors, timeouts or duplicate execution. Drain active jobs before changing Next writers; preserve migration 002, receipts and job history during rollback.

## Requirements

- Go 1.27.0 or newer (verified with Go 1.27.1).
- An existing Vitae PostgreSQL database or SQLite file.
- The **same** DOSSIER_SECRET and DOSSIER_PASSWORD values as the web app. DOSSIER_PASSWORD is the existing Argon2id hash, never the raw password.

## Configure and run

The Go process does not auto-load .env files. Supply environment variables through your shell, service manager, or container. .env.example is a reference, not an automatic configuration loader.

PowerShell example:

```powershell
cd backend
$env:DATABASE_URL = "file:C:/path/to/a/disposable/copy/dossier.db"
$env:DOSSIER_SECRET = "use-the-existing-secret"
$env:DOSSIER_PASSWORD = "use-the-existing-argon2id-hash"
go run ./cmd/dossier-backend
```

The default listener is `127.0.0.1:8081`. Health is available at:

```text
GET http://127.0.0.1:8081/api/health
```

**Back up the database and run first against a disposable copy.** Go startup creates DossierGoMigration, MobilePairing, MobileRequest and (migration 002) MobileRegenerationAttempt plus their indexes. The Prisma schema and migration files stay unchanged. Profile listing can also create the default profile on an empty installation, matching the web app.

**Never overlap old and new Next AI executors.** Keep mobile starts disabled, drain and stop the old writer, apply Go migrations, then start one upgraded Next writer. For rollback stop intake and drain or quarantine outstanding attempts before stopping the new writer. Leave the additive tables intact and mobile execution disabled on old binaries: they cannot enforce the fence. This is a deployment requirement, with no distributed process lock.

### Configuration

| Variable | Required | Default / meaning |
| --- | --- | --- |
| DATABASE_URL | yes | file:, postgres://, or postgresql:// Vitae database |
| DOSSIER_SECRET | yes | Existing session-encryption secret |
| DOSSIER_PASSWORD | yes | Existing password hash; also fingerprints device tokens |
| DOSSIER_GO_ADDR | no | 127.0.0.1:8081 |
| DOSSIER_GO_VERSION | no | 0.8.0 |
| DOSSIER_GO_PAIRING_TTL | no | 5m; allowed 30s–15m |
| DOSSIER_GO_DEVICE_TTL | no | 720h (30 days); allowed 1h–8760h |
| DOSSIER_GO_REGENERATION_ENABLED | no | false; signed unit regeneration start and status routes |
| DOSSIER_GO_REGENERATION_STATUS | no | false; standalone GET for an existing paired unit rewrite |
| DOSSIER_GO_DOCUMENT_AI_STATUS | no | false; standalone GET for prior paired generation and refinement |
| DOSSIER_GO_DOCUMENT_WRITES | no | false; standalone Go handles edits and restores locally, bridge mode requires the internal URL |
| DOSSIER_GO_RETENTION | no | false; standalone only, enables [scheduled cleanup](STANDALONE.md#scheduled-cleanup) |
| DOSSIER_GO_RETENTION_DATA_DIR | no | empty; optional absolute private data directory for old PDF ZIP cleanup |
| DOSSIER_NEXT_INTERNAL_URL | no | empty; absolute Next origin/root required for regeneration or document writes, HTTPS except explicit loopback HTTP |
| DOSSIER_GO_REQUIRE_TLS | no | false; reject insecure mobile requests when true |
| DOSSIER_GO_TRUST_PROXY | no | false; trust X-Forwarded-Proto/Host for TLS and origin checks |

The executable does not start a TLS listener. Terminate HTTPS at a trusted reverse proxy. Enable DOSSIER_GO_TRUST_PROXY only when clients cannot bypass that proxy and reach the Go port directly. Overwrite client-provided X-Forwarded-Host, X-Forwarded-Proto and X-Forwarded-For at the proxy. Approval compares both scheme and host.

## Reverse-proxy requirement

Browser pairing approval requires both the existing `dossier_session` cookie and a same-origin request. Externally, proxy the web app and `/api/mobile/v1` through one HTTPS origin and forward the cookie, Origin, Host, X-Forwarded-Host, and X-Forwarded-Proto correctly. No permissive CORS policy is provided.

Configure the Next.js process with `DOSSIER_GO_URL=http://127.0.0.1:8081` (private service address, reachable from Next.js) and `DOSSIER_MOBILE_ORIGIN=https://dossier.example.com` (exact public origin, no trailing slash). Both are required to enable the bridge. Restart Next.js. Use identical database, password hash and secret settings in both processes. For separate containers, use the private service hostname and bind Go only on that isolated network.

Set `DOSSIER_GO_TRUST_PROXY=true` and `DOSSIER_GO_REQUIRE_TLS=true` on the private Go service. The bridge sets the forwarded scheme and host from the configured public origin, so **enforce HTTPS at the public edge**, preserve the public Host header and block direct access to both internal listeners. The bridge checks the method and path. It forwards the session cookie only on approval, the pairing secret header only on pairing status reads, and bearer credentials only on device routes. Exchange uses the secret in the request body. It does not forward client IPs; Go's IP limits are shared across users behind the bridge. Loopback HTTP is for isolated tests only.

Open **Settings → Open live applications** in the native app and enter the public HTTPS origin. The browser link opens `/pair?id=…`; enter the code from the phone and return to the app. To disable new mobile traffic remove the two Next.js bridge variables and restart. Existing tokens remain valid until revoked or expired.

### Unit-regeneration adapter (default off)

The start/status routes are implemented but invisible until all three settings are explicitly present on an isolated staging deployment:

```powershell
# Next.js process
$env:DOSSIER_MOBILE_INTERNAL = "true"
# Go process
$env:DOSSIER_GO_REGENERATION_ENABLED = "true"
$env:DOSSIER_NEXT_INTERNAL_URL = "http://127.0.0.1:3000" # use HTTPS for a remote Next service
```

Both processes must use the same database, DOSSIER_SECRET, and DOSSIER_PASSWORD. The Go URL accepts only an HTTP(S) origin or `/` root, without userinfo, query, or fragment; plain HTTP is limited to localhost, 127.0.0.1, and ::1. The client is direct (no proxy), has a 15-second bound, refuses redirects, and limits responses to 64 KiB.

**Do not enable this for production yet.** The standalone HTTPS, crash and transport failure tests pass on SQLite and PostgreSQL with a loopback provider. Live-provider parity, deployed HTTPS handoff and retention performance at production volume remain rollout gates. Enabling only one side leaves public routes or the internal RPC disabled. Read-only device tokens never receive start capability, although they may poll their own existing scoped jobs. There is no manual provider retry endpoint.

## Pairing flow

```text
Flutter                         Go backend                    Vitae web
   |  POST /pairings               |                              |
   |  code + secret + id           |                              |
   |<------------------------------|                              |
   |  GET /pairings/{id}           |                              |
   |  X-Dossier-Pairing-Secret     |                              |
   |<------------- PENDING --------|                              |
   |                               |  POST /pairings/{id}/approve |
   |                               |  cookie + six-digit code   |
   |                               |<-----------------------------|
   |  poll ----------------------> |<----------- APPROVED --------|
   |  POST /pairings/{id}/exchange |                              |
   |  secret --------------------> |                              |
   |<--------- bearer token -------|                              |
```

Pairing state is PENDING → APPROVED → CONSUMED. Approval codes, pairing secrets, and device tokens are stored only as hashes. Exchange is atomic and single-use. Device tokens use the existing `dossier_pat_` format and 30-day default expiry.

## Application contract rules

- List/get/status operations require an explicit `profileId`; create may omit it to use the first profile.
- Lists default to 50 items, allow 1–100, and order by `updatedAt DESC, id DESC`. Pass the returned opaque `nextCursor` unchanged.
- Search is case-insensitive over company, role, and title. User-entered `%` and `_` are literal, not wildcards.
- Creation requires `Idempotency-Key`: 16–128 visible ASCII characters with no leading, trailing, or embedded spaces.
- The idempotency identity includes device token, operation, key, and request payload. Same key + same payload replays; same key + different payload returns 409.
- Application responses include `revision` and a quoted `ETag`. Status changes must send that exact value as `expectedUpdatedAt`; stale writes return 409.
- Successful status changes and their StatusEvent rows commit atomically. Go revisions remain strictly monotonic even when requests arrive within the same millisecond. StatusEvent.at keeps the supplied occurrence time; updatedAt is the separate write revision. New event IDs carry their position in the application's history for undo.
- Application and document responses include sentVia where applicable. Document detail ETags use the document's updatedAt, never the application's revision.
- Document/version reads require the same explicit profileId and visibility scope as applications. Lists contain at most three documents and retained version metadata without units; detail reads return units and explicit null for unreadable legacy JSON.
- Errors use `{ "error": { "code", "message", "fields"? } }`; see openapi.yaml for route statuses and codes.

### Intentional mobile differences and open parity work

- Mobile requires an existing explicit profile scope. Unknown or orphaned profile IDs return 404 instead of using the web app's first-profile fallback.
- Mobile status writes require the current expected revision and return 409 on stale writes; the web helper serializes writes without that precondition.
- Go tracked creation wraps insertion, idempotency, snapshot, and status history in one transaction, which is stronger than the web helper's separate transactions.
- Mobile status Undo uses `area=applications` with `action: UNDO`, the current workspace revision, the application ID and confirmation. The transaction checks write order, status, furthest stage and sent date. A stale or ambiguous transition returns 409 without changing history or the snapshot. Web undo reports `superseded`.

### First send with the web Prisma client

With repository dependencies and both Prisma clients generated, set `DOSSIER_TEST_FIRST_SEND_PRISMA=1` and run `go test -race -tags=integration -count=1 -run '^TestFirstSendPrisma$' ./internal/store` from `backend/`. The default is temporary SQLite. For PostgreSQL, set `DOSSIER_TEST_POSTGRES_URL` to a disposable test server with database creation privileges.

The test opens a Go-created draft in Prisma and holds a web edit open during a Go send. The stale revision must conflict without freezing the draft or adding history. It compares both persisted JSON columns with `frozenDataForSend` for a profile-following draft and a hand-edited draft with custom sections. It also checks that a newer web event prevents undo of the Go event, then undoes both in order and verifies board position, send metadata and draft contents. Both drivers passed under the race detector.

Direct Sent and Interview creation is compared with `createTrackedApplication`, including a backfilled send date, equal event times, note trimming, history and replay of the Go request. During an open Prisma transaction changing both headline and skill, PostgreSQL froze the prior committed profile and SQLite waited and froze the updated profile.

Go application creation and status changes and the web `applyStatusChange` transaction use PostgreSQL repeatable read. Each transaction sees a consistent profile across the queries that assemble a frozen copy. Go retries serialization failures (`40001`), rechecking the request binding or expected revision. Web retries Prisma write conflicts (`P2034`) and raw-query serialization failures (`P2010` with adapter code `40001`). Both cap retries at three attempts total. These retries cover database writes only. SQLite keeps its existing transaction behavior.

`TestFirstSendConcurrentProfileCommit` requires `DOSSIER_TEST_POSTGRES_URL`. In a disposable database it blocks the `ProfileField` read, commits a headline and skill change between snapshot queries, and verifies the complete prior profile. It also queues a competing request behind the advisory lock. Direct creation yields one application and one replay; a draft transition yields one success and one stale revision conflict. Both paths write exactly one status event.

The web `frozen-copy.db.test.ts` suite also commits a headline and experience edit between reads during a first send. Before repeatable read, the snapshot combined the original headline and updated role. It now retains the original pair.

### Whole-document AI safety

Web starts serialize on the application row. Concurrent requests for the same missing document follow one job. A second active rewrite of the same letter or a second active refinement is rejected. The user message or requested tone and language commit with the queued job. Only the creator dispatches it, after commit. An interrupted web queue still uses the ordinary startup recovery policy.

Originally-queued web `write-document` and `refine` jobs remain with their original executor. Independently opted-in mobile create and scoped refine jobs use the Go ownership registry and shared worker; these are different queue selections, not adoption of legacy jobs. Web `write-document` and `refine` jobs retain application revision and profile ID provenance, with an original revision for whole-letter rewrites. A stale queued input stops before provider delegation.

During the save, the worker locks and rechecks the application. A rewrite verifies the original document again; refinement checks the user message and keeps the existing per-unit text comparison. The document, prompt attribution, history, reply and validated job result, as applicable, commit together. A late failure cannot replace a committed `DONE` with `FAILED`.

The worker rereads the effective profile (excluding the live photo) and application facts in the save transaction. Generation also checks the profile settings used for section selection, resume limits, skill order and initial theme. Changes invalidate the output and require a fresh request.

SQLite already holds a write lock. PostgreSQL takes `SHARE NOWAIT` locks on `Profile` and `Fact`, plus live profile tables for applications without a frozen copy. These locks cover inserts as well as edits until commit. They are table-wide: unrelated profile writes can briefly wait, and a conflicting writer already in progress causes the AI save to fail as stale. No locks are held during provider work. Keep the lock list in `document-guard.ts` aligned with `loadProfile` and measure contention before mobile rollout.

The independently enabled `DOSSIER_GO_DOCUMENT_AI` standalone path runs only when `DOSSIER_GO_STANDALONE=true`, `DOSSIER_GO_REGENERATION_ENABLED=true` and a real configured worker are all present. It requires no signed URL and cannot be enabled by merely declaring a provider. Read-only status checks still have their own flag.

### Document edits and restoration

**Standalone:** set `DOSSIER_GO_DOCUMENT_WRITES=true` with `DOSSIER_GO_STANDALONE=true` and an empty internal URL. `Store.ChangeDocument` handles the public request in one transaction for a writable device or authenticated browser session. It keeps up to 50 versions per document. Replaying an edit after a restore acknowledges the edit without replacing the restored content. Whole-document AI attempts that have not succeeded block new changes. Manual changes never call a provider.

**Bridge:**

The web actions and the signed Next.js `POST /api/internal/mobile/v1/document-change` share `src/lib/document-command.ts`. The internal route requires both `DOSSIER_MOBILE_INTERNAL=true` and `DOSSIER_MOBILE_DOCUMENT_WRITES=true`. Both default to off. On an isolated staging copy, configure Next first, then set `DOSSIER_NEXT_INTERNAL_URL` and `DOSSIER_GO_DOCUMENT_WRITES=true` on Go. The public endpoint is `POST /api/mobile/v1/applications/{id}/documents/{kind}/changes?profileId=…`. Older clients can ignore `documents.change`; missing means disabled. Go advertises local configuration and does not probe Next for readiness.

`TestDocumentChangeFullStackHTTPS` runs through the standalone bridge on loopback with `DOSSIER_TEST_NEXT_FULLSTACK=1`. SQLite and PostgreSQL passed session capability, edit, key reuse, stale revision, restore and replay checks with zero AI calls. Keep production disabled pending deployed HTTPS and native device verification. Disable the Go flag first on unexpected errors or failed readback, drain writes, then disable the Next document flag. Preserve receipts and history. The shared internal flag also controls regeneration.

**Both modes:** the caller supplies the profile, application, document ID and kind, expected application and document revisions, expected latest version ID (null for empty history), an idempotency key and an edit or restore. Retry the same payload and key under the original identity. The bridge signs each internal attempt with a fresh nonce. The `MobileRequest` receipt commits with the change and contains hashes instead of raw text or keys. An exact retry returns `{"applied":true}` with `Idempotency-Replayed: true` after authorization and visibility checks. This acknowledges the original commit; reload the document and history for current content. A changed payload with the same key returns 409. Cleanup preserves receipts while the token or browser session row exists.

The mobile command locks the application and document, rechecks device write access and visibility, and rejects stale revisions or ambiguous history. It edits persisted units only. A restore reads the target in the same transaction, including omitted parts, resume skill choices and saved profile changes. A metadata-only version advances the document revision too. `TestDocumentChangeMixedJourney` sends signed Go requests to the Next handler through a test HTTP listener, then verifies stale edits, restored text and replay history. `document-command.db.test.ts` covers concurrent writes, rollback and authorization on both databases.

### Document layout comparisons

`GetDocumentRenderContext` reads the layout, profile and document content in one transaction. It uses a valid saved profile for edited or sent applications and current profile data otherwise. A resume uses the current photo only when its signature and visibility rules allow it. Cover letters omit photos and use the sent day or today's date in the web server's time zone. Callers must supply `now` in that zone. These inputs contain private profile data and stay internal to the renderer.

`TestFirstSendPrisma` compares Go's inputs with the web `loadDocuments` result for both printable kinds. It covers live and hand-edited drafts, sent copies after profile, photo, theme and paper changes, photo and layout overrides, missing legacy style fields, invalid fonts, reference overrides and invalid copies or sections. `TestDocumentLayoutScope` checks visibility and rejects email. Unit tests cover photo signatures and calendar boundaries.

For resumes, `ResumeColumns` lists body sections in reading order, with heading overrides, entry IDs and selected skill names. Empty split columns keep their position. Header, contact and photo placement are separate. The Prisma journey compares this structure against `resumeContent`, `shownSections` and the web sidebar rules, including volunteering, all three custom section formats and missing profile entries.

For cover letters, `Letter.Parts` gives the visible blocks in reading order. A null text asks the renderer to supply a localized frame default; an empty string preserves an explicit edit. The web renderer still formats fallback contact details, dates and greetings. The integration fixture checks block order and compares static HTML from the saved and recomposed letters, including German, Arabic and Japanese examples.

To run the browser comparison, set `DOSSIER_TEST_DOCUMENT_BROWSER=1` alongside `DOSSIER_TEST_FIRST_SEND_PRISMA=1`. Optionally set `DOSSIER_TEST_CHROMIUM` to a local Chrome executable. Run `go test -v -race -tags=integration -count=1 -run '^TestFirstSendPrisma$' ./internal/store` from `backend/` using the disposable database setup above. The verbose report lists browser version, page counts, widths and loaded font families. The test keeps images and PDFs in memory and serves a limited set of bundled fonts locally.

Both paths use the same React components with document CSS and fixture font declarations. Six comparisons cover US Letter and A4, Arabic direction, a Japanese sidebar resume and a 32-paragraph English letter. The test requires identical preview screenshots, per-page PDF text and page counts; the long letter must span multiple pages with every paragraph in order. This checks the Go inputs in the web renderer. The deployed print route, PDF pixel comparisons and native mobile layout remain separate checks.

### Status history compatibility

Go and Next assign `ev2_<12-digit position>_<32 random hex digits>` under the application lock. Position is the existing event count plus one, including legacy events. Undo removes only the last position. Reusing a position after undo produces a fresh ID, so a stale link cannot undo its replacement. Equal times, backdated events, and cycles returning to the same status fields are covered. Export retains the IDs even though it sorts events by occurrence.

Existing IDs are unchanged. Entirely legacy histories require the latest event by occurrence time and ID to be the only transition to the current status. A repeated destination can hide a backdated cycle, so undo returns `superseded`. Numbered events must occupy consecutive positions ending at the history length. Upgrade both writers together and drain old processes before resuming writes. Old undo implementations do not understand positions; avoid rolling back one writer in isolation.

### Recovery and JSON replacement

Use a consistent full database backup for migration recovery. Keep the matching server secrets separately. JSON exports omit device tokens and execution records. Import preview remains available, but replacement checks reservations before cancelling jobs and again inside the replacement transaction. An unresolved Gmail delivery, pending Calendar marker, active mobile attempt without success (including a pre-provider failure), outstanding score or preparation request, or interrupted mobile draft claim blocks replacement across the installation with HTTP 409. Confirmed Gmail receipts survive replacement. Do not delete a reservation or retry a send to unblock an import.

For a rollback, stop new requests and drain background workers on both services. Preserve the current database and compare its receipts and edits with any restored copy before reopening writes. An older snapshot can predate successful external work. Keep affected functions disabled until outcomes are reconciled and both binaries honor the current reservations and status ordering. Test against disposable data with external calls disabled. From `backend/`, run `go test -race -tags=integration -count=1 -run '^TestRestoreMobileState$' ./internal/storetest` first with `DOSSIER_TEST_POSTGRES_URL` unset and then with a disposable PostgreSQL admin URL. The PostgreSQL fixture creates a same-cluster copy; rehearse off-host restoration separately.

### Writer rollback rehearsal

Build the current and previous Next revisions separately with their generated Prisma clients and `npm run build`. Use trusted local checkouts with distinct standalone build IDs. From `backend/`, set `DOSSIER_TEST_NEXT_FULLSTACK=1` and `DOSSIER_TEST_PREVIOUS_NEXT_ROOT` to the absolute previous **repository root**. Run the following with `DOSSIER_TEST_POSTGRES_URL` unset for SQLite, then with the disposable PostgreSQL test administrator URL. Require a PASS for each named test; a skipped test provides no evidence.

```sh
go test -race -tags=integration -count=1 -v -run '^(TestWriterRollbackHTTPS|TestRegenerationFullStackHTTPSAndStartup|TestRegenerationExecutorRestart)$' ./internal/api
```

The rehearsal authenticates through the previous bridge, switches to the current standalone server, saves one rewrite and kills the process during a second provider request. The previous server must quarantine the interrupted attempt, replay its original result and refuse a new key. The current server must preserve the edit, version and quarantine after restarting. The local provider should receive exactly two calls. Pre-dispatch, mail, Calendar, agent and score markers are seeded while Next is offline. The separate executor test interrupts acknowledgment after a document commit.

For deployment, rehearse draining the actual Go and Next services with controlled test accounts. Confirm that stale workers cannot finalize claims and that losing a Google acknowledgment cannot trigger a second send or event. Keep JSON replacement and ambiguous legacy undo inaccessible on `cb60658`: it predates the safeguards in this working tree. Keep the public method and credential restrictions at the edge if the previous bridge lacks them. Block public traffic if these restrictions cannot be maintained. The local test keeps Go running and uses loopback HTTPS; it cannot authorize a production rollback.

## AI execution decision (dark foundation)

- Next remains the only AI job executor; Go must not call providers or write AI documents. The selected internal adapter preserves the existing Prisma `Job` schema and uses a purpose-separated `mobile-internal` HKDF key plus device-token verification on both hops. HMAC is filtered before token database work and revalidated at the fresh post-await instant used for nonce purge/check, closing concurrent-purge races. Nonce tombstones use validity-bounded retention of up to 61 seconds—not a hard 60-second maximum—and a full cache fails closed.
- Next allocates one increasing revision per application/document kind/unit in the job and request transaction. Replay and compatible attachment share that revision. Next commits `providerStarted` before provider completion, checks the claimed revision inside the document/version transaction, and records success with the job result. A concurrent edit can produce `changed` before generation starts.
- Recovery resumes only current `QUEUED` attempts with an explicit false marker. Interrupted preparation becomes `FAILED_PRE_PROVIDER`; post-marker interruptions, including a committed write without job acknowledgment, are quarantined. Legacy interrupted work has unknown provider state. Attempt history survives Job deletion until application deletion. The ten-field v1 projection stays unchanged. No mobile retry is enabled, even for definite pre-provider failures. Ambiguous retry would require provider idempotency or a verifiable receipt.
- The first execution slice is start/poll only. Browser jobs retain their existing recovery and retry behavior. `MobileRequest` is required only for mobile-scoped commands; browser regeneration does not depend on the Go migration.
- Mobile regeneration disables automatic SDK transport retries. A timeout, dropped connection or 503 can hide work already performed by the provider. A received answer with invalid JSON structure can still trigger the existing correction prompt within the same attempt. Count HTTP requests separately from attempts: correction and provider compatibility handling can require multiple requests.
- Starting unit regeneration requires `DOSSIER_MOBILE_INTERNAL` on Next and `DOSSIER_GO_REGENERATION_ENABLED` plus `DOSSIER_NEXT_INTERNAL_URL` on Go. Go advertises its own configured capabilities. Next rechecks its flags independently. Whole-document AI, scoring and agent preparation have separate gates. All default off.
- [Standalone document status](STANDALONE.md#checking-earlier-document-jobs) uses `documents.regenerationStatus` and `documents.aiStatus`. Each permits the original pairing, including a device since made read-only, to check existing work. A unit job needs its durable request binding and a valid result for completion. A whole-document job needs the saved mobile scope; only a `SUCCEEDED` attempt confirms completion. Neither read changes the job, dispatches a provider request or clears a server reservation.

## Verify

From the repository’s `backend/` directory:

```bash
go fmt ./cmd/... ./internal/...
go mod tidy
go test ./...
go test -tags=integration ./...
go vet ./...
go test -race ./...
go test -race -tags=integration ./...
go build ./cmd/dossier-backend
```

Verified on 19 December 2026:

- `go test ./...`, `go vet -tags=integration ./...`, and `go build ./cmd/dossier-backend`: passed.
- `go test -race -tags=integration -count=1 -parallel 2 ./...`: passed on SQLite (33 migrations), including pairing, revocation, idempotency, pagination, profile isolation, first-send snapshots, occurrence/revision timestamps, document/version reads, origin, read-only, expiry, TLS, and header journeys.
- The same race-enabled suite passed with `-parallel 3` on disposable PostgreSQL 17 (73 migrations). Its temporary clusters were stopped and removed.
- Temporary cross-language harnesses compared Go normalization with the actual TypeScript Zod 4.6.7 schemas: 17 core snapshot/section fixtures and 4 theme/countsAs/surrogate edge cases passed, plus stored-copy and live-profile lone-surrogate round trips.
- Swagger Parser validated OpenAPI 0.3.0 and all 14 paths. Next.js bridge tests (19), TypeScript typecheck, and targeted ESLint passed. Flutter's 28 tests, analyzer, formatting checks, web build, and Android arm64 release build passed.
- Browser cookie compatibility is tested against a fixed Node jose 6.2.17 vector, including tamper, expiry, and wrong-key rejection.

Verified on 20 December 2026:

- The six-file attempt-fencing and retention suite passed **175/175 on SQLite and 175/175 on disposable PostgreSQL**. PostgreSQL emitted a `pg` deprecation warning about concurrent queries on one client. The focused route, bridge and authentication checks passed 26 tests with the opt-in mixed helper skipped outside its harness.
- Migration 002 and the mixed regeneration journey passed on SQLite and disposable PostgreSQL. Tests verify repeat migration without fabricated attempts, a committed marker visible to a separate client at provider entry, refusal to call with a stale revision, rollback of the document guard, cancellation during provider work, and recovery invoked after a committed document write with no job acknowledgment. The latter simulates the interruption at the transaction boundary; killing and restarting a deployed Next process remains a separate check.
- The dark `mobile-internal` authentication spike passed four Node tests and Go authentication tests with the race detector, vet, and executable build. Both runtimes accept the same fixed HKDF/HMAC vector and reject altered method, path, body, credential, nonce, timestamp, signature, wrong keys, and oversized bodies. The RPC remained default-off and no public AI capability was enabled.
- The shared regeneration command and disabled internal RPC passed **164 tests on SQLite and 164 on PostgreSQL**, plus **35 route/proxy/HMAC Node tests** and the internal session-audit assertion. Nonce tests cover future timestamps, second rounding, token verification crossing expiry, and a concurrent tombstone purge during token verification. Full Go race suites also passed on both databases. The PostgreSQL advisory lock returns a boolean for Prisma compatibility. Public mobile regeneration routes and AI capabilities remain disabled.
- The public adapter contract was added as OpenAPI **0.4.0**; Swagger Parser validated all **16 paths**, including the exact start-collection and status-item regeneration routes. Fresh Go unit tests, integration vet, build, and full race-enabled integration suites—including the mixed journey—passed on both SQLite and disposable PostgreSQL; the PostgreSQL cluster was removed.
- The real mixed journey passed independently on SQLite (**10 internal HTTP captures**) and disposable PostgreSQL (**11 captures**) with clean Node/Go cleanup. It covers public HTTP → Go's production internal client → loopback HTTP → the actual Next route → real Prisma command/runner/job/document/version writes → public status/document/version reads, with only `getAiProvider` faked. SQLite additionally proves real insert/claim/terminal transitions through disposable same-transaction audit triggers. Same-key replay, compatible active dedup, payload conflict, safe failure projection, and quarantine are covered.
- `TestRegenerationExecutorRestart` passed with the race detector on both databases. Go kills the Node executor during a gated fake provider call or after the document/version commit, with the success acknowledgment paused. After OS-confirmed exit, a fresh Node process runs `recoverInterruptedJobs` directly on the same database before listening. Both cases preserve the original device and job, return `FAILED` with `outcomeUnknown` on status and replay, reject a fresh key, and make zero additional provider calls. History stays at zero versions during provider interruption and one after commit.
- `TestRegenerationFullStackHTTPSAndStartup` passed with the race detector on both databases. A trusted loopback HTTPS proxy routes through the standalone Next App Router, Go API and signed Next RPC. The OpenAI-compatible client uses `timedFetch` against a local HTTP fake. The first rewrite and replay produce one provider request and one version. The test kills Next during the second request, observes the disconnect and a still-running job, then restarts the same build without reseeding. By the first successful health check, startup instrumentation has quarantined the job. Status and replay agree on `FAILED`, `outcomeUnknown=true`, `retryable=false`; a fresh key returns 409. The two attempts produce exactly two provider requests and one version in total.
- Final focused Next.js checks passed **43 tests with one intentional opt-in-helper skip**; type generation/typecheck and targeted ESLint passed. The five regeneration DB projects passed **164/164 on SQLite and 164/164 on disposable PostgreSQL**, and the PostgreSQL cluster was removed.
- The Flutter saved-job update passed **71 tests** with clean analysis and formatting. Durable records serialize same-key writers, reject malformed writes, preserve monotonic quarantine, and require a matching confirmed DONE before clearing. Pending records do not automatically resume polling after restoration. Native-device handoff and live-provider integration remain unverified.

SQLite is the default test driver. To repeat on PostgreSQL, set `DOSSIER_TEST_POSTGRES_URL` to a disposable server's maintenance database URL, then run `go test -race -tags=integration -count=1 -parallel 3 ./...`. The test role needs database creation rights and access to the `citext` extension. Each test creates a randomly named database from `template0`, runs migrations, and drops only that database during cleanup. Tests never use the application's `DATABASE_URL`.

`TestRegenerationFullStackProvider` passed with the race detector on SQLite and disposable PostgreSQL. A five-second timeout, a 503 and a connection dropped after request receipt each produced one provider request, quarantine, stable replay, fresh-key conflict and no document changes or versions. A received `{}` followed by a correction prompt produced two requests, one attempt and one version. Factory tests separately check 503 request counts for OpenAI, Anthropic, Mistral, LM Studio and the local OpenAI-compatible path.

The retention and regeneration suite passed **182/182 on each database** with the scale check enabled, including shared keys, expired and revoked tokens, unrelated operations and a 501-row backlog. The standalone HTTPS journey also ages both jobs offline and waits for the real startup sweep. Both keys return 410, changed payloads and fresh attempts on the quarantined unit return 409, and the provider count and document history stay unchanged.

To repeat the standalone journeys, run `npm run build` at the repository root with the current sources. From `backend/`, set `DOSSIER_TEST_NEXT_FULLSTACK=1` for `go test -race -tags=integration -count=1 -v -run '^TestRegenerationFullStack' ./internal/api`. Without the opt-in the tests skip. They launch and terminate their own Node processes and use temporary databases and dummy provider keys.

### Retention scale check

In an isolated test database, set `DOSSIER_TEST_RETENTION_SCALE=1` and run `npm test -- --project db src/lib/jobs/regenerate-command.db.test.ts` from the repository root. The database test setup clears the test database. The fixture installs the Go token index, loads 100,000 synthetic bindings, warms up once and times ten calls to `sweepFinishedJobs` per phase. It checks that 75,000 protected regeneration keys and 20,000 unrelated bindings survive and that ten 500-row batches clear 5,000 eligible bindings after revocation. ZIP cleanup is stubbed.

Local median milliseconds per sweep, before and after switching the token check from a correlated `NOT EXISTS` to `NOT IN` over non-null token IDs:

| Database | No deletions | 500 deletions |
| --- | ---: | ---: |
| SQLite | 37.2 → 32.7 | 57.8 → 58.7 |
| PostgreSQL | 29.0 → 21.5 | 18.6 → 13.5 |

These are observations from one Windows machine, not release thresholds. The synthetic fixture has two token rows, no retained jobs and no concurrent writers. It measures binding cleanup with warm caches. Repeat on a disposable restored copy with representative job history and concurrent writes before sizing a deployment. Never run the resetting test suite against production.

## Rollout and rollback

First run against a restored copy. Verify profile ownership, dates, status history and draft visibility in the existing web app. When frontend integration is ready, enable only `/api/mobile/v1` on a staging origin. To roll back, disable that route, stop Go and revoke paired tokens in web Settings. Keep the additive tables for safe retries. Stopping Go does not reverse application edits; reconcile them before considering a backup restore.

## Project map

- `cmd/dossier-backend`: configuration, driver registration, migration, HTTP server, graceful shutdown.
- `internal/api`: routes, DTOs, middleware, validation, errors, rate limiting.
- `internal/auth`: existing cookie/token compatibility and hashing.
- `internal/domain`: application statuses, transitions, document/version models and JSON contracts, pairing models, cursors.
- `internal/store`: PostgreSQL/SQLite persistence, snapshot assembly, and additive migration.
- `internal/storetest`: integration-only isolated schema and fixtures.

## Next migration slices

1. Verify live-provider parity and native-device handoff through deployed HTTPS before enabling the public capability.
2. Measure sweep costs on a restored production-sized copy and verify saved-job checks with native secure storage.
3. Rehearse coordinated writer upgrades and rollback on a restored copy. Check legacy event histories and exported backups before retiring status routes.
4. Verify edits and restores on native devices through deployed HTTPS. Compare native page rendering and deployed print output with the web renderer.
5. Verify whole-document AI with live providers and measure lock contention.
6. Verify native PDF sharing, linked Google reads, review expiration and durable receipt recovery with isolated accounts before enabling Google writes.
7. Verify native secure storage and browser handoff on Android and iOS devices.
8. Compare web and mobile behavior, back up data, then plan any TypeScript route retirement separately.
