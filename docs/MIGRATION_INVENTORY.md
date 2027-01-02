# Web operation inventory

261 server actions and 36 HTTP methods. Proposed targets: 122 migrate, 175 retain, 0 decide. 160 mobile and 2 web method/path pairs match between Go and OpenAPI.

81 of 297 operations have no mapped Go path. 216 have a related handler, including partial replacements and bridge routes. These counts measure mapping coverage only. Full method and path entries include standalone browser and health routes checked against both OpenAPI contracts.

Among the mapped operations, 6 actions and 2 internal routes are explicitly marked **Bridge required** for agent preparation, Gmail or Calendar. Internal routes can serve the same workflows as actions. Other mappings still need caller and behavior review before cutover.

Generated from production TypeScript modules with a top-level use-server directive and explicit API method exports. Excludes dev pages, test fixtures, generated code, implicit HTTP methods and direct data reads from server components. Action callers are static references or imports relative to src; route callers are expected client categories. Trace dynamic use and external consumers before removal.

Current entry owner: Next.js for every module. The mobile catch-all forwards to Go; internal mobile routes execute in Next. `rememberListView` and `reorderBoard` also have web-only opt-in Go handlers, but their Next.js server actions remain the web entry points; these optional handlers are not a full cutover. Review the transaction owner separately before switching callers.

The proposed split records the original planning boundary. Standalone Go and Flutter now cover some retained workflows independently. See [standalone configuration and rollback](STANDALONE.md) and the test leads for scope limits. The original callers still need review before retirement. Mixed settings and destructive resets need a coordinated transaction before splitting. New exports default to Decide.

All 122 targets have direct mappings. Two application preferences remain web-only delegations covered by `TestWebApplicationPreferences`. The eight [workspace areas](WORKSPACE.md) include Undo for the latest unambiguous status transition. See the [31-operation review](MIGRATION_PARITY.md) for behavioral differences. Standalone supports confirmed custom section format changes and paired-device translation. Profile file import still uses Next.js. Confirm usage of the three version actions without static callers before retirement. A single example per multiplexed RPC is shown; see the [backend guide](BACKEND.md#optional-mobile-services-in-080) for the other operations.

**Migrate** proposes moving eligible domain logic to Go. **Retain** keeps the Next boundary, including AI and rendering. **Decide** needs review. These are planning defaults, never cutover approval. A dash means no direct equivalent mapped. Mobile Go paths are suffixes of `/api/mobile/v1`; web-only opt-in handlers are shown with their full `/api/web/v1` route and do not imply Flutter support or cutover. Flutter names refer to `mobile/lib/features`, and test leads are related coverage only. Gap means cross-runtime parity evidence is still needed.

Regenerate with `node scripts/migration-inventory.mjs`; use `--check` to detect drift. Review all changes against [the checklist](MIGRATION_CHECKLIST.md).

## [`src/app/(app)/actions.ts`](<../src/app/(app)/actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| chooseUsagePing | `app/(app)/settings/about-section.tsx`<br>`app/(app)/usage-ping-dialog.tsx` | Retain | — | — | Gap |
| hideDailyNote | `app/(app)/daily-note.tsx` | Migrate | workspace | workspace_preferences | TestWorkspacePreferencesAgentAndStartups |
| rememberDashboardPeriod | `app/(app)/period-filter.tsx` | Migrate | workspace | workspace_preferences | TestWorkspacePreferencesAgentAndStartups |
| rememberQuietDays | `app/(app)/quiet-days.tsx` | Migrate | workspace | workspace_preferences | TestWorkspacePreferencesAgentAndStartups |
| writeDailyNoteAction | `app/(app)/daily-note.tsx` | Retain | — | — | Gap |

## [`src/app/(app)/agent/actions.ts`](<../src/app/(app)/agent/actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| approveAgentDraft | `app/(app)/agent/agent-screen.tsx` | Retain | agent-drafts/{id} | agent_review | TestStandaloneAgentDecision + TestStandaloneAgentRace (approval leaves an unsent draft) |
| deleteRecurringSearch | `app/(app)/settings/recurring-searches.tsx` | Migrate | workspace | workspace_agent | TestWorkspacePreferencesAgentAndStartups |
| dismissAgentCandidate | `app/(app)/agent/agent-screen.tsx` | Retain | agent-drafts/{id} | agent_review | TestStandaloneAgentDecision (prepared drafts only) |
| moveRecurringSearch | `app/(app)/settings/recurring-searches.tsx` | Migrate | workspace | workspace_agent | TestWorkspacePreferencesAgentAndStartups |
| prepareAgentDraft | `app/(app)/agent/agent-screen.tsx`<br>`app/(app)/jobs/agent-draft.tsx` | Retain | agent-candidates/{id}/prepare | agent_review | Bridge required: candidate preparation still runs in Next (draft.db.test.ts). |
| restoreAgentCandidate | `app/(app)/agent/agent-screen.tsx` | Retain | — | — | Gap |
| runAgentNow | `app/(app)/agent/agent-screen.tsx` | Retain | — | — | Gap |
| saveAgentSettings | `app/(app)/settings/agent-section.tsx` | Migrate | workspace | workspace_agent | TestWorkspacePreferencesAgentAndStartups |
| saveRecurringSearch | `app/(app)/settings/recurring-searches.tsx` | Migrate | workspace | workspace_agent | TestWorkspacePreferencesAgentAndStartups |
| setRecurringSearchEnabled | `app/(app)/settings/recurring-searches.tsx` | Migrate | workspace | workspace_agent | TestWorkspacePreferencesAgentAndStartups |

## [`src/app/(app)/applications/[id]/actions.ts`](<../src/app/(app)/applications/[id]/actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| addApplicationSection | `app/(app)/applications/[id]/application-view.tsx` | Retain | applications/{id}/draft-section-additions | resume_sections | Partial: application-view.tsx → Add from profile for live unsent drafts only. DOSSIER_GO_DRAFT_SECTION_ADDITIONS. TestDraftSectionAdditions, TestStandaloneFlutterHTTPS. Retain frozen, application-owned and sent copy behavior. |
| addInterviewRound | `app/(app)/applications/[id]/interview-panel.tsx` | Migrate | activity | live_activity | TestActivityJourney |
| addLetterParagraph | `app/(app)/applications/[id]/application-view.tsx` | Retain | documents/{kind}/changes | live_documents_view | TestStandaloneDocumentParts + TestStandaloneDocumentPartsGroups (DOSSIER_GO_DRAFT_PARTS; unsent drafts, including displayed frame defaults; moves one place) |
| addMatchSkill | `app/(app)/applications/[id]/application-view.tsx` | Migrate | activity | live_match | TestActivitySkill |
| addNote | `app/(app)/applications/[id]/notes-tab.tsx` | Migrate | activity | live_activity | TestActivityJourney |
| deleteNote | `app/(app)/applications/[id]/notes-tab.tsx` | Migrate | activity | live_activity | TestActivityNoteUndoAndPrep |
| discardMessageDraft | `app/(app)/applications/[id]/message-draft-card.tsx` | Retain | applications/{id}/message-draft | message_draft | message-draft-card.tsx and page.tsx → DOSSIER_GO_MESSAGE_DRAFTS. TestStandaloneMessageDraft, TestStandaloneMessageDraftConcurrent, TestStandaloneFlutterMailHTTPS, TestStandaloneFlutterHTTPS. Local saved messages only; generation and Gmail delivery remain separate. |
| editEntryDetails | `app/(app)/applications/[id]/application-view.tsx` | Retain | applications/{id}/draft-entry-details | resume_sections | Partial: DOSSIER_GO_DRAFT_ENTRY_DETAILS and DOSSIER_GO_DRAFT_ENTRY_SKILLS support combined edits. DOSSIER_GO_SENT_COPY_EDITS enables sent-entry-details. DOSSIER_GO_SENT_ENTRY_SKILLS supports separate or paired selection with a saved layout. TestDraftEntryDetails, TestDraftSync, TestSentCopy, TestSentSkills and Windows/Web journeys. Retain inherited sent layouts. |
| editResumeHeader | `app/(app)/applications/[id]/application-view.tsx` | Retain | applications/{id}/draft-header | resume_sections | Edit a draft header or copy reviewed profile contacts with DOSSIER_GO_DRAFT_HEADER. DOSSIER_GO_SENT_COPY_EDITS enables sent-header for manual corrections while preserving delivery settings. TestDraftHeader, TestSentCopy and Windows/Web journeys. |
| followBaseSections | `app/(app)/applications/[id]/application-view.tsx` | Retain | applications/{id}/draft-sections | resume_sections | TestStandaloneDraftSections (unsent drafts only) |
| forgetKnownGap | `app/(app)/applications/[id]/application-view.tsx` | Migrate | activity | live_match | TestActivityMatch |
| goBackTo | `app/(app)/applications/[id]/application-view.tsx` | Retain | document-restore | document_history | TestStandaloneDocumentGroup + TestStandaloneFlutterDocumentsHTTPS + TestStandaloneFlutterHTTPS (DOSSIER_GO_DOCUMENT_RESTORE; HistoryPanel and undoLatest version groups; chat fallback tracked separately) |
| leaveOutUnit | `app/(app)/applications/[id]/application-view.tsx` | Retain | documents/{kind}/changes | live_documents_view | TestStandaloneDocumentParts + TestStandaloneDocumentPartsGroups (DOSSIER_GO_DRAFT_PARTS; unsent drafts, including displayed frame defaults; moves one place) |
| listVersions | Trace manually | Migrate | documents/{kind}/versions | live_documents_view | TestDocumentHTTPScopeAndReadOnly |
| loadVersion | Trace manually | Migrate | documents/{kind}/versions/{versionId} | live_documents_view | TestDocumentHTTPScopeAndReadOnly |
| markKnownGap | `app/(app)/applications/[id]/application-view.tsx` | Migrate | activity | live_match | TestActivityMatch |
| markMessageSent | `app/(app)/applications/[id]/message-draft-card.tsx` | Retain | applications/{id}/message-draft | message_draft | message-draft-card.tsx and page.tsx → DOSSIER_GO_MESSAGE_DRAFTS. TestStandaloneMessageDraft, TestStandaloneMessageDraftConcurrent, TestStandaloneFlutterMailHTTPS, TestStandaloneFlutterHTTPS. Local saved messages only; generation and Gmail delivery remain separate. |
| moveUnit | `app/(app)/applications/[id]/application-view.tsx` | Retain | documents/{kind}/changes | live_documents_view | TestStandaloneDocumentParts + TestStandaloneDocumentPartsGroups (DOSSIER_GO_DRAFT_PARTS; unsent drafts, including displayed frame defaults; moves one place) |
| putBackTrimmed | `app/(app)/applications/[id]/application-view.tsx` | Retain | documents/{kind}/changes | live_documents_view | TestStandaloneDocumentParts + TestStandaloneDocumentPartsGroups (DOSSIER_GO_DRAFT_PARTS; unsent drafts, including displayed frame defaults; moves one place) |
| restoreNote | `app/(app)/applications/[id]/notes-tab.tsx` | Migrate | activity | live_activity | TestActivityNoteUndoAndPrep |
| restoreUnit | `app/(app)/applications/[id]/application-view.tsx` | Retain | documents/{kind}/changes | live_documents_view | TestStandaloneUnitGenerationSurvivesCancelledClient + TestGoUnitConcurrentCommitsAllowIndependentUndo (DOSSIER_GO_UNDO_REWRITE; original writable native pairing, version-linked rewrites only) |
| restoreVersion | Trace manually | Retain | documents/{kind}/changes | live_documents_view | TestStandaloneDocumentBoundaries + TestStandaloneDocumentRestoreState + TestDocumentChangeFullStackHTTPS |
| rewriteLetter | `app/(app)/applications/[id]/application-view.tsx` | Retain | documents/{kind}/ai | live_documents_view | TestStandaloneDocumentGenerationSurvivesCancelledClient + TestDocumentAIFullStackHTTPS (single document; check individual rewrite options) |
| saveMessageDraft | `app/(app)/applications/[id]/message-draft-card.tsx` | Retain | applications/{id}/message-draft | message_draft | message-draft-card.tsx and page.tsx → DOSSIER_GO_MESSAGE_DRAFTS. TestStandaloneMessageDraft, TestStandaloneMessageDraftConcurrent, TestStandaloneFlutterMailHTTPS, TestStandaloneFlutterHTTPS. Local saved messages only; generation and Gmail delivery remain separate. |
| saveOffer | `app/(app)/applications/[id]/offer-panel.tsx` | Migrate | activity | live_offer | TestActivityOffer |
| saveUnit | `app/(app)/applications/[id]/application-view.tsx` | Retain | documents/{kind}/changes | live_documents_view | TestStandaloneDocumentBoundaries + TestStandaloneDocumentRestoreState + TestDocumentChangeFullStackHTTPS |
| sendMessage | `app/(app)/applications/[id]/application-view.tsx` | Retain | documents/{kind}/ai | live_documents_view | Native and Web single and targeted Change, Ask (document-chat/questions), posting guidance and confirmed grouped changes to unsent drafts (document-chat/changes). DOSSIER_GO_EMAIL_REFINEMENT, DOSSIER_GO_TARGETED_REFINEMENT, DOSSIER_GO_DOCUMENT_QUESTIONS, DOSSIER_GO_WEB_DOCUMENT_AI, DOSSIER_GO_POSTING_REPLY, DOSSIER_GO_DOCUMENT_SET_REFINEMENT. TestStandaloneEmailRefinement + TestStandaloneTargetedRefinement + TestStandaloneDocumentQuestions + TestStandaloneDocumentSet + TestDocumentSetFences + TestStandaloneFlutterDocumentsHTTPS + TestStandaloneWebDocumentAI + TestStandaloneFlutterWebAIHTTPS + TestStandaloneFlutterHTTPS. Group edits exclude letter frame and recipient. Drain and disable the relevant flag; preserve receipts. |
| setApplicationSections | `app/(app)/applications/[id]/application-view.tsx` | Retain | applications/{id}/draft-sections | resume_sections | Partial: draft-sections and sent-sections (DOSSIER_GO_SENT_SECTIONS) support order, visibility, titles, links and skill display. Retain inherited sent layouts. TestStandaloneDraftSections, TestSentLayout, Windows/Web journeys. |
| setApplicationTheme | `app/(app)/applications/[id]/application-view.tsx` | Retain | applications/{id}/draft-appearance | draft_appearance | TestStandaloneDraftAppearance (unsent drafts only) |
| setFollowThemeLayout | `app/(app)/applications/[id]/application-view.tsx` | Retain | applications/{id}/draft-appearance | draft_appearance | TestStandaloneDraftAppearance (unsent drafts only) |
| setInterviewDate | `app/(app)/applications/[id]/interview-date.tsx`<br>`app/(app)/applications/board.tsx` | Retain | applications/{id}/interview-date | schedule_interview | interview-date.tsx and board.tsx → DOSSIER_GO_INTERVIEW_DATE in application details. TestStandaloneInterviewDate, TestStandaloneInterviewDateRace, TestStandaloneInterviewDatePastRound, TestStandaloneFlutterMailHTTPS, TestStandaloneFlutterHTTPS. Unlinked dates only. Google Calendar sync remains separate. |
| setShowPhoto | `app/(app)/applications/[id]/application-view.tsx` | Retain | applications/{id}/draft-appearance | draft_appearance | TestStandaloneDraftAppearance (unsent drafts only) |
| startCheckingRequirements | `app/(app)/applications/[id]/fit-summary.tsx` | Retain | applications/{id}/requirements-check | live_activity | application-view.tsx → Check again with DOSSIER_GO_REQUIREMENTS. AI scorer only. TestStandaloneRequirements, TestRequirementsFences, TestStandaloneFlutterMailHTTPS, TestStandaloneFlutterWebAIHTTPS. Drain before disabling; retain activity and scoped lookup. |
| startPreparing | `app/(app)/applications/[id]/application-view.tsx` | Retain | applications/{id}/interview-preparation | live_activity | application-view.tsx → DOSSIER_GO_INTERVIEW_PREPARATION. TestStandaloneInterviewPreparation, TestInterviewPreparationFences, TestStandaloneFlutterMailHTTPS, TestStandaloneFlutterWebAIHTTPS. Interview stage only; first round created on success. Drain before disabling; retain original-key recovery. |
| startRegenerating | `app/(app)/applications/[id]/application-view.tsx` | Retain | documents/{kind}/regenerations | live_documents_view | TestStandaloneUnitGenerationSurvivesCancelledClient + TestRegenerationFullStackHTTPSAndStartup |
| startWritingDocument | `app/(app)/applications/[id]/write-missing-document.tsx` | Retain | documents/{kind}/ai | live_documents_view | TestStandaloneDocumentGenerationSurvivesCancelledClient + TestDocumentAIFullStackHTTPS (single document; check individual rewrite options) |
| startWritingEmail | `app/(app)/applications/[id]/application-view.tsx` | Retain | documents/{kind}/ai | live_documents_view | Standalone unsent drafts only. DOSSIER_GO_EMAIL_WRITING with lookup. TestStandaloneEmailWriting + TestEmailWritingFences + TestEmailWritingStartup + TestStandaloneFlutterDocumentsHTTPS + TestStandaloneFlutterWebAIHTTPS. Drain before disabling; retain attempts and receipts. Keep the legacy worker stopped. |
| startWritingMessage | `app/(app)/applications/[id]/application-view.tsx` | Retain | applications/{id}/message-writing | message_draft | application-view.tsx → Saved message with DOSSIER_GO_MESSAGE_WRITING. TestStandaloneMessageWriting, TestMessageWritingFences, TestStandaloneFlutterMessageHTTPS. Manual drafts only; no delivery or automatic follow-up. Drain and preserve original-key status before rollback. |
| stopWritingApplication | `app/(app)/applications/[id]/application-view.tsx` | Retain | — | — | Gap |
| tickPrep | `app/(app)/applications/[id]/interview-panel.tsx` | Migrate | activity | live_activity | TestActivityNoteUndoAndPrep |
| undoEmailRewrite | `app/(app)/applications/[id]/application-view.tsx` | Retain | documents/{kind}/changes | live_documents_view | Original writable pairing or Web session and exact retained versions. DOSSIER_GO_UNDO_EMAIL_REWRITE with email writing and document writes. TestStandaloneEmailWriting + TestStandaloneFlutterDocumentsHTTPS + TestStandaloneFlutterWebAIHTTPS. Disable undo before email writing; preserve history. |
| undoMessage | `app/(app)/applications/[id]/application-view.tsx` | Retain | document-chat | document_chat | TestStandaloneDocumentChat + TestStandaloneDocumentChatPages + TestStandaloneFlutterDocumentsHTTPS + TestStandaloneFlutterHTTPS (DOSSIER_GO_DOCUMENT_CHAT and document writes; saved replies, including replies without earlier versions) |
| updateFromProfile | `app/(app)/applications/[id]/application-view.tsx` | Retain | applications/{id}/draft-profile-sync | resume_sections | Partial: DOSSIER_GO_DRAFT_PROFILE_SYNC or sent-profile-sync with DOSSIER_GO_SENT_PROFILE_SYNC refreshes a résumé with selected manual replacements. Sent sync preserves private facts, address, age settings, summary and references. Individual updates via draft-profile-pull, draft-header and sent-profile-pull. TestDraftSync, TestSentSync, TestSentTransfers and Windows/Web journeys. |
| updateInterview | `app/(app)/applications/[id]/interview-panel.tsx` | Migrate | activity | live_activity | TestActivityJourney |
| updateNote | `app/(app)/applications/[id]/notes-tab.tsx` | Migrate | activity | live_activity | TestActivityJourney |

## [`src/app/(app)/applications/[id]/part-actions.ts`](<../src/app/(app)/applications/[id]/part-actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| addEntryFromProfile | `app/(app)/applications/[id]/application-view.tsx` | Retain | applications/{id}/draft-profile-pull | resume_sections | Update from profile adds one missing built-in entry, custom entry or line with confirmation. DOSSIER_GO_DRAFT_PROFILE_PULL or sent-profile-pull with DOSSIER_GO_SENT_PROFILE_PULL. Sent copies keep hidden sections hidden. TestDraftEntries, TestDraftCustomTransfers and TestSentTransfers. |
| addPartToProfile | `app/(app)/applications/[id]/application-view.tsx` | Retain | applications/{id}/draft-profile-push | resume_sections | Copy to shared profile inserts one private entry, line or whole inline section with explicit consent. DOSSIER_GO_DRAFT_PROFILE_PUSH or sent-profile-push with DOSSIER_GO_SENT_PROFILE_PUSH. TestDraftEntries, TestDraftCustomTransfers and TestSentTransfers. |
| addResumeEntry | `app/(app)/applications/[id]/application-view.tsx` | Retain | applications/{id}/draft-entries | resume_sections | Add a résumé entry (DOSSIER_GO_DRAFT_ENTRIES or sent-entries with DOSSIER_GO_SENT_ENTRIES) or Add item to custom section (draft-custom-items or sent-custom-items with DOSSIER_GO_SENT_CUSTOM_ITEMS). Sent sections keep their visibility. TestDraftEntries, TestDraftCustomItems, TestSentTransfers, TestSentCustom and Windows/Web journeys. |
| addResumeSection | `app/(app)/applications/[id]/application-view.tsx` | Retain | applications/{id}/draft-custom-sections | resume_sections | New section for this draft or New section for this copy (sent-custom-sections). DOSSIER_GO_DRAFT_CUSTOM_SECTIONS or DOSSIER_GO_SENT_CUSTOM_SECTIONS. TestDraftCustomSections, TestSentCustom and Windows/Web journeys. Additional custom items use addResumeEntry. |

## [`src/app/(app)/applications/actions.ts`](<../src/app/(app)/applications/actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| rememberListView | `app/(app)/applications/applications-screen.tsx` | Migrate | web-only opt-in: POST /api/web/v1/applications/view | — | TestWebApplicationPreferences |
| reorderBoard | `app/(app)/applications/applications-screen.tsx` | Migrate | web-only opt-in: POST /api/web/v1/applications/order | — | TestWebApplicationPreferences |

## [`src/app/(app)/jobs/actions.ts`](<../src/app/(app)/jobs/actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| acceptArbeitsagenturNote | `app/(app)/jobs/jobs-screen.tsx` | Migrate | workspace | workspace_preferences | TestWorkspacePreferencesAgentAndStartups |
| addPositionByHand | `app/(app)/jobs/add-position.tsx` | Migrate | workspace | workspace_postings | TestWorkspaceRecords (stored results; explicit filtered IDs) |
| dismissFoundPosting | `app/(app)/jobs/posting-results.tsx` | Migrate | workspace | workspace_postings | TestWorkspaceRecords (stored results; explicit filtered IDs) |
| loadFullText | `app/(app)/jobs/posting-results.tsx` | Retain | — | — | Gap |
| loadLibraryPage | `app/(app)/jobs/posting-results.tsx` | Migrate | workspace | workspace_postings | TestWorkspaceRecords (bounded library, selected and best coverage) |
| markAllPostingsSeen | `app/(app)/jobs/jobs-screen.tsx` | Migrate | workspace | workspace_postings | TestWorkspaceRecords (stored results; explicit filtered IDs) |
| markPostingsSeen | `app/(app)/jobs/posting-results.tsx` | Migrate | workspace | workspace_postings | TestWorkspaceRecords (stored results; explicit filtered IDs) |
| moveBackPostings | `app/(app)/jobs/posting-results.tsx` | Migrate | workspace | workspace_postings | TestWorkspaceRecords (stored results; explicit filtered IDs) |
| removeAllArchived | `app/(app)/jobs/posting-results.tsx` | Migrate | workspace | workspace_postings | TestWorkspaceRecords (stored results; explicit filtered IDs) |
| removeArchivedPostings | `app/(app)/jobs/posting-results.tsx` | Migrate | workspace | workspace_postings | TestWorkspaceRecords (stored results; explicit filtered IDs) |
| removeJobSearch | `app/(app)/jobs/jobs-screen.tsx` | Migrate | workspace | workspace_postings | TestWorkspaceRecords (stored results; explicit filtered IDs) |
| restorePosting | `app/(app)/jobs/posting-results.tsx` | Migrate | workspace | workspace_postings | TestWorkspaceRecords (stored results; explicit filtered IDs) |
| retryPortalSearch | `app/(app)/jobs/jobs-screen.tsx` | Retain | — | — | Gap |
| runJobSearch | `app/(app)/jobs/jobs-screen.tsx` | Retain | positions/search | portal_search | TestStandalonePortalCompletesAndReplaysAfterCancellation (FREEHIRE only) |
| saveDismissReason | `app/(app)/jobs/posting-results.tsx` | Migrate | workspace | workspace_postings | TestWorkspaceRecords (stored results; explicit filtered IDs) |
| savePostingForLater | `app/(app)/jobs/posting-results.tsx` | Migrate | positions/{id}/save | live_positions | TestPositionsJourney |
| showMorePostings | `app/(app)/jobs/jobs-screen.tsx` | Retain | positions/search | portal_search | TestStandalonePortalCompletesAndReplaysAfterCancellation (FREEHIRE continuation only) |
| splitSameJob | `app/(app)/jobs/posting-results.tsx` | Migrate | workspace | workspace_postings | TestWorkspaceRecords (stored results; explicit filtered IDs) |
| startApplicationFrom | `app/(app)/jobs/use-start-application.ts` | Migrate | applications | live_positions | TestPositionsJourney |
| startScoringPosting | `app/(app)/jobs/posting-results.tsx` | Retain | positions/{id}/score | live_screen | TestStandaloneMobileScoreSurvivesClientDisconnect (native device) |
| unsavePosting | `app/(app)/jobs/posting-results.tsx` | Migrate | positions/{id}/unsave | live_positions | TestUnsavePosition |

## [`src/app/(app)/jump/actions.ts`](<../src/app/(app)/jump/actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| jumpSearch | `app/(app)/jump/jump-to.tsx` | Migrate | workspace | workspace | TestWorkspaceRecords (profile-scoped) |

## [`src/app/(app)/new/actions.ts`](<../src/app/(app)/new/actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| addGapSkill | `app/(app)/new/new-application.tsx` | Migrate | workspace | workspace_preferences | TestWorkspaceRecords |
| fetchPostingText | `app/(app)/new/new-application.tsx` | Retain | — | — | Gap |
| handOffToClaude | `app/(app)/new/new-application.tsx` | Retain | — | — | Gap |
| savePostingForLater | `app/(app)/new/new-application.tsx` | Migrate | workspace | workspace_postings | TestWorkspaceRecords (pasted text; AI reading stays in Next.js) |
| startReadingPosting | `app/(app)/new/new-application.tsx` | Retain | — | — | Gap |
| startScoringPosting | `app/(app)/new/new-application.tsx` | Retain | — | — | Gap |
| startWritingApplication | `app/(app)/new/new-application.tsx` | Retain | — | — | Gap |
| trackApplication | `app/(app)/new/track-it.tsx` | Migrate | applications | workspace_tracking | TestWorkspaceTracking |

## [`src/app/(app)/profile/actions.ts`](<../src/app/(app)/profile/actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| addAskedSkill | `app/(app)/profile/asked-for.tsx` | Migrate | profile/asked-skills | asked_skills | TestProfileAskedSkills |
| addLanguage | `app/(app)/profile/skills-section.tsx` | Migrate | profile/languages | profile_languages | TestProfileLanguages |
| addSkill | `app/(app)/profile/skills-section.tsx` | Migrate | profile/skills | profile_skills | TestProfileSkills |
| applyProfileImport | `app/(app)/profile/import/profile-import.tsx` | Retain | — | — | Gap |
| attachNewProjectSkill | `app/(app)/profile/projects-section.tsx` | Migrate | profile/projects | profile_entries | TestProfileEntries |
| attachNewSkill | `app/(app)/profile/experience-section.tsx` | Migrate | profile/experience/manage | profile_experience | TestExperienceManagement |
| createCertification | `app/(app)/profile/certifications-section.tsx` | Migrate | profile/certifications | profile_entries | TestResumeEntries |
| createCustomItem | `app/(app)/profile/custom-section.tsx` | Migrate | profile/custom-sections | custom_sections | TestCustomSections |
| createCustomSection | `app/(app)/profile/add-section-form.tsx` | Migrate | profile/custom-sections | custom_sections | TestCustomSections |
| createEducation | `app/(app)/profile/education-section.tsx` | Migrate | profile/education | profile_entries | TestProfileEntries |
| createExperience | `app/(app)/profile/experience-section.tsx` | Migrate | profile/experience/manage | profile_experience | TestExperienceManagement |
| createProject | `app/(app)/profile/projects-section.tsx` | Migrate | profile/projects | profile_entries | TestProfileEntries |
| createPublication | `app/(app)/profile/publications-section.tsx` | Migrate | profile/publications | profile_entries | TestResumeEntries |
| createReference | `app/(app)/profile/references-section.tsx` | Migrate | profile/references | profile_entries | TestProfileReferences |
| deleteCustomSection | `app/(app)/profile/custom-section.tsx` | Migrate | profile/custom-sections | custom_sections | TestCustomSections |
| discardProfileImport | `app/(app)/profile/import/profile-import.tsx` | Retain | — | — | Gap |
| hideAskedSkill | `app/(app)/profile/asked-for.tsx` | Migrate | profile/asked-skills | asked_skills | TestProfileAskedSkills |
| notHereAskedSkill | `app/(app)/profile/asked-for.tsx` | Migrate | profile/asked-skills | asked_skills | TestProfileAskedSkills |
| removeCertification | `app/(app)/profile/certifications-section.tsx` | Migrate | profile/certifications | profile_entries | TestResumeEntries |
| removeCustomItem | `app/(app)/profile/custom-section.tsx` | Migrate | profile/custom-sections | custom_sections | TestCustomSections |
| removeEducation | `app/(app)/profile/education-section.tsx` | Migrate | profile/education | profile_entries | TestProfileEntries |
| removeExperience | `app/(app)/profile/experience-section.tsx` | Migrate | profile/experience/manage | profile_experience | TestExperienceManagement |
| removeLanguage | `app/(app)/profile/skills-section.tsx` | Migrate | profile/languages | profile_languages | TestProfileLanguages |
| removePhoto | `app/(app)/profile/photo-field.tsx` | Migrate | profile/photo | profile_photo | TestProfilePhoto |
| removeProject | `app/(app)/profile/projects-section.tsx` | Migrate | profile/projects | profile_entries | TestProfileEntries |
| removePublication | `app/(app)/profile/publications-section.tsx` | Migrate | profile/publications | profile_entries | TestResumeEntries |
| removeReference | `app/(app)/profile/references-section.tsx` | Migrate | profile/references | profile_entries | TestProfileReferences |
| removeSkill | `app/(app)/profile/skills-section.tsx` | Migrate | profile/skills | profile_skills | TestProfileSkills |
| renameSkillGroup | `app/(app)/profile/skills-section.tsx` | Migrate | profile/skills | profile_skills | TestProfileSkillGroupRename |
| reorderCertifications | `app/(app)/profile/certifications-section.tsx` | Migrate | profile/certifications | profile_entries | TestResumeEntries |
| reorderCustomItems | `app/(app)/profile/custom-section.tsx` | Migrate | profile/custom-sections | custom_sections | TestCustomSections |
| reorderEntries | `app/(app)/profile/education-section.tsx`<br>`app/(app)/profile/experience-section.tsx`<br>`app/(app)/profile/projects-section.tsx` | Migrate | profile/entry-order | entry_order_dialog | TestProfileEntryOrder |
| reorderPublications | `app/(app)/profile/publications-section.tsx` | Migrate | profile/publications | profile_entries | TestResumeEntries |
| reorderSkills | `app/(app)/profile/skills-section.tsx` | Migrate | profile/skills/order | skill_order | TestProfileSkillOrder |
| restoreCertification | `app/(app)/profile/certifications-section.tsx` | Migrate | profile/certifications | profile_entries | TestResumeEntries |
| restoreCustomItem | `app/(app)/profile/custom-section.tsx` | Migrate | profile/custom-sections | custom_sections | TestCustomSections |
| restoreCustomSection | `app/(app)/profile/custom-section.tsx` | Migrate | profile/custom-sections | custom_sections | TestCustomSections |
| restoreEducation | `app/(app)/profile/education-section.tsx` | Migrate | profile/education | profile_entries | TestProfileEntries |
| restoreExperience | `app/(app)/profile/experience-section.tsx` | Migrate | profile/experience/manage | profile_experience | TestExperienceManagement |
| restoreProject | `app/(app)/profile/projects-section.tsx` | Migrate | profile/projects | profile_entries | TestProfileEntries |
| restorePublication | `app/(app)/profile/publications-section.tsx` | Migrate | profile/publications | profile_entries | TestResumeEntries |
| restoreReference | `app/(app)/profile/references-section.tsx` | Migrate | profile/references | profile_entries | TestProfileReferences |
| saveBasics | `app/(app)/profile/basics-section.tsx`<br>`app/(app)/profile/summary-section.tsx` | Migrate | profile/basics | profile_basics | TestProfileBasics |
| saveCertification | `app/(app)/profile/certifications-section.tsx` | Migrate | profile/certifications | profile_entries | TestResumeEntries |
| saveCustomItem | `app/(app)/profile/custom-section.tsx` | Migrate | profile/custom-sections | custom_sections | TestCustomSections |
| saveCustomSection | `app/(app)/profile/custom-section.tsx` | Migrate | profile/custom-sections | custom_sections | TestCustomSections + TestStandaloneCustomFormatAtomic (confirmed profile/custom-section-format in standalone) |
| saveEducation | `app/(app)/profile/education-section.tsx` | Migrate | profile/education | profile_entries | TestProfileEntries |
| saveExperience | `app/(app)/profile/experience-section.tsx` | Migrate | profile/experience | profile_experience | TestProfileExperience |
| savePhoto | `app/(app)/profile/photo-field.tsx` | Migrate | profile/photo | profile_photo | TestProfilePhoto |
| saveProject | `app/(app)/profile/projects-section.tsx` | Migrate | profile/projects | profile_entries | TestProfileEntries |
| savePublication | `app/(app)/profile/publications-section.tsx` | Migrate | profile/publications | profile_entries | TestResumeEntries |
| saveReference | `app/(app)/profile/references-section.tsx` | Migrate | profile/references | profile_entries | TestProfileReferences |
| setExperienceSkill | `app/(app)/profile/experience-section.tsx` | Migrate | profile/experience/manage | profile_experience | TestExperienceManagement |
| setLanguageLevel | `app/(app)/profile/skills-section.tsx` | Migrate | profile/languages | profile_languages | TestProfileLanguages |
| setPhotoOnResumes | `app/(app)/profile/photo-field.tsx` | Migrate | profile/photo | profile_photo | TestProfilePhoto |
| setProjectSkill | `app/(app)/profile/projects-section.tsx` | Migrate | profile/projects | profile_entries | TestProfileEntries |
| setRoleVolunteering | `app/(app)/profile/experience-section.tsx` | Migrate | profile/experience/manage | profile_experience | TestExperienceManagement |
| setSkillGroup | `app/(app)/profile/skills-section.tsx` | Migrate | profile/skills | profile_skills | TestProfileSkills |
| setSkillOrder | `app/(app)/profile/skills-section.tsx` | Migrate | profile/skills/order | skill_order | TestProfileSkillOrder |
| sortEntriesByDate | `app/(app)/profile/education-section.tsx`<br>`app/(app)/profile/experience-section.tsx`<br>`app/(app)/profile/projects-section.tsx` | Migrate | profile/entry-order | entry_order_dialog | TestProfileEntryOrder |

## [`src/app/(app)/profile/profiles-actions.ts`](<../src/app/(app)/profile/profiles-actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| deleteProfileAction | `app/(app)/profile/profile-switcher.tsx` | Migrate | profiles/manage | profile_management | TestProfileManagement + TestConcurrentProfileRemoval |
| guessProfileLevels | `app/(app)/profile/levels-field.tsx` | Retain | — | — | Gap |
| newProfile | `app/(app)/profile/profile-switcher.tsx` | Migrate | profiles/manage | profile_management | TestProfileManagement + TestProfileCopy + TestStandaloneProfileTranslationSurvivesClientDisconnect (native translation; file imports still use Next.js) |
| renameProfileAction | `app/(app)/profile/profile-switcher.tsx` | Migrate | profiles/manage | profile_management | TestProfileManagement + TestConcurrentProfileRemoval |
| sawProfileWorkplace | `app/(app)/profile/workplace-field.tsx` | Migrate | profile/target | profile_target | TestProfileTarget |
| setProfileLevels | `app/(app)/profile/levels-field.tsx` | Migrate | profile/target | profile_target | TestProfileTarget |
| setProfileWorkplace | `app/(app)/profile/workplace-field.tsx` | Migrate | profile/target | profile_target | TestProfileTarget |

## [`src/app/(app)/resume/actions.ts`](<../src/app/(app)/resume/actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| deleteTheme | `app/(app)/resume/resume-workspace.tsx` | Retain | profile/themes | theme_library | TestStandaloneThemeLibrary (shared edits require confirmation) |
| duplicateTheme | `app/(app)/resume/resume-workspace.tsx` | Retain | profile/themes | theme_library | TestStandaloneThemeLibrary (shared edits require confirmation) |
| importTheme | `app/(app)/resume/resume-workspace.tsx` | Retain | profile/themes | theme_library | TestStandaloneThemeLibrary (shared edits require confirmation) |
| saveResumeSections | `app/(app)/profile/profile-editor.tsx`<br>`app/(app)/resume/resume-workspace.tsx` | Retain | profile/resume-sections | resume_sections | TestStandaloneResumeSections (one change at a time) |
| saveTheme | `app/(app)/resume/resume-workspace.tsx` | Retain | profile/themes | theme_library | TestStandaloneThemeLibrary (shared edits require confirmation) |
| setBaseResumeLanguage | `app/(app)/resume/resume-workspace.tsx` | Retain | profile/resume-settings | resume_settings | TestStandaloneResumeSettings |
| setBaseTheme | `app/(app)/resume/resume-workspace.tsx` | Retain | profile/resume-settings | resume_settings | TestStandaloneResumeSettings |
| setFitBaseResume | `app/(app)/resume/resume-workspace.tsx` | Retain | profile/resume-settings | resume_settings | TestStandaloneResumeSettings |
| setTailoringCaps | `app/(app)/resume/resume-workspace.tsx` | Retain | profile/resume-settings | resume_settings | TestStandaloneResumeSettings |

## [`src/app/(app)/settings/actions.ts`](<../src/app/(app)/settings/actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| addConnectorRedirect | `app/(app)/settings/connector-section.tsx` | Retain | — | — | Gap |
| addDocumentLanguage | `app/(app)/settings/documents-section.tsx` | Retain | POST /api/browser/v1/writing-settings | writing_settings | TestWritingSettings: confirmed, browser-only defaults across profiles. Adding a language selects it. Saving thinking invalidates the previous connection test. |
| browsePortals | `app/(app)/settings/browse-portals.tsx` | Retain | — | — | Gap |
| checkUpdates | `app/(app)/settings/about-section.tsx` | Retain | — | — | Gap |
| deleteEverything | `app/(app)/settings/data-section.tsx` | Retain | — | — | Gap |
| disconnectApps | `app/(app)/settings/connector-section.tsx` | Retain | — | — | Gap |
| installFromCatalog | `app/(app)/settings/browse-portals.tsx`<br>`app/(setup)/welcome/jobs-step.tsx` | Retain | — | — | Gap |
| installPortalConfig | `app/(app)/settings/add-portal.tsx` | Retain | — | — | Gap |
| keepWithdrawnPortal | `app/(app)/settings/job-search-section.tsx` | Retain | — | — | Gap |
| listAiModels | `app/(app)/settings/ai-provider-section.tsx` | Retain | — | — | Gap |
| listScoringAiModels | `app/(app)/settings/ai-provider-section.tsx` | Retain | — | — | Gap |
| makePersonalToken | `app/(app)/settings/personal-tokens.tsx` | Retain | — | — | Gap |
| previewPortal | `app/(app)/settings/add-portal.tsx` | Retain | — | — | Gap |
| removeConnectorRedirect | `app/(app)/settings/connector-section.tsx` | Retain | — | — | Gap |
| removePortal | `app/(app)/settings/job-search-section.tsx` | Retain | — | — | Gap |
| restoreGuidanceText | `app/(app)/settings/prompts-section.tsx` | Retain | POST /api/browser/v1/writing-guidance | writing_guidance | TestWritingGuidance and TestGuidancePromptIsolation: browser-only edits and restoration for 18 versioned texts. Retain legacy daily note and inbox reply generation and full fixed-rule display. |
| revokeToken | `app/(app)/settings/personal-tokens.tsx` | Retain | DELETE /api/browser/v1/tokens/{id} | connected_apps | TestStandaloneWeb: same-origin browser only. Revoke a single credential and refresh the list separately. Token creation and disconnect-all remain open. |
| saveAiProvider | `app/(app)/settings/ai-provider-section.tsx`<br>`app/(setup)/welcome/ai-step.tsx` | Retain | — | — | Gap |
| saveAiThinking | `app/(app)/settings/ai-provider-section.tsx` | Retain | POST /api/browser/v1/writing-settings | writing_settings | TestWritingSettings: confirmed, browser-only defaults across profiles. Adding a language selects it. Saving thinking invalidates the previous connection test. |
| saveAiTimeout | `app/(app)/settings/ai-provider-section.tsx` | Retain | POST /api/browser/v1/writing-settings | writing_settings | TestWritingSettings: confirmed, browser-only defaults across profiles. Adding a language selects it. Saving thinking invalidates the previous connection test. |
| saveApiKey | `app/(app)/settings/ai-provider-section.tsx` | Retain | — | — | Gap |
| saveExcludedEmployers | `app/(app)/settings/job-search-section.tsx` | Migrate | workspace | workspace_preferences | TestWorkspacePreferencesAgentAndStartups |
| saveGuidanceText | `app/(app)/settings/prompts-section.tsx` | Retain | POST /api/browser/v1/writing-guidance | writing_guidance | TestWritingGuidance and TestGuidancePromptIsolation: browser-only edits and restoration for 18 versioned texts. Retain legacy daily note and inbox reply generation and full fixed-rule display. |
| saveOpenRouterScoringModel | `app/(app)/settings/scoring-section.tsx`<br>`app/(setup)/welcome/scoring-step.tsx` | Retain | — | — | Gap |
| savePortalField | `app/(app)/settings/job-search-section.tsx`<br>`app/(setup)/welcome/jobs-step.tsx` | Retain | — | — | Gap |
| savePortalKey | `app/(app)/settings/job-search-section.tsx`<br>`app/(setup)/welcome/jobs-step.tsx` | Retain | — | — | Gap |
| saveScorer | `app/(app)/settings/scoring-section.tsx`<br>`app/(setup)/welcome/scoring-step.tsx` | Retain | — | — | Gap |
| saveScoringAiProvider | `app/(app)/settings/ai-provider-section.tsx` | Retain | — | — | Gap |
| saveScoringApiKey | `app/(app)/settings/ai-provider-section.tsx` | Retain | — | — | Gap |
| saveScoringKey | `app/(app)/settings/scoring-section.tsx`<br>`app/(setup)/welcome/scoring-step.tsx` | Retain | — | — | Gap |
| setConnector | `app/(app)/settings/connector-section.tsx` | Retain | — | — | Gap |
| setPortalOn | `app/(app)/settings/job-search-section.tsx`<br>`app/(setup)/welcome/jobs-step.tsx` | Retain | — | — | Gap |
| startZippingPdfs | `app/(app)/settings/data-section.tsx` | Retain | profile/documents.zip | live_screen | TestStandalonePDFArchive (bounded synchronous profile export) |
| testAiConnection | `app/(app)/settings/ai-provider-section.tsx` | Retain | — | — | Gap |
| testPortal | `app/(app)/settings/job-search-section.tsx`<br>`app/(setup)/welcome/jobs-step.tsx` | Retain | — | — | Gap |
| testScoringAiConnection | `app/(app)/settings/ai-provider-section.tsx` | Retain | — | — | Gap |
| testScoringModel | `app/(app)/settings/scoring-section.tsx`<br>`app/(setup)/welcome/scoring-step.tsx` | Retain | — | — | Gap |
| updatePortal | `app/(app)/settings/job-search-section.tsx` | Retain | — | — | Gap |
| updateSettings | `app/(app)/settings/about-section.tsx`<br>`app/(app)/settings/ai-behaviour.tsx`<br>`app/(app)/settings/data-section.tsx`<br>`app/(app)/settings/documents-section.tsx`<br>`app/(app)/settings/job-search-section.tsx` | Retain | POST /api/browser/v1/writing-settings | writing_settings | Partial: TestWritingSettings covers creativity, strict mode, language, paper, date format, references and entry skills. Retain other preferences and callers. |

## [`src/app/(app)/settings/notifications-actions.ts`](<../src/app/(app)/settings/notifications-actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| copyWebhookSecret | `app/(app)/settings/notifications-section.tsx` | Retain | POST /api/browser/v1/webhook-key | notification_preferences | TestWebhookKey: confirmed browser-only read of one revision-bound webhook secret. Clipboard requires a separate user action. |
| deleteNotificationChannel | `app/(app)/settings/notifications-section.tsx` | Retain | POST /api/browser/v1/notification-channels | notification_channels | TestNotificationChannels and TestChannelDeliveryFence: browser-only creation, replacement, rename and confirmed cascade deletion. Active deliveries block replacement and deletion. HTTPS required for new URL destinations. |
| regenerateNotificationSecret | `app/(app)/settings/notifications-section.tsx` | Retain | POST /api/browser/v1/webhook-key/rotate | notification_preferences | TestWebhookKey and TestWebhookEnvelope: exact rotation retries return no key. Copy separately after reload. Stop delivery before rotating. |
| resumeNotificationChannel | `app/(app)/settings/notifications-section.tsx` | Retain | POST /api/browser/v1/notification-preferences | notification_preferences | TestNotificationPreferences, TestDailyReminders and TestAutomaticNotificationWorker: browser-only preferences and paused channel reset. Daily interview and follow-up reminders and queued delivery have separate switches. Other event producers remain legacy. |
| saveNotificationChannel | `app/(app)/settings/notifications-section.tsx` | Retain | POST /api/browser/v1/notification-channels | notification_channels | TestNotificationChannels and TestChannelDeliveryFence: browser-only creation, replacement, rename and confirmed cascade deletion. Active deliveries block replacement and deletion. HTTPS required for new URL destinations. |
| setNotificationEvent | `app/(app)/settings/notifications-section.tsx` | Retain | POST /api/browser/v1/notification-preferences | notification_preferences | TestNotificationPreferences, TestDailyReminders and TestAutomaticNotificationWorker: browser-only preferences and paused channel reset. Daily interview and follow-up reminders and queued delivery have separate switches. Other event producers remain legacy. |
| setNotificationOnlyNew | `app/(app)/settings/notifications-section.tsx` | Retain | POST /api/browser/v1/notification-preferences | notification_preferences | TestNotificationPreferences, TestDailyReminders and TestAutomaticNotificationWorker: browser-only preferences and paused channel reset. Daily interview and follow-up reminders and queued delivery have separate switches. Other event producers remain legacy. |
| testNotificationChannel | `app/(app)/settings/notifications-section.tsx` | Retain | POST /api/browser/v1/notification-test | notification_channels | TestNotificationTestSend: confirmed, allowlisted TLS sample only. Exact replay cannot resend. Unknown outcomes need manual review. Queued delivery is independently gated. |

## [`src/app/(app)/startups/actions.ts`](<../src/app/(app)/startups/actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| lookUpStartupAddresses | `app/(app)/startups/startups-screen.tsx` | Retain | — | — | Gap |
| refreshStartupsNow | `app/(app)/startups/startups-screen.tsx` | Retain | — | — | Gap |
| removeStartupForGood | `app/(app)/startups/startups-screen.tsx` | Migrate | workspace | workspace_records | TestWorkspacePreferencesAgentAndStartups |
| saveStartupNotes | `app/(app)/startups/startups-screen.tsx` | Migrate | workspace | workspace_records | TestWorkspacePreferencesAgentAndStartups |
| setStartupStatus | `app/(app)/startups/startups-screen.tsx` | Migrate | workspace | workspace_records | TestWorkspacePreferencesAgentAndStartups |
| startScoringStartup | `app/(app)/startups/startups-screen.tsx` | Retain | — | — | Gap |

## [`src/app/(setup)/welcome/actions.ts`](<../src/app/(setup)/welcome/actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| connectAi | `app/(setup)/welcome/ai-step.tsx` | Retain | — | — | Gap |
| findLocalAi | `app/(setup)/welcome/ai-step.tsx` | Retain | — | — | Gap |
| saveSetupGuide | `app/(setup)/welcome/setup-frame.tsx` | Retain | — | — | Gap |

## [`src/app/api/desktop/browser-link/route.ts`](<../src/app/api/desktop/browser-link/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| POST | Desktop client | Retain | — | — | Gap |

## [`src/app/api/desktop/browser-sign-in/route.ts`](<../src/app/api/desktop/browser-sign-in/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| GET | Desktop client | Retain | — | — | Gap |

## [`src/app/api/desktop/sign-in/route.ts`](<../src/app/api/desktop/sign-in/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| GET | Desktop client | Retain | — | — | Gap |

## [`src/app/api/downloads/[id]/route.ts`](<../src/app/api/downloads/[id]/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| GET | Web download | Retain | profile/documents.zip | live_screen | TestStandalonePDFArchive + TestStandaloneWeb: Settings downloads a bounded archive for one profile directly. Legacy one-use job URLs still need the old handler. |

## [`src/app/api/export/route.ts`](<../src/app/api/export/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| GET | Backup export | Retain | — | — | Gap |

## [`src/app/api/google/callback/route.ts`](<../src/app/api/google/callback/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| GET | Google authorization | Retain | — | — | Gap |

## [`src/app/api/google/connect/route.ts`](<../src/app/api/google/connect/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| GET | Google authorization | Retain | — | — | Gap |

## [`src/app/api/health/route.ts`](<../src/app/api/health/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| GET | Service probe | Retain | GET /api/health | — | TestStandaloneHealthProjection + TestTransportAndSecurityHeaders: public 200/503 projection with a three-second database deadline. |

## [`src/app/api/import/route.ts`](<../src/app/api/import/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| POST | Backup restore | Retain | — | — | Gap |

## [`src/app/api/internal/mobile/v1/agent-review/route.ts`](<../src/app/api/internal/mobile/v1/agent-review/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| POST | Go signed RPC | Retain | agent-drafts/{id} | agent_review | TestApplicationReadFullStackHTTPS |

## [`src/app/api/internal/mobile/v1/application-read/route.ts`](<../src/app/api/internal/mobile/v1/application-read/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| POST | Go signed RPC | Retain | documents/{kind}/pdf | pdf_proof | TestApplicationReadFullStackHTTPS |

## [`src/app/api/internal/mobile/v1/document-ai/route.ts`](<../src/app/api/internal/mobile/v1/document-ai/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| POST | Go signed RPC | Retain | documents/{kind}/ai | live_documents_view | TestDocumentAIFullStackHTTPS; optional GET receipt recovery with DOSSIER_GO_DOCUMENT_AI_LOOKUP (TestStandaloneDocumentAIReceipt, TestStandaloneFlutterDocumentsHTTPS). |

## [`src/app/api/internal/mobile/v1/document-change/route.ts`](<../src/app/api/internal/mobile/v1/document-change/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| POST | Go signed RPC | Retain | documents/{kind}/changes | live_documents_view | TestDocumentChangeFullStackHTTPS |

## [`src/app/api/internal/mobile/v1/interview/route.ts`](<../src/app/api/internal/mobile/v1/interview/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| POST | Go signed RPC | Retain | calendar/change | schedule_interview | Bridge required: TestInterviewReviewAndConfirmation covers Calendar changes. |

## [`src/app/api/internal/mobile/v1/position-search/route.ts`](<../src/app/api/internal/mobile/v1/position-search/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| POST | Go signed RPC | Retain | positions/search | portal_search | TestApplicationReadFullStackHTTPS |

## [`src/app/api/internal/mobile/v1/reply-draft/route.ts`](<../src/app/api/internal/mobile/v1/reply-draft/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| POST | Go signed RPC | Retain | gmail/draft | reply_editor | TestStandaloneReplyDraft + TestStandaloneReplyRace: standalone local draft replacement. |

## [`src/app/api/internal/mobile/v1/reply/route.ts`](<../src/app/api/internal/mobile/v1/reply/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| POST | Go signed RPC | Retain | gmail/reply | reply_editor | Bridge required: TestGmailReply covers the signed RPC. TestStandaloneMailStatus covers native receipt recovery. |

## [`src/app/api/internal/mobile/v1/unit-regeneration/route.ts`](<../src/app/api/internal/mobile/v1/unit-regeneration/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| POST | Go signed RPC | Retain | documents/{kind}/regenerations | live_documents_view | TestRegenerationFullStackHTTPSAndStartup |

## [`src/app/api/jobs/[id]/events/route.ts`](<../src/app/api/jobs/[id]/events/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| GET | Web job viewer | Retain | — | — | Gap |

## [`src/app/api/jobs/[id]/route.ts`](<../src/app/api/jobs/[id]/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| GET | Web job viewer | Retain | — | — | Gap |

## [`src/app/api/mcp/route.ts`](<../src/app/api/mcp/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| DELETE | MCP client | Retain | — | — | Gap |
| GET | MCP client | Retain | — | — | Gap |
| POST | MCP client | Retain | — | — | Gap |

## [`src/app/api/mobile/v1/[...path]/route.ts`](<../src/app/api/mobile/v1/[...path]/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| DELETE | Paired app / approval page | Retain | session | live_screen | TestApplicationReadFullStackHTTPS |
| GET | Paired app / approval page | Retain | applications | live_screen | TestApplicationReadFullStackHTTPS |
| PATCH | Paired app / approval page | Retain | applications/{id}/status | live_screen | TestApplicationReadFullStackHTTPS |
| POST | Paired app / approval page | Retain | applications | live_screen | TestApplicationReadFullStackHTTPS |

## [`src/app/api/oauth/metadata/route.ts`](<../src/app/api/oauth/metadata/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| GET | OAuth client | Retain | — | — | Gap |

## [`src/app/api/oauth/protected-resource/route.ts`](<../src/app/api/oauth/protected-resource/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| GET | OAuth client | Retain | — | — | Gap |

## [`src/app/api/oauth/register/route.ts`](<../src/app/api/oauth/register/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| POST | OAuth client | Retain | — | — | Gap |

## [`src/app/api/oauth/token/route.ts`](<../src/app/api/oauth/token/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| POST | OAuth client | Retain | — | — | Gap |

## [`src/app/api/pdf/[id]/route.ts`](<../src/app/api/pdf/[id]/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| GET | Web print/export | Retain | documents/{kind}/pdf | pdf_proof | TestApplicationReadFullStackHTTPS |

## [`src/app/api/pdf/route.ts`](<../src/app/api/pdf/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| GET | Web print/export | Retain | documents/{kind}/pdf | live_documents_view | TestStandalonePDFEndpoint + TestStandaloneBasePDF: application and email attachment links use authenticated bytes. Base résumé uses profile/resume.pdf with explicit profile. |
| POST | Web print/export | Retain | documents/{kind}/pdf | live_documents_view | TestStandaloneFlutterHTTPS: DownloadPdfButton requests a temporary link; Flutter downloads bytes directly via GET. Keep the legacy URL handler for old clients. |

## [`src/app/api/profile/import/route.ts`](<../src/app/api/profile/import/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| POST | Profile import | Retain | — | — | Gap |

## [`src/app/api/session/route.ts`](<../src/app/api/session/route.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| GET | Web session client | Retain | GET /api/session | — | TestStandaloneBrowserSessionProbe: desktop-browser-wait.tsx checks response.ok. Requires an active Go browser session. Passwordless desktop handoff remains open. |

## [`src/app/login/actions.ts`](<../src/app/login/actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| signIn | `app/login/login-form.tsx` | Retain | POST /login | — | TestStandalonePairing + TestStandaloneBoundaries + TestStandaloneLoginReservations: Go HTML form, persistent and known-browser cookies and database throttling. Redirect to the dashboard or pairing; legacy next paths and welcome toast differ. |
| signInWithForm | `app/login/login-form.tsx` | Retain | POST /login | — | TestStandalonePairing + TestStandaloneBoundaries + TestStandaloneLoginReservations: Go HTML form, persistent and known-browser cookies and database throttling. Redirect to the dashboard or pairing; legacy next paths and welcome toast differ. |

## [`src/app/oauth/authorize/actions.ts`](<../src/app/oauth/authorize/actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| answerConnector | `app/oauth/authorize/consent.tsx` | Retain | — | — | Gap |

## [`src/lib/announcements/actions.ts`](<../src/lib/announcements/actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| dismissAnnouncement | `app/(app)/announcement-notice.tsx` | Retain | — | — | Gap |

## [`src/lib/application-actions.ts`](<../src/lib/application-actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| deleteApplication | `components/application-lifecycle.tsx` | Migrate | workspace | workspace_records | TestWorkspaceRecords (busy deletes refused) |
| setArchived | `components/application-lifecycle.tsx` | Migrate | workspace | workspace_records | TestWorkspaceRecords (busy deletes refused) |

## [`src/lib/auth/actions.ts`](<../src/lib/auth/actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| signOut | `app/(app)/sidebar.tsx` | Retain | POST /logout | live_screen | TestStandalonePairing + TestStandaloneWeb: the form redirects to /login. Flutter uses DELETE /api/mobile/v1/session. Other browser sessions and paired devices remain active. |

## [`src/lib/fact-actions.ts`](<../src/lib/fact-actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| createFact | `components/fact-list.tsx` | Migrate | workspace | workspace_facts | TestWorkspaceFactsAndUndo |
| removeFact | `components/fact-list.tsx` | Migrate | workspace | workspace_facts | TestWorkspaceFactsAndUndo |
| restoreFact | `components/fact-list.tsx` | Migrate | workspace | workspace_facts | TestWorkspaceFactsAndUndo |
| saveFact | `components/fact-list.tsx` | Migrate | workspace | workspace_facts | TestWorkspaceFactsAndUndo |

## [`src/lib/google/actions.ts`](<../src/lib/google/actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| applySuggestedStatus | `components/email/conversation.tsx` | Retain | — | — | Gap |
| checkInbox | `app/(app)/inbox/inbox-screen.tsx`<br>`app/(app)/settings/google-section.tsx` | Retain | — | — | Gap |
| confirmInterview | `components/email/conversation.tsx` | Retain | calendar/schedule | schedule_interview | Bridge required: TestInterviewReviewAndConfirmation. Local interview dates have no Calendar effect. |
| disconnectGoogleAccount | `app/(app)/settings/google-section.tsx` | Retain | — | — | Gap |
| dismissEmail | `app/(app)/inbox/inbox-screen.tsx` | Migrate | inbox/messages | saved_mail | TestApplicationReadFullStackHTTPS |
| linkEmail | `app/(app)/inbox/inbox-screen.tsx`<br>`components/email/conversation.tsx` | Migrate | inbox/messages | saved_mail | TestApplicationReadFullStackHTTPS |
| loadFreeSlots | `components/email/conversation.tsx` | Retain | — | — | Gap |
| markHandled | `components/email/conversation.tsx` | Migrate | inbox/messages | saved_mail | TestApplicationReadFullStackHTTPS |
| rereadEmail | `components/email/conversation.tsx` | Retain | — | — | Gap |
| reviewMessageWithGmail | `app/(app)/applications/[id]/message-draft-card.tsx` | Retain | gmail/delivery | application_delivery | Bridge required: google.db.test.ts. TestStandaloneMailStatus covers a saved receipt, not delivery. |
| saveGoogleClient | `app/(app)/settings/google-section.tsx` | Retain | — | — | Gap |
| saveGoogleSettings | `app/(app)/settings/google-section.tsx` | Retain | — | — | Gap |
| saveReplyDraft | `components/email/conversation.tsx` | Retain | gmail/draft | reply_editor | TestStandaloneReplyDraft + TestStandaloneReplyRace: local drafts with linked-thread checks. |
| sendMessageWithGmail | `app/(app)/applications/[id]/message-draft-card.tsx` | Retain | gmail/delivery | application_delivery | Bridge required: google.db.test.ts. TestStandaloneMailStatus covers a saved receipt, not delivery. |
| sendReplyEmail | `components/email/conversation.tsx` | Retain | gmail/reply | reply_editor | Bridge required: TestGmailReply. Standalone native clients can check saved receipts only. |
| sendWithGmail | `app/(app)/applications/[id]/send-with-gmail.tsx` | Retain | gmail/delivery | application_delivery | Bridge required: google.db.test.ts. TestStandaloneMailStatus covers a saved receipt, not delivery. |
| startDraftingReply | `components/email/conversation.tsx` | Retain | — | — | Gap |

## [`src/lib/jobs/actions.ts`](<../src/lib/jobs/actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| cancel | `app/(app)/new/new-application.tsx` | Retain | — | — | Gap |
| retry | `app/(app)/applications/[id]/application-view.tsx`<br>`app/(app)/new/new-application.tsx`<br>`app/(app)/profile/import/profile-import.tsx` | Retain | — | — | Gap |

## [`src/lib/status-actions.ts`](<../src/lib/status-actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| setStatus | `components/change-status.ts` | Migrate | applications/{id}/status | live_screen | TestMobileApplicationJourney |
| undoStatus | `components/change-status.ts` | Migrate | workspace | workspace_records | TestWorkspaceRecords (latest unambiguous transition) |

## [`src/lib/update-actions.ts`](<../src/lib/update-actions.ts>)

| Export | Caller | Target | Related Go path | Flutter | Test lead |
|---|---|---|---|---|---|
| dismissUpdate | `app/(app)/update-notice.tsx` | Retain | — | — | Gap |
