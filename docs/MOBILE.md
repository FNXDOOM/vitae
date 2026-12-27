# Vitae Mobile

A Flutter implementation of the approved combined Vitae mobile direction. It opens on Daybook and uses File Cabinet, Match Deck, Proof Room, Week Ahead, and Reply Desk for the other five journeys.

## Current state

On native devices, tap the cloud icon in **Docs** or the document icon in live applications. Pair if needed, choose a profile, then open an application. The full-screen Proof Room viewer shares the application screen’s permissions for edits, restoration, AI, PDF preview and sharing. Demo records stay local. The default web build opens the demo. The [standalone web build](STANDALONE.md) uses a browser session and opens live applications.

In a paired session:

- Open **Appearance** from the profile menu or the text icon. Preview fonts, heavier text, size and theme. **Save** keeps the choices on this device. Back or **Cancel changes** restores the previous settings. Document layouts are separate.
- When manual tracking is enabled, choose **New application → Just track it** before typing in the draft form. Enter a company or role, select a stage and add a sent date if needed. If saving is unconfirmed, **Retry same request** reuses the original key. After closing the form, check Track before creating another application.
- In a reply draft, **Copy reply** copies your current edits to the system clipboard. Saving and sending are separate actions.
- In **Posting library → Sort and filter**, choose **Combine searches** to include results found by any selected search. Check the count before applying a bulk change. [Workspace controls](WORKSPACE.md) depend on server permissions.

With `pdf.styles` and `pdf.export`, choose **PDF style** on a saved resume or cover letter. Pick a server theme, heading font and body font, then **Preview style**. Share directly from the preview to use those exact bytes. Choose **Remember on this device** to prefill the style picker for this document and pairing. **Forget style** removes the local preference. Only option IDs are stored, scoped by server, pairing, profile, application, document kind and document ID. If any option disappears, the picker shows a warning and resets all fields. Ordinary preview and share actions continue to use the saved document. App appearance, stored themes and sent copies stay unchanged.

When the session advertises `documents.change`, use **Edit** on a saved unit or **Restore version** in history. Restoration asks for confirmation and may also restore skill selections, omitted parts and profile details. A conflict keeps the draft available to copy before reloading. **Retry save** repeats an unconfirmed manual request with the same key. Drafts and retry keys stay in memory only. After restarting the app, check saved text and history before making another change.

- Six responsive destinations with phone bottom navigation and a tablet side rail.
- Original Dossier paper, ink, surface, note, and application-stage colours in light and dark themes.
- Shared demo state for applications, stages, saved jobs, interviews, calendar entries, and mail drafts.
- Native Flutter entrances, ink artwork, page transitions, drag/fling gestures, haptics, and reduced-motion handling.
- Persisted appearance settings with 17 heading/body font choices, a separate note font, text scaling, and live previews.
- Original Vitae navigation icons, V monogram, font files, and SIL OFL licence notices. No runtime icon or font CDN is required.
- The live application dialog reads document units, trimming data and version history. With `pdf.export`, expand a saved resume or cover letter and select **Preview PDF** on a native device. Pinch to zoom and use the page arrows to navigate. Sharing from the preview uses the original downloaded PDF, including the server’s document fonts and theme. **Share PDF** outside the preview requests a fresh export.
- Previews allow up to 12 pages, 24 MiB of page images and 20 seconds of rendering. If preview fails, saved text and direct sharing remain available. Email documents have no PDF controls. Flutter web stays in demo mode.
- When the writable device session advertises `documents.regenerateUnit`, an eligible persisted resume or cover-letter unit can be regenerated explicitly. The viewer polls only the safe job projection with bounded backoff; email, trimmed units, non-written frame units (sender/date/signature), verbatim resume units, and read-only sessions do not expose a start control. Persisted written recipient/greeting units remain eligible. The server capability remains disabled by default.
- **Check status** reconciles a pending unit rewrite (`documents.regenerationStatus`) or whole-document generation or refinement (`documents.aiStatus`) on the original pairing. An explicit `false` hides the relevant check and keeps the pending record. Older servers may omit these fields; the app keeps their existing on-demand status checks. If the outcome is unknown, review the saved document before making another change.
- Regeneration attempts are durably scoped by a random device ID, origin, profile, application, kind, and unit in secure storage. Attempt records never contain bearer tokens or document text. A restored pending record with a known job ID offers **Check status**, including for a read-only session with access to its own job. Each tap checks once. Only the original active attempt polls automatically. Confirmed `DONE` clears a matching pending record and refreshes the document and its history. Ambiguous starts, unknown outcomes and failures remain blocked across viewer and process restoration. Widget disposal never clears a record.
- Live application details can generate a missing resume or cover letter, refine one saved document, share a server-rendered PDF, view synced Gmail subjects and inspect a linked interview. Each control requires the corresponding [server capability](BACKEND.md#optional-mobile-services-in-080).
- **Skills** beside the live profile selector opens the selected profile’s list. Add a skill, change its group or confirm removal. Removing a skill also detaches it from roles and projects. For a saved match, confirm the suggested skill and optionally link a role and one example of your work. Older roles load in batches of 100.
- **Track → Agent drafts → Candidates** shows complete postings with a saved score for a search assigned to your profile. **Prepare with AI** requests a resume and cover letter. Refresh the queue to check progress. Read the prepared documents and verify claims before approval. Approval adds a draft to Track. Dismissal deletes it.
- **Find** can search configured portals and request a score for a complete posting. Search results enter the shared library. The selected scoring service receives posting and profile data. Use **Check status** after submitting a search, or reopen **Search portals → Check last search** on the same pairing and profile. The app saves only the latest search key. On a standalone server with `positions.status`, use **Check last search** or **Check score status** directly in Find. These checks never submit new work.
- **Inbox** can manage linked and shared unlinked saved mail. Moving a thread changes its application link in Vitae. Dismissal clears the saved message content. Check the profile before linking.
- **Review application email** and **Review saved follow-up** require `gmail.delivery`. Check the sender, recipient, subject, body and any PDF filenames. Confirmation authorizes immediate dispatch. The device saves a receipt before sending. If delivery is uncertain, use the same pairing to check status and inspect Gmail Sent. Never resend an unconfirmed message.
- **Schedule interview** lets a writable device choose a local date and time for an unscheduled application. Review the Google account, calendar, title and duration before selecting **Add interview**. Reviews expire after five minutes. If the result is uncertain, check Vitae and Google Calendar before trying again.
- **Reschedule interview** and **Remove interview** require `calendar.change`. Review the old and new times before moving an event. **Delete event** removes the linked Google event and clears the Vitae date, preserving round notes. Recurring events, events with attendees and events outside the selected calendar require review on the web.
- With `gmail.reply`, reopen the saved draft and select **Review and send**. Verify the sender, recipient, subject and full message before choosing **Send reply**. Approval expires in five minutes. **Check status** reads the receipt once. After closing the dialog or restarting, open the same application on the same paired device and select **Check reply status**. If delivery stays uncertain, inspect Gmail Sent. Draft editing remains available while sending is blocked.
- Whole-document requests save device, scope, operation, revision, key and job state in `dossier.document.ai.v1`. The request text stays out of that store. **Check status** sends one request per tap. A lost start acknowledgement, unknown outcome or failure keeps further mobile changes blocked. Review the application on the web; there is no provider retry control.
- **Review email on the web** and **Manage interviews on the web** open the application on the paired HTTPS origin. The browser uses its own login. The link includes the application ID and optional tab only. Opening it does not send a message or schedule an interview.
- **Draft latest reply** opens the newest unanswered incoming message for a linked application when `gmail.drafts` is enabled. **Save draft** stores the reply in Vitae. **Review replies on the web** opens Conversation for review and explicit sending. If another writer changes the draft, copy your text before closing and reopen to see the latest version. Unsaved text stays in memory.

## Run

From the repository’s `mobile/` directory:

    flutter pub get
    flutter run -d chrome

For an Android device or emulator, with Android licenses accepted:

    flutter run -d android

For Windows, enable Developer Mode/symlink support first if Flutter requests it:

    flutter run -d windows

iOS builds require a macOS host with Xcode and an Apple developer setup.

## Verify

    dart format --output=none --set-exit-if-changed lib test integration_test
    flutter analyze
    flutter test
    flutter build web

### 27 December 2026

Flutter analysis and 335 widget and unit tests passed. The [Windows desktop suite](../mobile/integration_test/journeys_test.dart) uses test credentials and a temporary loopback server. Run it through the [Go harness](MIGRATION_CHECKLIST.md#local-phase-2-checks) so the native app and web loaders see the same disposable records. It exercises the PDF preview and intercepts the clipboard. Test sharing, device storage and screen readers on hardware before release.

### 23 December 2026

All 125 Flutter tests passed with `flutter test --no-pub`. Analysis and formatting passed. The six demo destinations were tested in light and dark themes at 320 × 700 and 640 × 360, with 100% and 130% app text size. These tests check layout errors. Screen-reader navigation, native sharing, secure storage and device frame timing still require hardware.

Demo screenshots from a 390 × 844 browser viewport: [Today](../mobile/screenshots/today.png), [Track](../mobile/screenshots/track.png), [Find](../mobile/screenshots/find.png), [Docs](../mobile/screenshots/docs.png), [Week](../mobile/screenshots/week.png), [Inbox](../mobile/screenshots/inbox.png).

### 20 December 2026

- The saved-job update passes 71 Flutter tests and `flutter analyze`. Tests cover one GET per tap, no restored POST, a 320-pixel viewport, denied access, transient failures, missing jobs, malformed responses and stale results racing replacement or quarantine.
- Flutter 3.44.2 and Dart 3.12.2.
- Changed Dart files formatted with `dart format`.
- `flutter analyze`: no issues found.
- The earlier 51-test suite covered regeneration request/decoding, replay, capability gates, terminal cache reloads, durable attempt fencing, malformed-write rejection, out-of-order quarantine protection, ambiguous-start process restoration, no automatic restore polling, plain-failure quarantine, real-dialog capability revocation, timer disposal, scope isolation, and narrow-screen regressions.
- `flutter build web`: passed with saved-job checks.
- `flutter build apk --release --target-platform android-arm64`: passed, producing a fresh 22.7 MB APK. On-device secure storage and public HTTPS handoff were not tested.

### 19 December 2026

- Flutter 3.44.2 and Dart 3.12.2.
- flutter analyze: no issues found.
- flutter test: 28 tests passed, including pairing, credential binding, profile isolation, pagination, conflicts, first-send API and File Cabinet controls, document/version decoding, viewer lifecycle/scope isolation, narrow-screen error recovery, and the original 13 demo tests.
- Current Flutter web and Android arm64 release (22.6 MB) builds passed. FlutterSecureStoragePlugin and UrlLauncherPlugin are present in the release mapping. Pairing requires the native app.
- A temporary loopback test exercised the Flutter HTTP client through Next.js, browser sign-in and approval in Edge, Go and disposable PostgreSQL. It covered exchange, profile reads, status changes, draft replay, refresh and revocation. Native keychain storage and public HTTPS were not part of that test.
- Windows build: blocked by the machine's symlink/Developer Mode requirement.
- Earlier Android demo builds ran on a Moto G62 5G (Android 13). Native pairing on hardware is pending. For Android-only work on Windows without symlinks, set `$env:FLUTTER_WINDOWS='false'` in the build shell before `flutter pub get` so Android plugin registration completes.
- iOS build: not run because this Windows host has no macOS/Xcode toolchain.

For opt-in frame timing logs use `flutter run --profile --dart-define=DOSSIER_FRAME_TIMINGS=true`. Each pair reports build/raster microseconds. A Moto G62 5G sample (Find, short drag, save swipe, Docs, Track, Today, Find) recorded 508 frames. The slower phase exceeded 8.33 ms on 67 frames and 16.67 ms on 8 frames. These are phase timings, not display FPS.

## Live integration boundary

1. Configure the private Go service and the Next.js bridge as described in [backend setup](BACKEND.md#reverse-proxy-requirement).
2. In the native app, open profile settings → **Open live applications**. Enter your server's HTTPS origin, then tap **Get pairing code**. The Flutter web preview stays in demo mode.
3. Tap **Open Vitae in browser**, sign in, enter the six digits shown on your phone and approve. Return to the app to finish the single-use exchange. The browser link contains only the pairing ID.
4. Choose a profile. The live File Cabinet refreshes on resume, every minute while active and on **Sync now**. A new draft saves to the selected profile. Use the row menu to change its stage, including marking it as sent on servers that advertise `applications.firstSend`. Stale edits trigger a refresh instead of overwriting a newer change.
5. Open an application to read its saved documents. If `documents.regenerateUnit` is true, eligible current units show **Regenerate**. One tap starts one logical attempt; queued/running status uses status GETs only. Success reloads the document and its history. Failure keeps the last confirmed content, and an ambiguous start/status/outcome never claims success or automatically starts another provider job. Quarantine and the original attempt key survive closing or process restoration; check the saved document or web app before making another change. There is no provider retry endpoint or button.
6. If you closed the viewer while a job was queued or running, reopen the same document and tap **Check status**. If the server is offline or busy, check again later. If the job has expired or its outcome cannot be verified, review the saved document or the web app. Checking never starts another rewrite.
7. Back returns to the demo. The saved connection reopens on app startup. **Disconnect** revokes the token and removes it from secure storage. If the device is lost, revoke its personal token in web Settings.

The server origin and token are stored together using native secure storage. Live application records are held in memory; there is no offline application write queue. Regeneration attempt metadata is persisted separately without duplicating the bearer token or document text. If a draft response is lost, sync first. Retrying the same company and role in the same profile reuses the request key until a different draft is submitted or the live screen closes.

See `BACKEND.md` and `../backend/openapi.yaml` for the implemented `/api/mobile/v1` contract and its limits. First-send snapshots and persisted document/version reads are verified on SQLite and PostgreSQL. The typed Flutter client decodes only the safe regeneration projection; the viewer supports capability-gated start/status polling alongside document/version reads. Full Proof Room WYSIWYG rendering/editing, provider execution, PDF rendering, Google sync, and mail delivery remain server-side work. Real unit regeneration requires explicit server enablement and the session capability. The original product boundary and later integration milestones remain in `MOBILE_PLAN.md` section 6.

## Project map

- lib/main.dart: app startup, theme mode, text scaling, and inherited design scope.
- lib/app_shell.dart: responsive navigation and destination transitions.
- lib/design/: semantic tokens, appearance persistence, shared controls, and ink painters.
- lib/data/demo_data.dart: typed demo models and the shared repository.
- lib/data/live_api.dart: secure pairing, application sync, typed document/version reads, and regeneration start/status.
- lib/data/regeneration_attempt_store.dart: strict, device-scoped durable attempt keys and quarantine records.
- lib/features/live_documents_view.dart: capability-gated document/version reader and lifecycle-safe unit regeneration status.
- lib/features/: the six screens, settings, and application/interview sheets.
- test/: widget, interaction, responsive, and repository tests.
- assets/: local brand, navigation icons, font, and licence files.

## Assets

See [asset attribution](ATTRIBUTION.md) for historical Icons8 credits and current font/brand notices. Font licence texts are in assets/fonts/licenses.
