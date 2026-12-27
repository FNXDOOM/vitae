# Standalone Go and Flutter Web pilot

This opt-in configuration serves the live application tracker and native Flutter API over one HTTPS origin. Go handles password sign-in, device approval, application reads and writes, and browser sign-out. **Connected apps** lists paired devices and personal tokens. Revoking a token blocks future requests from that client. Browser sign-out ends the current browser session across tabs and leaves paired devices connected.

Use an isolated database and a separate local HTTPS origin. Keep the existing deployment available. The browser sign-in and pairing forms are server-rendered Go HTML; the signed-in application is Flutter. There is no Next.js, Prisma client or Node server in this configuration.

## Build and initialize

1. Build from the repository with `go -C backend build ./cmd/dossier-backend`. The local Go module in `prisma/` embeds both SQL histories during compilation. Keep that directory beside `backend/` at build time. The executable can run without the source tree.
2. From `mobile/`, build `flutter build web --release --no-web-resources-cdn --dart-define=VITAE_STANDALONE=true`. Serve only the resulting `build/web` directory. A normal demo build in the same directory replaces the live build.
3. Set `DATABASE_URL` to a disposable `file:` database or a dedicated PostgreSQL database. For a **new empty database only**, run `dossier-backend init-db`. It applies the embedded SQL, installs the 16 built-in document themes and creates Go tables in one transaction. PostgreSQL needs a public default schema and permission to install `citext`. This command has no upgrade path and writes no Prisma migration records. Keep fresh Go installations separate from Prisma migration tooling.
4. For an existing installation use a current, backed-up schema copy. Skip `init-db`. Normal startup checks core tables, then applies additive Go migrations, including `GoWebSession`. Existing Prisma history stays unchanged. This check does not validate every column or replace an upgrade rehearsal.
5. Inject `DOSSIER_SECRET` and the existing Argon2id `DOSSIER_PASSWORD` hash securely. For a new installation use a random secret of at least 32 characters and `dossier-backend hash-password`. It prompts twice without echo, or reads the first line from piped standard input. Only the hash goes to standard output. Do not pass passwords as arguments or put them in Flutter build flags.

## Package the reviewed source

From the repository root run `go -C backend run ./cmd/vitae-source`. This verifies `source-manifest.json` and writes `public/vitae-source.zip` and `public/vitae-license.txt`. Keep the ZIP with the matching Go and Flutter builds. Packaging needs no Node installation. In a Git checkout the command also checks tracked paths, permissions and untracked files. In an extracted source release it uses the reviewed manifest alone.

After changing the source, inspect all intended files for credentials, personal data and licensing, record the date and stage the reviewed changes in Git. Run `go -C backend run ./cmd/vitae-source --review`. This updates only the inventory. Check its diff against the staged files, stage the inventory and run the normal packaging command. If verification fails, resolve the unexpected change before publishing. Never automatically approve a manifest during a build.

## Serve

Use process environment variables; the binary does not load `.env`. Set `DOSSIER_GO_STANDALONE=true`, clear `DOSSIER_NEXT_INTERNAL_URL` and set `DOSSIER_GO_FLUTTER_DIR` to the absolute live build directory. Omitting the directory serves only the native API and browser forms. Set `DOSSIER_GO_SOURCE_ARCHIVE` to the matching reviewed `public/vitae-source.zip` before sharing the service. Go reads `vitae/NOTICE.md` and `vitae/LICENSE` at startup. Keep the ZIP read-only and restart with the matching archive when upgrading or rolling back. Check that `/vitae-source.zip` and `/vitae-license.txt` match both build outputs without signing in. The Chromium fixture and legacy build still use Node.

For direct HTTPS set `DOSSIER_GO_TLS_CERT` and `DOSSIER_GO_TLS_KEY` to the server certificate chain and private key. Keep the key outside the Flutter directory. The default listener is `127.0.0.1:8081`. Alternatively use `DOSSIER_GO_TRUST_PROXY=true` only on an isolated listener behind a trusted TLS terminator that replaces `X-Forwarded-For`, `X-Forwarded-Host` and `X-Forwarded-Proto` with single verified values. Keep one Go replica while the pairing limiter is process-local.

Start `dossier-backend` without arguments. Check `/api/health` and open `/` to sign in. For a native client enter that HTTPS origin and approve its code at the generated `/pair?id=…` link. Existing [capability flags](BACKEND.md) still control optional features. Enable only the operations under test.

Go uses the existing password fingerprint and login counters. It reserves attempts before hashing, caps concurrent checks at two per process and retains global backoff across Go restarts. Sessions last 24 hours or 30 days with persistence. The year-long known-browser cookie affects throttling only. Go-issued sessions include a revocable ID; a legacy session can approve a pairing but needs a new sign-in for Flutter Web. Next.js does not check the Go session table. Do not expose the legacy server on the pilot origin or assume revocation propagates to legacy session readers.

The [browser contract](../backend/browser.openapi.yaml) requires the HttpOnly session cookie plus a matching public session ID for Flutter requests. Mutations require the same origin. Device bearer credentials cannot administer connections. Inactive tokens remain visible for manual removal. For uncertain writes preserve the original session, scope, request body and idempotency key. If the session ended, reconcile persisted results before attempting another change.

## Editing documents

Enable `DOSSIER_GO_DOCUMENT_WRITES=true` to advertise `documents.change` to writable clients. Open **Docs**, select the application and edit a saved unit or confirm **Restore version**. Restores may also change omitted content, selected skills and the résumé's saved profile. Go keeps the newest 50 versions per document. Manual changes and restores work without a provider. Generation and refinement still require the original services. PDF export is independently available as described below.

For a missing acknowledgement, including a timeout or a 408 or 429 response, use **Retry save** in the same session. Keep the original key and body. A conflict requires reloading and comparing the saved result before submitting another edit. Browser receipts belong to one session. Only native bearer retries can cross to the signed bridge.

## Document style catalog

`DOSSIER_GO_PDF_STYLES=true` enables `pdf.styles` for authenticated clients, including read-only pairings. The catalog lists theme and font IDs and names for a visible application. Custom theme names are shared across the installation. Normal startup leaves existing themes untouched. Earlier Go pilot databases without themes still return an empty theme list. Do not rerun `init-db` to populate an existing installation.

The catalog does not enable `pdf.export`. Flutter keeps PDF preview, style selection and sharing hidden until export is configured and ready. To disable catalog access, clear the flag and restart Go. Clear it before returning to bridge mode.

## Independent PDF export

In standalone mode, set both `DOSSIER_GO_PDF_READ=true` and `DOSSIER_GO_PDF_CHROMIUM` to the absolute path of a local Chromium or Chrome executable. The two settings independently enable `pdf.export`; the signed bridge and `DOSSIER_NEXT_INTERNAL_URL` are not used. If either setting is absent, the capability and route are unavailable and the process does not fall back to an external renderer.

Go generates offline résumé and cover-letter HTML from the same scoped, revision-checked inputs as the existing preview/download contract. Static WOFF2 fonts and valid data-image photos are bundled in the Go executable. Document-authored network and local-file access is blocked. Chromium uses its normal operating-system sandbox, a temporary profile and a fresh process for each render; do not run it with `--no-sandbox`. At most two renders run concurrently, 16 more may queue, each render has a 25-second deadline, and output is streamed and limited to 16 MiB. Cancellation, token revocation, application/document/theme revision changes, malformed output and timeouts discard the response before any download bytes or filename are returned.

Theme and font overrides remain temporary and do not change the saved document. A4/Letter, base-resume fit levels, custom sections, entry skills, language-level graphics, contact links, frozen/live profiles, right-to-left text and bundled complex-script fonts use the same presentation rules. Flutter preview rasterizes one byte array and shares those original bytes; a failed/cancelled export does not create a partial file.

Chromium 159 comparison fixtures produced identical legacy/standalone screenshots and extracted text/page counts for Arabic résumé/letter, Japanese sidebar résumé/letter and long résumé/letter, including a three-page letter. Production rendering requires no Node.js, Next.js or React runtime, and no web page from the legacy server. The optional legacy comparison tooling still uses Node only as a test fixture.

To disable only export, clear `DOSSIER_GO_PDF_READ` and `DOSSIER_GO_PDF_CHROMIUM` and restart. Keep `DOSSIER_GO_PDF_STYLES` separately enabled if the catalog is wanted. Existing documents, themes and receipts need no schema rollback.

## Checking earlier document jobs

On the original paired device open **Docs**, select the application, then select **Check status** for a saved request. These independent options default to off:

- `DOSSIER_GO_REGENERATION_STATUS=true` enables checks on a résumé or cover-letter part. Go checks the job input, document, profile, unit and original request binding. It returns the current document and version identifiers and timestamps, the fixed `Rewriting` step when present, and the outcome. It withholds the source text, rewrite, undo data, arbitrary step text and raw errors.
- `DOSSIER_GO_DOCUMENT_AI_STATUS=true` enables checks on generation and refinement of an entire résumé or cover letter. A missing attempt or an unresolved phase, including `COMMITTED`, returns `UNKNOWN`. Only `SUCCEEDED` confirms completion.

The same pairing can still check its jobs after becoming read-only. A new pairing or browser session cannot take them over. These settings never start or resume work. Let the original runner finish pending jobs before cutover. If a result is unknown, review the persisted document and version history before taking further action.

To stop checks, disable the relevant setting and refresh the client session after restarting Go. The updated client preserves pending attempts while the server reports the checks disabled. Older clients can interpret a disabled route's 404 as an ambiguous result. Update them before disabling checks. For rollback, clear both standalone status flags, keep the jobs, receipts and attempts, and restore the corresponding bridge settings.

## Agent draft review

Enable `DOSSIER_GO_AGENT_REVIEW=true` and `DOSSIER_GO_AGENT_DOCUMENTS=true` for **Track → Agent drafts → Read documents**. Check the text and verification warnings. To allow decisions, also set `DOSSIER_GO_AGENT_DECISIONS=true`. This separate flag defaults to off. Standalone mode cannot prepare new drafts or open the legacy layout editor.

**Approve → Add to Track** keeps the application as an unsent draft. **Dismiss → Delete draft** permanently removes the pending application, including its documents, chat and notes, and dismisses the shared posting. Go refuses dismissal if the posting belongs to another application. Both actions require current candidate and application revisions.

After a missing acknowledgement use **Retry approval** or **Retry dismissal** in the same session. Flutter reuses the same key for the same decision and revisions, including after reopening a pending draft. Check Track and refresh the queue before making a different decision. Exact native retries keep the original receipt across writer changes, even after dismissal. To stop decisions while retaining read access, turn off `DOSSIER_GO_AGENT_DECISIONS` and restart. A rollback cannot recover deleted drafts.

## Saved mail

`DOSSIER_GO_GMAIL_READ=true` enables **Inbox** and the saved conversation headers for each active application. Read-only devices can see these headers. The pilot reads previously synchronized records. It cannot sync new messages, generate replies or send mail.

With the read flag enabled, `DOSSIER_GO_GMAIL_DRAFTS=true` lets writable clients open **Inbox → application → Draft latest reply**. This reveals the sender and draft for the latest unanswered incoming message. **Save draft** changes text only in Vitae. An empty draft clears the text. If another client edits the draft or a newer message arrives, copy your text and reopen the latest reply. Reopen after an uncertain save as well. Switching off drafts leaves saved text intact. When switching back to the bridge, enable the matching Next read and draft flags before reopening.

To check deliveries initiated before cutover, enable `DOSSIER_GO_GMAIL_STATUS=true` with Gmail read. Open the application using the original writable device pairing, server origin and profile. A pending receipt offers **Check reply status**, **Check application delivery** or **Check follow-up delivery**. Go looks up the saved record without contacting Gmail. A confirmed result clears only the matching device receipt. An unknown result leaves it pending: inspect Gmail Sent before taking any further action. Disabling status hides these checks and preserves the records. Browser sessions cannot use device receipts.

Enable `DOSSIER_GO_INBOX_MANAGE=true` only if writable clients should be able to read message bodies and **unlinked mail shared across all profiles**. In **Inbox → Manage saved mail**, confirm each change. **No reply needed** and **Reopen** affect one incoming message. Linking and unlinking affect the whole visible thread. `DOSSIER_GO_INBOX_MOVE=true` also permits a move between two current applications in one profile. Mixed ownership blocks reassignment. **Not job-related** permanently clears one unlinked message's content in Vitae. Gmail keeps the original.

If the response is lost, use **Retry update** while the view is open. This repeats the exact confirmed request. After closing or reloading, check the saved message before making a new decision. To disable changes and body access, clear the management flag and restart. Clear the read flag to also hide headers. For rollback keep the receipts and enable the [corresponding bridge flags](BACKEND.md#optional-mobile-services-in-080) before switching clients.

## Find job status

With `DOSSIER_GO_POSITIONS=true`, set `DOSSIER_GO_POSITION_STATUS=true` to let the original writable pairing check earlier mobile jobs. In **Find**, use **Check last search** for the selected profile, or **Check score status** on a complete posting. Browser sessions and read-only devices cannot check these jobs. Go reads the saved job and receipt without calling a portal, sending profile data or starting a worker.

Install the updated native client before switching servers. It saves the most recent search key in secure storage before submission, scoped to the origin, device and profile. Earlier versions kept the key only in the open dialog. The updated client cannot recover keys those versions discarded. Check the shared library or legacy history before submitting another search. An unknown score does not release the pending claim. Keep the original job runner available to finish work or drain it before cutover.

## Independent unit regeneration (standalone)

Set `DOSSIER_GO_STANDALONE=true`, `DOSSIER_GO_REGENERATION_ENABLED=true` and `DOSSIER_GO_DOCUMENT_REGENERATION=true`, with a provider/model in existing settings or `DOSSIER_AI_*`. Hosted Mistral and Anthropic also require a readable API key. `DOSSIER_NEXT_INTERNAL_URL` must be empty and no competing Next/Go AI worker may run. Readiness checks are local; no provider is contacted at startup.

A unit start atomically writes its durable `Job`, mobile operation and attempt. Go claims only registered Go-owned unit jobs, with the `units:<applicationId>` key and source stored in the database. The application row serializes conflicting writers, rather than relying on an in-process queue. Model discovery, decoding, loading and chat happen only after `PROVIDER_STARTED` commits. A last-text comparison prevents an edit made during generation from being overwritten. Otherwise unit text, evidence markers, version attribution, undo information, document revision and the terminal job/attempt status share one commit.

A provider failure after the reservation remains `QUARANTINED`/`UNKNOWN`: do not blindly retry or claim a saved document. Pre-provider failure is distinct. A client disconnect is also explicit: the background worker owns the job and can finish; it is not silently killed by the response ending. Raw provider messages and credentials are excluded from job errors and logs. Status still requires the verified pairing/profile/application/unit/request binding, and browser-cookie callers cannot create this native job.

Local Go transports cover Ollama, OpenAI-compatible servers, LM Studio, Anthropic and Mistral. One worker slot serves local providers, three hosted slots. Configured timeouts, bounded provider responses, fact verification, frozen/live profile selection, ordered sections, custom guidance, version marks, token usage and generation-specific HTTP errors are preserved. Protocol compatibility helpers only alter a JSON request after a committed provider reservation. Actual live provider/model and device verification is still required; the local fixtures do not establish it.

`GoJobExecution` is a small additive ownership table, not a legacy schema rewrite. It records Go-created job IDs and timestamps, preserves other jobs and does not touch Prisma history. For rollback, drain worker writes and stop Go, clear `DOSSIER_GO_DOCUMENT_REGENERATION` and optionally `DOSSIER_GO_REGENERATION_ENABLED`, keep receipt/attempt rows, reconcile unknown outcomes, and restore a drained signed Next bridge. Disable the Go worker before restoring another AI executor.

Whole-document AI, profile translation, searches/scoring, Google services, imports/exports and administration are separate unreleased migrations.

For unit regeneration, run `go -C backend test -tags=integration -race -count=1 -run '^Test(GoUnit|FactoryGeneratesThroughRealLoopbackProvider|UnitWorker|StandaloneUnitGenerationSurvivesCancelledClient)' ./internal/store ./internal/ai ./internal/jobs ./internal/api`. Use the inspected disposable PostgreSQL runner with package `./...` and that same focused selection. The tests cover durable replay, fresh edits, ownership isolation, compare-before-commit, provider reservation, cancellation recovery, one document result, and a real HTTPS request cancelled while the Go worker finishes. Real provider/model and installed-device operation remain separate manual verification.

## Independent whole-document generation and refinement (standalone)

With the provider/model configured locally, set `DOSSIER_GO_STANDALONE=true`, `DOSSIER_GO_REGENERATION_ENABLED=true` and `DOSSIER_GO_DOCUMENT_AI=true`. Leave `DOSSIER_NEXT_INTERNAL_URL` empty and do not run competing AI workers. Startup requires a real provider configuration. It does not contact a provider for readiness. The same shared bounded worker handles opted-in unit writes, so enabling this does not create an unbounded second queue. Browser-cookie and read-only clients cannot start a document task; scoped checks use the existing paired-device status protocol.

A generate creates a missing r�sum� or cover letter. A refine works on the original saved document revision, its user message, and only its scoped document. Application revision, the original document, effective frozen/live profile, facts where relevant, tone/language and generation preferences are compared before the provider boundary and in the final transaction. The saved match and company/location are retained as fallbacks. Model discovery, loading and communication are all after the provider reservation. A late source change invalidates the output instead of replacing user work.

Typed structured r�sum�/letter responses are validated before use. Roles/projects/education fall back only to profile text; skills are restricted to profile data. Recipient location comes from the job and profile-derived sender/signature/contact framing is added locally, never supplied to the model. Recipient/greeting/paragraph/label and requirement mappings are preserved. Deterministic relevance selection caps projects and custom entries and records `lessRelevant` history. Refinement forbids verbatim source-section edits, applies only non-stale unit text, keeps previous verification and requirement mappings, and commits reply/undo/history/job/attempt together. Initial document versions and prompt attribution use the task's version and any `+own` wrapper when customized guidance contributed.

The final saved document and `{applicationId}` or `{messageId, edited}` job response are atomic. A late or unclassified provider result does not overwrite a committed terminal attempt. Pre-provider failure is distinct from an ambiguous provider-started outcome. Review `UNKNOWN` rather than retrying blindly. The additive `GoJobExecution` registry discriminates ownership; the worker never adopts legacy `write-document`/`refine`/`regenerate-unit` or any unrelated queue. Keep the existing bridge choices for other workflows.

For rollback, stop Go and drain the shared worker first. Keep job, receipt, attempt, document and history rows. Clear the AI execution flags, coordinate reconciliation of unknown attempts, and only then restore the drained signed executor. Do not interpret unknown responses as success and do not delete attempt rows to bypass the fence. This milestone does not retire legacy web rewriting, the bridge, TypeScript actions, profile translation, other AI work, Google/external protocols, bulk operations, administration, runtime retirement, or live provider/device verification.

The focused tests include real loopback structured generation and refinement, private-prompt boundaries, replay and idempotency-key mismatch, malformed source scope refusal, two live workers claiming one job, before/final source comparisons, stale unit text preservation, previous verification/undo history, receiver cancellation during a real standalone TLS request, and pre-provider versus UNKNOWN recovery. Use the focused document names under `TestDocument...`, `TestTwoWorkersClaimDocumentOnlyOnce`, and `TestStandalone...GenerationSurvivesCancelledClient` in `docs/MIGRATION_PARITY.md`, not the full SQLite integration suite. Real providers, device behavior, coordinated rollback and production observation remain separate verification gates.

## Scheduled cleanup

`DOSSIER_GO_RETENTION=true` enables a standalone worker. Leave it off while another scheduler owns the database. Test on a backup copy first. The first pass runs after 15 minutes, then every 15 minutes, with one pass at a time and a 30-second context deadline. Unlike the legacy startup sweep, each pass removes at most 500 rows per category. Large backlogs can take several passes. Monitor the logged counts, duration, database failure warnings and `download_error`.

The worker reads `jobRetentionHours` each pass (1, 24, 168 or 720 hours, default 24). It deletes older finished or failed jobs, using the last update when the finish time is missing, and removes expired pastes and browser sessions. The same transaction preserves unresolved legacy mobile rewrites as `LEGACY_UNKNOWN` and removes eligible receipts only after the issuing token or session is gone. Unresolved score claims and unrelated operations stay intact. The legacy worker skips browser receipts. Keep that change on any bridge used alongside a pilot database.

Leave `DOSSIER_GO_RETENTION_DATA_DIR` empty for database-only cleanup. To remove expired PDF exports, explicitly set it to the absolute private data directory containing `downloads/`. After database commit, Go removes at most 500 regular UUID-v4 `.zip` files older than an hour there. Keep this directory private and separate from served assets. File cleanup is independent of the database transaction. Disabling the worker stops future passes; restoring deleted data requires a backup.

## Local verification and rollback

Run `go -C backend test -tags=integration ./...` and, from `mobile/`, `flutter analyze` and `flutter test`. With the live build, Playwright Chromium and repository development dependencies installed, set `DOSSIER_TEST_STANDALONE_WEB=1` and run `go -C backend test -race -tags=integration -count=1 -run '^TestStandalone' ./internal/api`. The fixture starts a temporary loopback HTTPS server with a test certificate, creates a disposable database, signs in, syncs, reloads, approves a phone and signs out. For PostgreSQL point `DOSSIER_TEST_POSTGRES_URL` only at a disposable test cluster with database creation rights.

For document and cleanup checks run `go -C backend test -tags=integration -race -count=1 -run '^(TestStandaloneDocument|TestStandaloneRegenerationStatus|TestStandaloneRetention|TestStandaloneWeb|TestDocumentChangeHandoff|TestRegenerationStatusHandoffHTTPS)' ./internal/api`. Set `DOSSIER_TEST_NEXT_FULLSTACK=1` with a current production Next build for the handoff fixtures. With the Windows Flutter toolchain, set `DOSSIER_TEST_FLUTTER=1` and run `TestStandaloneFlutterDocumentsHTTPS` separately. It checks both kinds of saved jobs, loses a real save acknowledgement, retries and restores an earlier résumé, then checks the database.

For review and mail checks run `go -C backend test -tags=integration -race -count=1 -run '^TestStandalone(Agent|SavedMail|Reply|MailStatus|Web$)|^TestAgentReviewQueue$' ./internal/api`. Set `DOSSIER_TEST_NEXT_FULLSTACK=1` with a current production Next build for `TestAgentDecisionHandoffHTTPS` and `TestSavedMailHandoffHTTPS`. With `DOSSIER_TEST_FLUTTER=1`, `TestStandaloneFlutterAgentHTTPS` and `TestStandaloneFlutterMailHTTPS` test confirmation, unsent drafts, delivery receipts and lost acknowledgements.

For Find checks run `TestStandalonePositionStatus` and `TestStandaloneWeb`. With the same Next and Flutter test flags, `TestPositionStatusHandoffHTTPS` compares both servers and `TestStandaloneFlutterFindHTTPS` checks saved jobs on desktop.

For theme checks run `go -C backend test -tags=integration -race -count=1 -run '^Test(StandaloneThemeSeed|StandalonePDFStyles.*|PDFStylesHandoffHTTPS|StandaloneWeb)$' ./internal/api`. Set `DOSSIER_TEST_NEXT_FULLSTACK=1` with the original web dependencies and build to compare every built-in field and the signed catalog. The standalone server and fresh initialization require neither.

For the internal PDF checks run `go -C backend test -tags=integration -race -count=1 -run '^Test(PDFExport.*|PDFFileName.*|PDFDisposition|StandalonePDFEndpoint|PDFDisposition)$' ./internal/api ./internal/store`. Set `DOSSIER_TEST_CHROMIUM` to a controlled absolute browser executable for the independent HTTPS download. Other export tests use a test renderer to change records, cancellation, access and limits during rendering. Legacy signed-response comparisons only test protocol compatibility; they do not prove renderer independence.

For the print layout comparison, set `DOSSIER_TEST_FIRST_SEND_PRISMA=1` and `DOSSIER_TEST_DOCUMENT_BROWSER=1` with the generated Prisma clients and Chromium available. Run `go -C backend test -tags=integration -race -count=1 -run '^TestFirstSendPrisma$' -v ./internal/store`. The legacy React output is the reference only; the candidate is complete offline Go HTML. The comparison checks identical screenshots, text/page order, direction, fonts and images. `DOSSIER_TEST_PDF_ALL_THEMES=1` additionally exercises every built-in theme and A4/Letter in `TestStandalonePDFAllBuiltInsAndPaper`.

To roll back a local trial, drain writes, stop the pilot, restore the previous frontend and bridge configuration, and clear the standalone, agent decision, Gmail status, position status, retention, TLS, Flutter and source settings. Keep the existing database, Go tables and receipts intact. Enable the [signed document route](BACKEND.md#document-edits-and-restoration) and the signed agent review route before resuming those native writes through the bridge. Reconcile browser edits and decisions before ending their sessions. A fresh pilot database is disposable. Never run `init-db` against production.

## Remaining dependencies

The original application remains necessary for OAuth and connector flows, provider calls, other AI jobs, imports, exports and additional web workflows. Standalone tailored documents have an independent opt-in renderer, and Independent native unit rewrites, and separately opted-in r�sum�/cover-letter generation and scoped refinement, have real local executors. Profile translation, searches/scoring, Google services, imports, base/document bulk exports and web-only administration still require migration. Some Flutter links still target legacy web pages. Native unit regeneration cannot be used from a browser-cookie session. Browser parity, schema upgrades, production data measurements, real devices and providers, deployed observation and coordinated rollback remain release gates. See the [migration checklist](MIGRATION_CHECKLIST.md).
