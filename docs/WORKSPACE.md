# Paired workspace

Use the connected profile menu in Flutter. Application facts also open from a tracked application. The client discovers permissions from the paired session. All workspace features default to off; missing capabilities mean disabled. The browser keeps its existing server actions.

## Enable one area

Use the [same-origin bridge and device pairing](BACKEND.md#pairing-flow) with the updated Go service. Set the relevant Go flag from [the environment reference](../backend/.env.example), restart that service and reconnect the client. For example, `DOSSIER_GO_WORKSPACE_FACTS=true` exposes `workspace.facts.read` and permits `workspace.facts.change` on writable devices. Verify with a read-only token first.

| `DOSSIER_GO_WORKSPACE_` suffix | `area` | Read scope | Additional deletion gate |
|---|---|---|---|
| `FACTS` | `facts` | Shared facts or one application in the selected profile | No; removal supports Undo |
| `PREFERENCES` | `preferences` | Shared dashboard, search consent and exclusions | None |
| `AGENT` | `agent` | Shared schedule and recurring searches | `DELETE` |
| `APPLICATIONS` | `applications` | Selected profile including archived records, excluding pending reviews | `DELETE` |
| `STARTUPS` | `startups` | Shared tracker; link eligibility depends on profile | `REMOVE` |
| `GAP` | `gap` | Selected profile's roles | None |
| `POSTINGS` | `postings` | Shared library and searches, aggregate coverage | `REMOVE`, `DELETE_SEARCH` |
| `JUMP` | `jump` | Profile applications, shared positions and profile names | Read only |

Every enabled area advertises `workspace.<area>.read`. All except `jump` also use `workspace.<area>.change`. The deletion column requires `DOSSIER_GO_WORKSPACE_DELETION=true`, a writable device and `workspace.<area>.delete`. That flag applies to **every enabled area with permanent removal**. It grants no profile deletion permission. Disabling workspace access leaves already scheduled agent work and saved settings in place.

## Read, change and recover

1. `GET /api/mobile/v1/workspace?profileId=profile-1&area=facts` with the device bearer token. `profileId` and `area` are required even for shared data. Only facts accept `applicationId`. Only jump accepts `q` (up to 200 UTF-16 units). Send each parameter once.
2. Check `area`, `profileId`, `applicationId` (empty when omitted), `items` and `revision`. The 64-character revision binds the projection and private dependencies. Reads fail closed on inconsistent data, more than 5,000 rows in a bounded query, or more than 4 MiB of serialized revision input. A profile can exceed a limit through dependent rows, including posting finds, scores or history.
3. `POST` to the same scope with `Content-Type: application/json`, one `Idempotency-Key` (16–128 printable non-space ASCII characters) and the current revision. Maximum body: 640 KiB. For example, to create a shared fact, substitute the revision from the read:

   ```json
   {"action":"ADD","text":"Available from July","confirmShared":true,"revision":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
   ```

4. Success is `200 {"ok":true}`. Reload with GET. If only that reload fails, repeat the read. If a write's result is uncertain, retry the identical request with the original key, scope, device and body. A committed retry returns `Idempotency-Replayed: true`. Flutter preserves the pending request after a lost response, HTTP 408 or HTTP 429. Pending commands and removal details stay in memory; after closing the screen, check persisted records before issuing another command.
5. `400` indicates invalid fields, `401` an invalid pairing, `403` a permission or source restriction, `404` an unavailable scope or disabled area, and `409` a stale revision, conflicting request, oversized snapshot or busy data. Reload and review conflicts. Never generate a fresh key to retry an unresolved write.

The [API contract](../backend/openapi.yaml) includes an example per command family. The server checks the action against the query area and accepts only the fields below, plus `action` and `revision`. Confirmations must be `true`. Unless marked optional, include empty strings for unused text fields.

## Commands

### Facts

Include `confirmShared` on every shared command. Omit it on application facts. A scope holds up to 50 facts; blank text is valid and the maximum is 1,000 units.

- `ADD(text)`, `EDIT(id, text)`, `REMOVE(id)`.
- `UNDO(id, text, sort, removalKey)` uses a new request key. Return the removed row's original content and rank and the key of its removal. The server checks a device-bound digest and consumes that receipt once.

### Preferences

- `PERIOD(period)` accepts `all`, `30d`, `90d`. `DAYS(days)` accepts 1–60. `HIDE()` hides today's note using the stored browser time zone when available.
- `EMPLOYERS(text)` takes one employer per line, up to 20,000 units. Keeps the first 100 distinct normalized names of up to 100 units each.
- `ACCEPT(confirm)` records Arbeitsagentur acknowledgement. Keep `DOSSIER_JOBS_ARBEITSAGENTUR` and `DOSSIER_JOBS_SOURCE` consistent with Next. `off` disables acceptance. Current portal settings take precedence over a legacy timestamp; other portal fields survive the write. Acknowledgement alone does not switch on a disabled portal.

### Agent

- `SETTINGS(changes)` patches at least one of `enabled`, `autoDraft`, `hour` (0–23), `covers` (`any`, `half`, `two-thirds`, `all`), `maxScores` (1–30), `maxDrafts` (0–10). Enabling requires a valid enabled search. Changes can trigger future provider costs; Next runs scheduled work.
- `SAVE(name, profileId, enabled, query[, id, allProfiles])` creates a search or edits the specified ID. Use `null` for the default profile. At most three searches can be created. Omitting `allProfiles` preserves an existing choice. Enabling scoring for every profile can multiply requests.
- `query` includes `keywords`, `place`, `country`, `radiusKm`, `remoteOnly`, `postedWithin`. Enabled searches require a lowercase two-letter country. Use `null` or 10/25/50/100/200 km. Optional fields: `experience`, `experienceTo`, `payMin`, and true-only `payReach`, `payNeedsSalary`, `payNeedsCurrency`. Unsupported query fields are rejected on save. With both profile basics and targets enabled, new searches can inherit city, country, radius, remote-only mode and levels. Check the country selection when a localized name is unrecognized. The web settings page remains the authority for portal coverage.
- `ENABLE(id, enabled)`, `MOVE(id, direction)` with lowercase `up` or `down`, `DELETE(id, confirm)`.

Go converts names and aliases to search codes using the [embedded index](../backend/internal/store/search_countries.json). Unknown names leave the hint empty. After changing [web locales, aliases or codes](../src/lib/job-search/countries.ts), run `node scripts/search-countries.mjs` from the root with full ICU and TypeScript support. Review locale-data differences, then run `node scripts/search-countries.mjs --check`.

### Applications and tracking

- `ARCHIVE(id, archived)` also clears pending email status suggestions on archive. `UNDO(id, confirm)` requires a nonempty `undoStatus`. Go verifies the latest write, prior stage and sent state. Ambiguous history fails closed.
- `DELETE(id, confirm)` checks dependent records, active jobs, pending calendar reservations and unresolved mail deliveries. It does not cancel running work. Deletion can cascade; check the selected profile and back up first.
- Manual tracking uses `POST /api/mobile/v1/applications` and the existing `applications.create` permission. Supply `profileId`, company or role, optional posting text/URL, deadline, note, stage and sent date. For a relationship supply exactly one `postingId` or `startupId` and that source area's revision as `linkRevision`. Enable both workspace areas. Only `linkable` rows qualify. The application, note, status history, first-send snapshot when needed, link and receipt commit together. `positionId` with `positionRevision` remains the separate draft-from-position flow.

### Startups and gap skills

- `STATUS(id, status)` accepts `NEW`, `SAVED`, `CONTACTED`, `DISMISSED`. `NOTES(id, notes)` allows 5,000 units. `REMOVE(id, confirm)` also records matching blocks for the source record, company and website when available.
- `gap` accepts `ADD(name, roleId, evidence)`. Supply a skill name up to 100 units. Use two empty strings for an unlinked skill. Optional evidence of up to 500 units requires a current role from this profile. Saved-match prompts retain their own stricter validation.

### Posting library and jump

- `ADD(title, company, place, salary, url, description)` requires a title or company. `PASTE` takes the same fields plus `mode` and requires nonblank text. Deduplication uses a normalized URL or identity for manual entries and normalized text for pasted entries. Use Next's new-application form to retain the score of a completed web reading.
- `SAVE(id)`, `DISMISS(id)`, `RESTORE(id, saved)`, `REASON(id, reason)`, `SPLIT(id)`. Dismissal clears stored description text; restoring the mark cannot recover discarded text. Reasons collapse whitespace and store at most 200 units. Splitting reassigns search attribution. `DELETE_SEARCH(id, confirm)` removes the search and its links.
- `SEEN(ids)`, `MOVE_BACK(ids)`, `REMOVE(ids, confirm)` take 1–500 distinct IDs from the snapshot. The latter two require archived postings. A single stale or ineligible row rolls back the request. Flutter displays 50 at a time; bulk commands use all matching eligible rows across those pages. Narrow the filter above 500. Best fit uses coverage, missing must-haves and stable ordering. Salary comparisons retain unknown pay and other currencies. Applied includes direct links and normalized URL matches in the chosen profile.
- `jump` groups at most six results per category. An empty search returns up to five recent active applications. Browser destinations use the paired origin and the browser's own session.

**Combine searches** matches postings found by any selected search. A posting appears once even when multiple searches found it. Selecting just one restores that search's discovery order for ties. Check the filtered count before a bulk command.

## Rollback and verification

Disable deletion first, then affected areas, before downgrading the bridge. Preserve `MobileRequest` receipts and the shared database. PostgreSQL workspace writes acquire non-waiting table locks before reading the snapshot. Track conflicts, latency, snapshot size and receipt growth; stop expansion on contention, mismatched data or uncertain outcomes. Quiesce relevant writers before restoring a backup. Reconnect clients and verify saved state and same-key replay after re-enabling.

PostgreSQL GET requests check profile existence and load the projection in one repeatable-read transaction. They avoid `FOR SHARE` on `Profile`, which prevented a concurrent writer from acquiring its table locks. Mutations and link validation still lock the profile. Simultaneous writers can still receive HTTP 409. The job sweep only removes eligible operation families for deleted tokens; it does not prune `workspace.*` receipts.

`TestWorkspaceFeatureFlags`, `TestWorkspaceConcurrentFacts`, `TestWorkspaceFactsAndUndo`, `TestWorkspacePortalConsent`, `TestWorkspacePreferencesAgentAndStartups`, `TestWorkspaceTracking` and `TestWorkspaceRecords` exercise the HTTP contracts. `TestApplicationReadFullStackHTTPS` and `TestWriterRollbackHTTPS` cover local bridge reads, writes, replay and downgrade recovery. See [release gates](MIGRATION_CHECKLIST.md) for device, provider, production-volume and deployment checks.
