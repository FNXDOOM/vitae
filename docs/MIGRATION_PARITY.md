# Migration parity review: 31 related operations

The external `VITAE-MIGRATION-AUDIT.md` records the earlier `457a6e0` baseline: 91 missing direct implementations and 31 related operations. The initial independent source review examined `63b9fb5`, after the first eleven migration commits. This update includes the workspace changes based on that commit, reviewed 27 December 2026. The historical audit remains unchanged outside this repository.

All 31 findings have a disposition below. The [inventory](MIGRATION_INVENTORY.md) maps all 122 targets. A mapping establishes a code path. Replacing a web caller also requires fixture comparisons, operational evidence and a rollback decision. Two web preferences have optional Go delegation; all web entry points remain in place.

## Profile (13)

Compare [web actions](../src/app/%28app%29/profile/actions.ts) with the paired screens and Go transactions below.

| Web export | Current behavior and decision | Evidence |
|---|---|---|
| `saveBasics` | Changed fields use a revision. Confirm edits to shared fields; headline and summary remain profile-specific. | [Store](../backend/internal/store/basics.go), [form](../mobile/lib/features/profile_basics.dart) |
| `addSkill` | Adding an existing match moves it to the chosen group. | [Skill tests](../backend/internal/api/skills_integration_test.go) |
| `setSkillGroup` | Mobile resolves the skill by name inside the profile and checks the list revision. Web uses the ID. Keep stale-name conflicts. | [Store](../backend/internal/store/skills.go) |
| `renameSkillGroup` | Merging into another group asks for confirmation in Flutter. | [Editor](../mobile/lib/features/profile_skills.dart) |
| `removeSkill` | Removal warns about detached role and project links. Keep the profile and revision checks. | [Editor](../mobile/lib/features/profile_skills.dart), [tests](../backend/internal/api/skills_integration_test.go) |
| `reorderSkills` | Original indices represent a complete, duplicate-free permutation of the current list. Web submits IDs. | [Order tests](../backend/internal/api/skill_order_integration_test.go) |
| `setSkillOrder` | Manual order and tailored-resume relevance remain distinct. | [Controls](../mobile/lib/features/skill_order.dart) |
| `savePhoto` | New mobile uploads require a 720 × 960 JPEG. `RESTORE` separately verifies the exact prior image and visibility, including supported legacy formats. | [Store](../backend/internal/store/photo.go), [tests](../backend/internal/api/photo_integration_test.go) |
| `removePhoto` | Removal clears both shared fields. Undo from the open screen consumes the original device's receipt once. | [Photo tests](../mobile/test/profile_photo_test.dart) |
| `setPhotoOnResumes` | Shared confirmation and revision required; changing visibility preserves the stored source. | [Editor](../mobile/lib/features/profile_photo.dart) |
| `addLanguage` | Append new names; update a case-insensitive match's level without changing order. | [Tests](../backend/internal/api/languages_integration_test.go) |
| `setLanguageLevel` | Change the shared row by ID with explicit confirmation and current revision. | [Store](../backend/internal/store/languages.go) |
| `removeLanguage` | Removal affects all profiles. Keep the warning and conflict handling. | [Tests](../backend/internal/api/languages_integration_test.go) |

## Library, creation and status (5)

| Web export | Current behavior and decision | Evidence |
|---|---|---|
| `loadLibraryPage` | The [library](../mobile/lib/features/workspace_postings.dart) filters by state, portal including merged sources, search or agent, age, coverage, estimate, pay, currency and text. It supports selected-profile or anonymous best coverage, stable sorting and 50-row display pages. [Go](../backend/internal/store/workspace_postings.go) applies employer exclusions. A single search preserves discovery order; combined searches match any selected search and use library order for ties. Mobile uses a bounded snapshot. Web can page larger results. URL-based application matching stays profile-scoped. | [Web](../src/lib/library.ts), [bulk and paging tests](../mobile/test/workspace_postings_test.dart), [store journey](../backend/internal/api/workspace_records_integration_test.go) |
| `savePostingForLater` (jobs) | [Mobile searches](../src/lib/mobile-search.ts) create a portal job. [The worker](../src/lib/jobs/portal-search.ts) runs [portal searches](../src/lib/posting-searches.ts) that persist results via `keepFound`. Mobile saves an existing position by revision. It does not accept arbitrary unpersisted provider objects. Unsave was added after the audit. | [Web](../src/app/%28app%29/jobs/actions.ts), [positions tests](../backend/internal/api/positions_integration_test.go) |
| `startApplicationFrom` | Mobile can immediately link a draft using the current stored posting, or open `/new?posting=…` for browser review. The browser can fetch text from a link and choose a profile. Mobile never implicitly fetches an excerpt or sends a provider request. Check the browser's preselected profile. | [Web form](../src/app/%28app%29/new/new-application.tsx), [Go](../backend/internal/store/positions.go), [Flutter](../mobile/lib/features/live_screen.dart) |
| `trackApplication` | Explicit manual tracking supports later stages, dates, notes, posting details, and an optional current posting or startup. Stale links roll back all inserts. Simple draft creation remains available. | [Web](../src/app/%28app%29/new/actions.ts), [tracker](../mobile/lib/features/workspace_tracking.dart), [tests](../backend/internal/api/workspace_records_integration_test.go) |
| `setStatus` | First send supports `sentVia`. [Undo](../backend/internal/store/workspace_records.go) verifies the latest unambiguous event and resulting state. Web can implicitly approve pending agent drafts. Mobile requires a separate [review decision](../mobile/lib/features/agent_review.dart) before a draft appears in Track. Retain explicit approval. | [Web](../src/lib/status-actions.ts), [store](../backend/internal/store/status.go), [API tests](../mobile/test/live_api_test.dart) |

The separate `savePostingForLater` export in **new application** belongs to the original 91. Mobile `PASTE` deduplicates text and saves the posting. For a completed reading, save from the original Next.js form to retain the score. The mobile shortcut opens `/new` without transferring pasted content, a job ID or a score. A future mobile transfer must verify the completed reading against the exact profile and posting on the server.

When profile permissions allow, Go uses the [web country index](../src/lib/job-search/countries.ts) for agent defaults. Flutter still accepts older display names. The agent panel explains which portals qualify and links to `/settings?section=agent` on the paired origin. Next checks enabled portals, credentials and coverage. Unsaved query changes stay in the app; review the country in web settings before relying on a coverage hint.

## Activity, match and offer (8)

Compare [web actions](../src/app/%28app%29/applications/%5Bid%5D/actions.ts), [activity reads](../backend/internal/store/activity.go), the [mobile timeline](../mobile/lib/features/live_activity.dart) and [integration tests](../backend/internal/api/activity_integration_test.go).

| Web export | Current behavior and decision |
|---|---|
| `addNote` | A nonempty trimmed note uses the application revision and an idempotency key. History continues beyond 50 notes. |
| `updateNote` | Verify the application and note revisions. A shifted history boundary forces a reload. |
| `updateInterview` | Place, people, duration and notes use application and round revisions. Older rounds are reachable. Scheduling remains a separate calendar action. |
| `addInterviewRound` | `NEXT_ROUND` can create round one in an empty history. A future date, a pending calendar reservation or an ineligible prior round prevents duplicates. |
| `addMatchSkill` | [Saved-match suggestions](../backend/internal/store/match_skill.go) must match exactly. Optional role evidence must belong to this profile. Use `area=gap` for a pre-application skill. |
| `markKnownGap` | [Go](../backend/internal/store/match.go) requires a current saved gap and revision. |
| `forgetKnownGap` | Verify the known-gap row and requirement to prevent a stale removal from deleting its replacement. |
| `saveOffer` | [Go](../backend/internal/store/offer.go) requires OFFER and both revisions. The web action allows a broader upsert. Keep the stage restriction; confirm product intent before substituting the web writer. |

## Versions and saved mail (5)

| Web export | Current behavior and decision | Evidence |
|---|---|---|
| `listVersions` | Newest-first metadata for a visible application and document kind. Pending, archived and cross-profile records are excluded. Confirm actual web usage before retirement. | [Document store](../backend/internal/store/document.go), [history](../mobile/lib/features/live_documents_view.dart) |
| `loadVersion` | Load one version under the same application, kind and profile. Restore is a separate operation. | [Scope tests](../backend/internal/api/documents_integration_test.go) |
| `linkEmail` | `LINK` and `UNLINK` enforce unanimous ownership. `inbox.move` allows an explicitly confirmed atomic reassignment between current applications in one profile. Both revisions must match. Mixed threads and unresolved replies block reassignment. | [Web](../src/lib/google/actions.ts), [Go](../backend/internal/store/inbox.go), [Flutter](../mobile/lib/features/saved_mail.dart) |
| `markHandled` | Handle or reopen a linked message with the application's current revision. | [Widget tests](../mobile/test/saved_mail_test.dart) |
| `dismissEmail` | Dismiss an unlinked message and clear its content. Require unlinking first for linked mail. | [HTTPS journey](../backend/internal/api/regeneration_fullstack_integration_test.go) |

## Offline PDF renderer verification

`Store.RenderPDF` retains its existing scope, revision, post-render revocation and 16 MiB checks. The supplied production renderer is now independent Go HTML plus a bounded Chromium worker, configured with `DOSSIER_GO_PDF_READ` and `DOSSIER_GO_PDF_CHROMIUM`; it never calls the legacy print page or a Node process. Bundled fonts, data images, layouts, scripts and temporary style choices are handled without document-authored network access.

At `ded2f0a` plus the migration branch, the real disposable standalone API test passed without Next, and the legacy comparison produced identical screenshots, text and page counts for all six reference documents (Arabic resume/letter, Japanese sidebar resume/letter and long resume/letter). The long letter has three pages. Cancellation, wrong-profile access and revision/revocation changes return no partial document. PostgreSQL and physical-device evidence remain separately recorded in the agent report; native sharing and deployed operation are not implied by the local reference result.

## Independent unit generation (opt-in)

`DOSSIER_GO_DOCUMENT_REGENERATION` selects only the new standalone unit executor, with provider settings/model and standalone `DOSSIER_GO_REGENERATION_ENABLED`. `GoJobExecution` is the ownership registry, not a replacement for existing jobs. The Go command commits replay scope, application snapshot and attempt atomically; provider reservation precedes local discovery as well as remote API calls. A competing unit edit yields `changed`. Failures after provider start stay quarantined/UNKNOWN, with credentials and provider answers excluded from durable public errors. There is no accidental queue adoption from Next records with unrelated `type` values or weak `findLatest` matching.

The API passes the real HTTPS boundary and keeps the worker alive after its initiating request is cancelled. Unit result and version writes share the database transaction. PostgreSQL uses conditional/row-lock transitions; SQLite keeps its serial write behavior. No provider-artificial “successful” fixture replaces the actual durable journey tests. The real configured factory is opt-in at startup. Typed model and schema validation is mandatory for any later whole-document refactor, and typed SlotGenerations support is not implied by unit code.

Disabled-by-default flags remain independent for rollback. The original browser command, Next legacy jobs and Prisma history are retained. Disable unit writes before switching executors; drain and reconcile every unknown outcome first. Whole-document generation and scoped refinement are separately gated in the section above. Whole-document generation and scoped refinement are separately gated in the section above. Profile translation is separately gated below; job search/scoring, Google work, backups and administration remain unreleased follow-up work.

## Independent whole-document generation/refinement (opt-in)

The same bounded Go worker handles registered `write-document`/`refine` commands when `DOSSIER_GO_STANDALONE`, `DOSSIER_GO_REGENERATION_ENABLED` and `DOSSIER_GO_DOCUMENT_AI` are explicitly enabled with a real provider dispatcher. The shared queue does not create a second executor, and legacy web `write-documents`, rewrite and unit jobs are not adopted. Startup's provider check is local; it makes no readiness request. A real worker's presence, not a flag alone, controls the paired-device capability and native create/refine POST.

A durable request/job/attempt commits before the worker wake. A replay reads the same verified scope and reports the original job; a changed idempotency key payload refuses conflict, and missing replay mappings expire as 410. Application and original-document revisions, effective frozen/live profile, facts, presentation/tailoring preferences and original user-message correlation are checked before the provider boundary and final save. Provider discovery or chat cannot occur before reservation. Frozen/live profile selection, saved match/company/location, versioned guidance (`+own` where applicable), scoped unit text and requirement/fact warnings all participate in the structured task/result contract. Typed malformed/wrong shapes are rejected by the existing provider repair logic.

R�sum� projects and custom entries are deterministically capped by relevance with `lessRelevant` history. The model's roles/projects/education fall back to the chosen profile when omitted, and skills remain limited to its exact own names. Letter recipient lines and private sender/signature/contact framing stay under backend control. Refined source-section content is never rewritten by the model. Original unit text and verification flags are retained for undo; stale per-unit text and global source changes are never overwritten.

Document, initial or refinement version metadata, attempt/job response and assistant chat writes commit in one transaction. Responses contain `{applicationId}` on creation and `{messageId, edited}` on refinement. Pre-provider failure remains distinct from an anonymous provider-started outcome, which is preserved as UNKNOWN for manual reconciliation. Shutdown drains in-flight results, with no provider payload text written into job error or log records.

Verified with a disposable loopback HTTP provider on SQLite and PostgreSQL: nine focused store cases; generated r�sum� and letter plus scoped refinement; single ownership under two concurrent live workers; stale per-unit preservation and late-fact invalidation; independent document and unit HTTP disconnect/replay/cross-token journeys. Package race/build/vet checks were also run. No broad SQLite integration suite, production provider, physical-device or production migration completion is claimed.

Rollback retains persisted jobs/attempts/history, stops Go and reconciles unknowns before restoring a drained Next executor. Job search/scoring, Google/external jobs, imports/backup administration, coordinated service retirement, live providers and installed devices remain separate verification phases. Monitoring and deadlock/contention evidence at production scale are not established here.

## Independent profile translation (opt-in)

A separate personal-device `TRANSLATE` action uses `DOSSIER_GO_PROFILE_TRANSLATION=true` alongside standalone, global provider enablement and profile management. It is not another dispatch through legacy copy or unit/document filters. A real worker must be present for its capability. Ordinary `COPY` is unchanged.

A durable `GoProfileTranslation` record binds the original token/source/copy/revisions, operation key and scoped text package before a worker wakes. Cloning preserves every shared field, language, fact, photo and reference, and remaps copied IDs for owned rows. Only cloned headline/summary, skill name/group, experience role/location/descriptor/bullets, project bullets, education degree/notes, and custom section/item translatable fields enter `translate-profile@2`. No contact, company, reference or photo payload is sent. Skill links/formatting remain attached to the preserved row IDs. Supported Base resume languages are set canonically; an arbitrary other target does not change that preference.

Reservation and saving independently compare source, clone and shared inputs. The source's original profile-list comparison excludes only the clone that this operation created. A true shared field/language change invalidates work. All provider and timed-out/ambiguous outcomes use separate pre-provider and UNKNOWN classifications; there is no delete-clone cleanup or automatic retry. Recovery leaves QUEUED dispatchable, stops PREPARING as pre-provider failure and never re-dispatches UNKNOWN. Malformed structured results have a bounded correction path without replacing the clone. The database-worker concurrency bound is shared with existing selected AI work.

Flutter gates its language form and start button with `profiles.manage.translate`; status can be checked with `profiles.manage.translation_status`. Only the source/copy/language marker is securely persisted under the origin/device scope, never credentials or provider payload. A confirmed DONE enables the translated-profile selection. Restoring a pending marker does not automatically submit another operation.

Fresh SQLite/PostgreSQL checks cover copying/ID remapping, replay conflicts/stale starts, final clone-only commits, supported language and skill collision handling, shared-input fences, real loopback single execution under concurrent workers, transport ambiguity/UNKNOWN, bounded invalid structured answers, restart states and standalone client disconnect/replay/crowd-token status isolation. Flutter focused tests cover 202 acceptance/status/Unicode selection, disabled older capabilities, required language and restored-marker no-auto-replay. Go non-integration race tests, build, both vet forms and Dart analysis also verify this change. Installed devices, live providers, production-scale lock contention, other AI phases and runtime retirement are not verified or complete.

## Independent mobile score execution

Native mobile scoring now has an independently gated Go worker. Enable `DOSSIER_GO_POSITION_SCORE_WORKER` together with standalone, `DOSSIER_GO_REGENERATION_ENABLED` and the existing `DOSSIER_GO_POSITION_SCORE` permission. It requires a real selected AI scorer. Scoring-only startup can use the saved scoring provider and its separate key purpose without configuring the main provider; main-provider requirements for unit/document/translation work are unchanged. JEV, OpenAI Decisions and OpenRouter remain outside this Go path.

The worker acts only on newly issued `mobile-position-score` records. `score:queued` becomes `score:started`, then `score:done`, preserving the legacy slot. The new job includes the registered Go ownership marker. `PostingScore`, reasons/red flags/breakdown and `Job.result` receive the same guarded final result. Replaying a request uses the same token/profile/posting slot and recorded operation; it does not start another provider call.

Before any provider call, and again at final save, Go recomputes the complete current posting, effective profile, levels/workplace and prior profile-score fingerprint. The `score-posting@3` task emits structured factors. Go applies the 35/25/15/10/10/5 weights, must-have triple weighting, no-requirement exclusion, cap precedence and reason lines independently. Parsing uses 40 bounded numbered lines, excludes contact/reference/photo/link data and uses no arbitrary “rules-only” substitute for an unreachable model.

Provider interruption cannot be interpreted from an HTTP completion. An unfinished or uncertain job stays UNKNOWN; it is not automatically retried. Existing legacy RUNNING jobs are not adopted. A canceled initiating client does not kill the Go worker or cause a second commitment. Restart recovery excludes score records from unit/document attempt classification; queued native records remain resume-safe, and started records preserve ambiguity.

Focused `TestMobileScore...`, `TestRealMobileScore...`, `TestStandaloneMobileScoreSurvivesClientDisconnect`, `TestScoringProvider...`, `TestScoringSecretPurpose` and `TestScoring...` cases cover real structured provider calls, first and replacement scores, concurrency, source/shared changes, exact request-key hashes and profile privacy on synthetic databases. The tested HTTPS cancellation/replay flow returns only `{status,score}`. These checks do not establish live-provider quality, generic posting/scoring, Google services, production contention or installed-device accessibility.

Rollback stops and drains the worker, retains Job/MobileRequest/GoJobExecution/PostingScore rows, clears `DOSSIER_GO_POSITION_SCORE_WORKER` and optionally the shared global provider flag, and only restores another executor after UNKNOWN outcomes are reconciled. The ordinary position-score read bridge and all unlisted migrations remain separate.

## Independent FREEHIRE first-page search (opt-in)

The `DOSSIER_GO_PORTAL_WORKER` gate is independent of AI regeneration. It also requires standalone, both existing position/search permissions and an actual FREEHIRE adapter. Only the built-in, enabled first-page provider is supported; another enabled provider, installed config or unacknowledged withdrawal is not silently ignored or dispatched elsewhere. Configured catalog withdrawals remain paused without a fresh network read.

`StartPortalSearch` issues a scoped receipt with the legacy `portal-search:` operation digest and creates the saved search, job and Go ownership record in one transaction. Its replay/search-status surface retains `{status,found}`. A new worker conditionally claims only registered jobs, updates that search's portal to `searching`, and uses the real JSON endpoint with bounded/typed inputs and outputs. There is no provider request during startup or during the approval transaction. The ordinary per-provider failure state is retry-eligible; a transport completion alone never determines success. Unknown unowned RUNNING jobs are preserved, while interrupted owned runs use the ordinary failed/interrupted state, not an AI quarantine.

Saved results use actual `Posting`/`PostingFind` writes, employer exclusion and the four-layer same-job comparison. New IDs are conservative; dismissed/removed rows are not restored and full descriptions are retained over snippets. Search totals, portal status and final job result commit after the provider returns and its original job/owner transition still holds. There is no database lock held over HTTP. A real cancellation of the initiating client does not cancel its independent worker or duplicate the provider request on replay.

Focused tests cover configuration gates, idempotency/payload conflict, paused sources, duplicate suppression, source linking and employer exclusion, a conditional completed search, quota/provider failure, legacy non-adoption and guarded recovery, restricted HTTP redirects, response limits, request/result types and actual real worker/HTTPS completion/replay. Verification uses synthetic data and loopback endpoints only. Pagination, other built-ins, installed portal templates, agent automation, a native portal-retry action, physical devices and production-time provider behavior remain outside this milestone. To roll back, stop and drain Go, reconcile failed searches, retain all existing records, clear the portal worker flag and only then coordinate restoration of the legacy worker.

## Résumé and PDF follow-up

The original inventory keeps the planning disposition. The following replacements are available on standalone installations:

- `setBaseTheme`, `setBaseResumeLanguage`, `setFitBaseResume` and `setTailoringCaps` in `src/app/(app)/resume/actions.ts` now have a profile-scoped GET/POST at `profile/resume-settings`. The Flutter profile menu offers **Résumé settings** with `DOSSIER_GO_RESUME_SETTINGS`. See `TestStandaloneResumeSettings`, `resume_settings_test.dart` and `TestResumeRanksLinkedSkillsAndRestoresVisiblePositions`. Section layout editing and creation, import, duplication, modification and deletion of custom themes remain separate.
- `saveResumeSections` in `resume/actions.ts`, called from `resume/resume-workspace.tsx` and `profile/profile-editor.tsx`, has a standalone base résumé editor at `profile/resume-sections` (`DOSSIER_GO_RESUME_SECTIONS`). Flutter **Résumé sections** uses arrow controls, visibility toggles, heading edits, link and entry skill preferences. Profile-only rows, empty built-ins, deleted custom slots and `skillsOf` stay in storage. Reordering Profile-only rows from the profile page and application-specific layout editing remain separate. See `TestStandaloneResumeSections`, `TestLegacyAddressPreference`, `TestStandaloneFlutterHTTPS` and `resume_sections_test.dart`.
- Base résumé download uses `profile/resume.pdf` with `DOSSIER_GO_BASE_PDF`. `startZippingPdfs` from the legacy settings data section has a narrower replacement: `profile/documents.zip` with `DOSSIER_GO_PDF_ARCHIVE`. It exports one profile at a time and excludes archived and pending-review applications. Keep the legacy account-wide export for its original scope. See `TestStandaloneBasePDF`, `TestStandalonePDFArchive`, `TestPDFArchiveCountBeforeRendering`, `TestStandaloneWeb`, `TestStandaloneFlutterHTTPS` and `pdf_archive_test.dart`.
- Disable each flag independently and restart. Keep shared settings, documents and receipts. The standalone guide covers renderer prerequisites and delivery limits.

## Verification and release boundary

The independent `63b9fb5` review ran 15 isolated SQLite tests. Its isolated web and Flutter attempts stopped during setup. Subsequent working-tree checks used disposable databases and the configured Flutter workspace.

- The full SQLite Go integration suite and integration vet passed. Focused race runs on SQLite and PostgreSQL covered workspace, activity, photo, capability checks, loopback HTTPS and writer rollback. PostgreSQL also covered profile basics, skill grouping/order, languages, agent review, version scope and positions.
- The HTTPS journey checked stale-source and pending-delivery rejections, mail reassignment and replay. Downgrade and re-upgrade preserved a preference receipt bound to its original device and profile. These were local standalone builds.
- Flutter analysis and 329 tests passed. The UTC web run passed 3,449 tests with 36 skipped. The 14 bridge tests passed again against the expanded API contract.

Device accessibility, live providers, deployed HTTPS, production-volume contention, coordinated service rollback and web replacement remain [release gates](MIGRATION_CHECKLIST.md). No route is approved for removal.
