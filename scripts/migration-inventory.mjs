// Run from the repository root. No database, credentials or running services required.
import { readFileSync, writeFileSync } from "node:fs";
import { relative } from "node:path";
import ts from "typescript";

const read = path => readFileSync(path, "utf8").replaceAll("\r\n", "\n");
const config = ts.readConfigFile("tsconfig.json", ts.sys.readFile);
if (config.error) throw Error(config.error.messageText);
const parsed = ts.parseJsonConfigFileContent({ ...config.config, include: ["src/**/*.ts", "src/**/*.tsx"] }, ts.sys, process.cwd());
if (parsed.errors.length) throw Error(parsed.errors[0].messageText);
const program = ts.createProgram(parsed.fileNames, parsed.options);
const checker = program.getTypeChecker();
const pathOf = file => relative(process.cwd(), file.fileName).replaceAll("\\", "/");
const files = program.getSourceFiles().filter(file =>
  /^src\/(?!generated\/|test\/|app\/dev\/)/.test(pathOf(file)) && !file.isDeclarationFile && !/\.(test|spec)\./.test(file.fileName));
const resolve = symbol => symbol?.flags & ts.SymbolFlags.Alias ? checker.getAliasedSymbol(symbol) : symbol;
const actions = new Map();
const routes = [];
for (const file of files) {
  const path = pathOf(file);
  const route = /^src\/app\/api\/.*\/route\.ts$/.test(path);
  const server = file.statements[0]?.expression?.text === "use server";
  if (!route && !server) continue;
  for (const exported of checker.getExportsOfModule(checker.getSymbolAtLocation(file))) {
    const name = exported.name;
    if (route) {
      if (/^(GET|POST|PATCH|DELETE|PUT|HEAD|OPTIONS)$/.test(name)) routes.push({path, name});
    } else if (resolve(exported).flags & ts.SymbolFlags.Value) {
      const symbol = resolve(exported);
      if (actions.has(symbol)) throw Error(`Review re-export ${path}: ${name}`);
      actions.set(symbol, {path, name, callers: new Set()});
    }
  }
}
const names = new Set([...actions.values()].map(a => a.name));
for (const file of files) {
  const path = pathOf(file);
  function visit(node) {
    if (ts.isIdentifier(node) && (names.has(node.text) || ts.isImportSpecifier(node.parent))) {
      const action = actions.get(resolve(checker.getSymbolAtLocation(node)));
      if (action && action.path !== path) action.callers.add(path);
    }
    ts.forEachChild(node, visit);
  }
  visit(file);
}

// Each mapping describes a related surface, never a claim of equivalent semantics.
const mappings = new Map();
function map(module, exports, owner, endpoint, screen, evidence) {
  for (const name of exports.split(" ")) {
    const key = `src/${module}.ts:${name}`;
    if (mappings.has(key)) throw Error(`Duplicate mapping ${key}`);
    mappings.set(key, [owner, endpoint, screen, evidence]);
  }
}
const app = "app/(app)/";
const detail = `${app}applications/[id]/actions`;
const go = "Migrate", next = "Retain", pending = "Decide";
const full = "TestApplicationReadFullStackHTTPS";
map(`${app}profile/actions`, "addSkill setSkillGroup removeSkill", go, "profile/skills", "profile_skills", "TestProfileSkills");
map(`${app}new/actions`, "trackApplication", go, "applications", "workspace_tracking", "TestWorkspaceTracking");
map("lib/status-actions", "setStatus", go, "applications/{id}/status", "live_screen", "TestMobileApplicationJourney");
map("lib/status-actions", "undoStatus", go, "workspace", "workspace_records", "TestWorkspaceRecords (latest unambiguous transition)");
map(detail, "addMatchSkill", go, "activity", "live_match", "TestActivitySkill");
map(detail, "markKnownGap forgetKnownGap", go, "activity", "live_match", "TestActivityMatch");
map(detail, "addNote updateNote updateInterview addInterviewRound", go, "activity", "live_activity", "TestActivityJourney");
map(detail, "saveOffer", go, "activity", "live_offer", "TestActivityOffer");
map(detail, "saveUnit restoreVersion", next, "documents/{kind}/changes", "live_documents_view", "TestStandaloneDocumentBoundaries + TestStandaloneDocumentRestoreState + TestDocumentChangeFullStackHTTPS");
map(detail, "listVersions", go, "documents/{kind}/versions", "live_documents_view", "TestDocumentHTTPScopeAndReadOnly");
map(detail, "loadVersion", go, "documents/{kind}/versions/{versionId}", "live_documents_view", "TestDocumentHTTPScopeAndReadOnly");
map(detail, "startRegenerating", next, "documents/{kind}/regenerations", "live_documents_view", "TestStandaloneUnitGenerationSurvivesCancelledClient + TestRegenerationFullStackHTTPSAndStartup");
map(detail, "startWritingDocument rewriteLetter", next, "documents/{kind}/ai", "live_documents_view", "TestStandaloneDocumentGenerationSurvivesCancelledClient + TestDocumentAIFullStackHTTPS (single document; check individual rewrite options)");
map(`${app}jobs/actions`, "loadLibraryPage", go, "workspace", "workspace_postings", "TestWorkspaceRecords (bounded library, selected and best coverage)");
map(`${app}jobs/actions`, "savePostingForLater", go, "positions/{id}/save", "live_positions", "TestPositionsJourney");
map(`${app}jobs/actions`, "unsavePosting", go, "positions/{id}/unsave", "live_positions", "TestUnsavePosition");
map(`${app}jobs/actions`, "startApplicationFrom", go, "applications", "live_positions", "TestPositionsJourney");
map(`${app}jobs/actions`, "runJobSearch", next, "positions/search", "portal_search", "TestStandalonePortalCompletesAndReplaysAfterCancellation (FREEHIRE only)");
map(`${app}jobs/actions`, "startScoringPosting", next, "positions/{id}/score", "live_screen", "TestStandaloneMobileScoreSurvivesClientDisconnect (native device)");
map(`${app}agent/actions`, "prepareAgentDraft", next, "agent-candidates/{id}/prepare", "agent_review", "Bridge required: candidate preparation still runs in Next (draft.db.test.ts).");
map(`${app}agent/actions`, "approveAgentDraft", next, "agent-drafts/{id}", "agent_review", "TestStandaloneAgentDecision + TestStandaloneAgentRace (approval leaves an unsent draft)");
map("lib/google/actions", "linkEmail markHandled dismissEmail", go, "inbox/messages", "saved_mail", full);
map("lib/google/actions", "saveReplyDraft", next, "gmail/draft", "reply_editor", "TestStandaloneReplyDraft + TestStandaloneReplyRace: local drafts with linked-thread checks.");
map("lib/google/actions", "sendReplyEmail", next, "gmail/reply", "reply_editor", "Bridge required: TestGmailReply. Standalone native clients can check saved receipts only.");
map("lib/google/actions", "sendWithGmail reviewMessageWithGmail sendMessageWithGmail", next, "gmail/delivery", "application_delivery", "Bridge required: google.db.test.ts. TestStandaloneMailStatus covers a saved receipt, not delivery.");
map("lib/google/actions", "confirmInterview", next, "calendar/schedule", "schedule_interview", "Bridge required: TestInterviewReviewAndConfirmation. Local interview dates have no Calendar effect.");
const rpc = "app/api/internal/mobile/v1/";
map(`${rpc}application-read/route`, "POST", next, "documents/{kind}/pdf", "pdf_proof", full);
map(`${rpc}document-ai/route`, "POST", next, "documents/{kind}/ai", "live_documents_view", "TestDocumentAIFullStackHTTPS; optional GET receipt recovery with DOSSIER_GO_DOCUMENT_AI_LOOKUP (TestStandaloneDocumentAIReceipt, TestStandaloneFlutterDocumentsHTTPS).");
map(`${rpc}document-change/route`, "POST", next, "documents/{kind}/changes", "live_documents_view", "TestDocumentChangeFullStackHTTPS");
map(`${rpc}unit-regeneration/route`, "POST", next, "documents/{kind}/regenerations", "live_documents_view", "TestRegenerationFullStackHTTPSAndStartup");
map(`${rpc}agent-review/route`, "POST", next, "agent-drafts/{id}", "agent_review", full);
map(`${rpc}position-search/route`, "POST", next, "positions/search", "portal_search", full);
map(`${rpc}interview/route`, "POST", next, "calendar/change", "schedule_interview", "Bridge required: TestInterviewReviewAndConfirmation covers Calendar changes.");
map(`${rpc}reply/route`, "POST", next, "gmail/reply", "reply_editor", "Bridge required: TestGmailReply covers the signed RPC. TestStandaloneMailStatus covers native receipt recovery.");
map(`${rpc}reply-draft/route`, "POST", next, "gmail/draft", "reply_editor", "TestStandaloneReplyDraft + TestStandaloneReplyRace: standalone local draft replacement.");
map("app/api/pdf/[id]/route", "GET", next, "documents/{kind}/pdf", "pdf_proof", full);
map("app/api/mobile/v1/[...path]/route", "PATCH", next, "applications/{id}/status", "live_screen", full);
map("app/api/mobile/v1/[...path]/route", "DELETE", next, "session", "live_screen", full);
map("app/api/mobile/v1/[...path]/route", "GET POST", next, "applications", "live_screen", full);

// Restrict proposals to reviewed operations. Unknown actions default to a decision.
map(`${app}applications/actions`, "rememberListView", go, "/api/web/v1/applications/view", undefined, "TestWebApplicationPreferences");
map(`${app}applications/actions`, "reorderBoard", go, "/api/web/v1/applications/order", undefined, "TestWebApplicationPreferences");
map(detail, "deleteNote restoreNote tickPrep", go, "activity", "live_activity", "TestActivityNoteUndoAndPrep");
map(detail, "stopWritingApplication", next);
map(detail, "startCheckingRequirements", next, "applications/{id}/requirements-check", "live_activity", "application-view.tsx → Check again with DOSSIER_GO_REQUIREMENTS. AI scorer only. TestStandaloneRequirements, TestRequirementsFences, TestStandaloneFlutterMailHTTPS, TestStandaloneFlutterWebAIHTTPS. Drain before disabling; retain activity and scoped lookup.");
map(detail, "startWritingMessage", next, "applications/{id}/message-writing", "message_draft", "application-view.tsx → Saved message with DOSSIER_GO_MESSAGE_WRITING. TestStandaloneMessageWriting, TestMessageWritingFences, TestStandaloneFlutterMessageHTTPS. Manual drafts only; no delivery or automatic follow-up. Drain and preserve original-key status before rollback.");
map(detail, "startPreparing", next, "applications/{id}/interview-preparation", "live_activity", "application-view.tsx → DOSSIER_GO_INTERVIEW_PREPARATION. TestStandaloneInterviewPreparation, TestInterviewPreparationFences, TestStandaloneFlutterMailHTTPS, TestStandaloneFlutterWebAIHTTPS. Interview stage only; first round created on success. Drain before disabling; retain original-key recovery.");
map(detail, "startWritingEmail", next, "documents/{kind}/ai", "live_documents_view", "Standalone unsent drafts only. DOSSIER_GO_EMAIL_WRITING with lookup. TestStandaloneEmailWriting + TestEmailWritingFences + TestEmailWritingStartup + TestStandaloneFlutterDocumentsHTTPS + TestStandaloneFlutterWebAIHTTPS. Drain before disabling; retain attempts and receipts. Keep the legacy worker stopped.");
map(`${app}jump/actions`, "jumpSearch", go, "workspace", "workspace", "TestWorkspaceRecords (profile-scoped)");
map(`${app}profile/profiles-actions`, "newProfile", go, "profiles/manage", "profile_management", "TestProfileManagement + TestProfileCopy + TestStandaloneProfileTranslationSurvivesClientDisconnect (native translation; file imports still use Next.js)");
map(`${app}profile/profiles-actions`, "renameProfileAction deleteProfileAction", go, "profiles/manage", "profile_management", "TestProfileManagement + TestConcurrentProfileRemoval");
map(`${app}profile/profiles-actions`, "setProfileLevels setProfileWorkplace sawProfileWorkplace", go, "profile/target", "profile_target", "TestProfileTarget");
map(`${app}profile/profiles-actions`, "guessProfileLevels", next);
map(`${app}profile/actions`, "renameSkillGroup", go, "profile/skills", "profile_skills", "TestProfileSkillGroupRename");
map(`${app}profile/actions`, "reorderSkills setSkillOrder", go, "profile/skills/order", "skill_order", "TestProfileSkillOrder");
map(`${app}profile/actions`, "saveBasics", go, "profile/basics", "profile_basics", "TestProfileBasics");
map(`${app}profile/actions`, "savePhoto removePhoto setPhotoOnResumes", go, "profile/photo", "profile_photo", "TestProfilePhoto");
map(`${app}profile/actions`, "addLanguage setLanguageLevel removeLanguage", go, "profile/languages", "profile_languages", "TestProfileLanguages");
map(`${app}profile/actions`, "saveExperience", go, "profile/experience", "profile_experience", "TestProfileExperience");
map(`${app}profile/actions`, "createExperience setRoleVolunteering removeExperience restoreExperience setExperienceSkill attachNewSkill", go, "profile/experience/manage", "profile_experience", "TestExperienceManagement");
map(`${app}profile/actions`, "createProject saveProject removeProject restoreProject setProjectSkill attachNewProjectSkill", go, "profile/projects", "profile_entries", "TestProfileEntries");
map(`${app}profile/actions`, "createEducation saveEducation removeEducation restoreEducation", go, "profile/education", "profile_entries", "TestProfileEntries");
map(`${app}profile/actions`, "createCertification saveCertification removeCertification restoreCertification reorderCertifications", go, "profile/certifications", "profile_entries", "TestResumeEntries");
map(`${app}profile/actions`, "createPublication savePublication removePublication restorePublication reorderPublications", go, "profile/publications", "profile_entries", "TestResumeEntries");
map(`${app}profile/actions`, "createCustomSection deleteCustomSection restoreCustomSection createCustomItem saveCustomItem removeCustomItem restoreCustomItem reorderCustomItems", go, "profile/custom-sections", "custom_sections", "TestCustomSections");
map(`${app}profile/actions`, "saveCustomSection", go, "profile/custom-sections", "custom_sections", "TestCustomSections + TestStandaloneCustomFormatAtomic (confirmed profile/custom-section-format in standalone)");
map(`${app}profile/actions`, "createReference saveReference removeReference restoreReference", go, "profile/references", "profile_entries", "TestProfileReferences");
map(`${app}profile/actions`, "reorderEntries sortEntriesByDate", go, "profile/entry-order", "entry_order_dialog", "TestProfileEntryOrder");
map(`${app}profile/actions`, "addAskedSkill notHereAskedSkill hideAskedSkill", go, "profile/asked-skills", "asked_skills", "TestProfileAskedSkills");
map("lib/fact-actions", "createFact saveFact removeFact restoreFact", go, "workspace", "workspace_facts", "TestWorkspaceFactsAndUndo");
map("lib/application-actions", "setArchived deleteApplication", go, "workspace", "workspace_records", "TestWorkspaceRecords (busy deletes refused)");
map(`${app}new/actions`, "startReadingPosting startWritingApplication startScoringPosting", next);
map(`${app}startups/actions`, "startScoringStartup", next);
map(`${app}actions`, "writeDailyNoteAction", next);
map(`${app}settings/actions`, "startZippingPdfs", next, "profile/documents.zip", "live_screen", "TestStandalonePDFArchive (bounded synchronous profile export)");
// Shared persistent preferences and library edits can move independently.
// Keep writer groups that share external reservations or rendering together.
map(`${app}actions`, "rememberDashboardPeriod rememberQuietDays hideDailyNote", go, "workspace", "workspace_preferences", "TestWorkspacePreferencesAgentAndStartups");
map(`${app}actions`, "chooseUsagePing", next);
map(`${app}agent/actions`, "deleteRecurringSearch moveRecurringSearch saveAgentSettings saveRecurringSearch setRecurringSearchEnabled", go, "workspace", "workspace_agent", "TestWorkspacePreferencesAgentAndStartups");
map(`${app}agent/actions`, "runAgentNow restoreAgentCandidate", next);
map(`${app}agent/actions`, "dismissAgentCandidate", next, "agent-drafts/{id}", "agent_review", "TestStandaloneAgentDecision (prepared drafts only)");
map(detail, "editEntryDetails", next, "applications/{id}/draft-entry-details", "resume_sections", "Partial: DOSSIER_GO_DRAFT_ENTRY_DETAILS and DOSSIER_GO_DRAFT_ENTRY_SKILLS support combined edits. DOSSIER_GO_SENT_COPY_EDITS enables sent-entry-details. DOSSIER_GO_SENT_ENTRY_SKILLS supports separate or paired selection with a saved layout. TestDraftEntryDetails, TestDraftSync, TestSentCopy, TestSentSkills and Windows/Web journeys. Retain inherited sent layouts.");
map(detail, "editResumeHeader", next, "applications/{id}/draft-header", "resume_sections", "Edit a draft header or copy reviewed profile contacts with DOSSIER_GO_DRAFT_HEADER. DOSSIER_GO_SENT_COPY_EDITS enables sent-header for manual corrections while preserving delivery settings. TestDraftHeader, TestSentCopy and Windows/Web journeys.");
map(detail, "updateFromProfile", next, "applications/{id}/draft-profile-sync", "resume_sections", "Partial: DOSSIER_GO_DRAFT_PROFILE_SYNC or sent-profile-sync with DOSSIER_GO_SENT_PROFILE_SYNC refreshes a résumé with selected manual replacements. Sent sync preserves private facts, address, age settings, summary and references. Individual updates via draft-profile-pull, draft-header and sent-profile-pull. TestDraftSync, TestSentSync, TestSentTransfers and Windows/Web journeys.");
map(detail, "addApplicationSection", next, "applications/{id}/draft-section-additions", "resume_sections", "Partial: application-view.tsx → Add from profile for live unsent drafts only. DOSSIER_GO_DRAFT_SECTION_ADDITIONS. TestDraftSectionAdditions, TestStandaloneFlutterHTTPS. Retain frozen, application-owned and sent copy behavior.");
map(detail, "undoEmailRewrite", next, "documents/{kind}/changes", "live_documents_view", "Original writable pairing or Web session and exact retained versions. DOSSIER_GO_UNDO_EMAIL_REWRITE with email writing and document writes. TestStandaloneEmailWriting + TestStandaloneFlutterDocumentsHTTPS + TestStandaloneFlutterWebAIHTTPS. Disable undo before email writing; preserve history.");
map(detail, "goBackTo", next, "document-restore", "document_history", "TestStandaloneDocumentGroup + TestStandaloneFlutterDocumentsHTTPS + TestStandaloneFlutterHTTPS (DOSSIER_GO_DOCUMENT_RESTORE; HistoryPanel and undoLatest version groups; chat fallback tracked separately)");
map(detail, "restoreUnit", next, "documents/{kind}/changes", "live_documents_view", "TestStandaloneUnitGenerationSurvivesCancelledClient + TestGoUnitConcurrentCommitsAllowIndependentUndo (DOSSIER_GO_UNDO_REWRITE; original writable native pairing, version-linked rewrites only)");
map(detail, "addLetterParagraph leaveOutUnit moveUnit putBackTrimmed", next, "documents/{kind}/changes", "live_documents_view", "TestStandaloneDocumentParts + TestStandaloneDocumentPartsGroups (DOSSIER_GO_DRAFT_PARTS; unsent drafts, including displayed frame defaults; moves one place)");
map(detail, "followBaseSections", next, "applications/{id}/draft-sections", "resume_sections", "TestStandaloneDraftSections (unsent drafts only)");
map(detail, "setApplicationSections", next, "applications/{id}/draft-sections", "resume_sections", "Partial: draft-sections and sent-sections (DOSSIER_GO_SENT_SECTIONS) support order, visibility, titles, links and skill display. Retain inherited sent layouts. TestStandaloneDraftSections, TestSentLayout, Windows/Web journeys.");
map(detail, "setApplicationTheme setFollowThemeLayout setShowPhoto", next, "applications/{id}/draft-appearance", "draft_appearance", "TestStandaloneDraftAppearance (unsent drafts only)");
map(detail, "undoMessage", next, "document-chat", "document_chat", "TestStandaloneDocumentChat + TestStandaloneDocumentChatPages + TestStandaloneFlutterDocumentsHTTPS + TestStandaloneFlutterHTTPS (DOSSIER_GO_DOCUMENT_CHAT and document writes; saved replies, including replies without earlier versions)");
map(detail, "sendMessage", next, "documents/{kind}/ai", "live_documents_view", "Native and Web single and targeted Change, Ask (document-chat/questions), posting guidance and confirmed grouped changes to unsent drafts (document-chat/changes). DOSSIER_GO_EMAIL_REFINEMENT, DOSSIER_GO_TARGETED_REFINEMENT, DOSSIER_GO_DOCUMENT_QUESTIONS, DOSSIER_GO_WEB_DOCUMENT_AI, DOSSIER_GO_POSTING_REPLY, DOSSIER_GO_DOCUMENT_SET_REFINEMENT. TestStandaloneEmailRefinement + TestStandaloneTargetedRefinement + TestStandaloneDocumentQuestions + TestStandaloneDocumentSet + TestDocumentSetFences + TestStandaloneFlutterDocumentsHTTPS + TestStandaloneWebDocumentAI + TestStandaloneFlutterWebAIHTTPS + TestStandaloneFlutterHTTPS. Group edits exclude letter frame and recipient. Drain and disable the relevant flag; preserve receipts.");
map(detail, "discardMessageDraft markMessageSent saveMessageDraft", next, "applications/{id}/message-draft", "message_draft", "message-draft-card.tsx and page.tsx → DOSSIER_GO_MESSAGE_DRAFTS. TestStandaloneMessageDraft, TestStandaloneMessageDraftConcurrent, TestStandaloneFlutterMailHTTPS, TestStandaloneFlutterHTTPS. Local saved messages only; generation and Gmail delivery remain separate.");
map(detail, "setInterviewDate", next, "applications/{id}/interview-date", "schedule_interview", "interview-date.tsx and board.tsx → DOSSIER_GO_INTERVIEW_DATE in application details. TestStandaloneInterviewDate, TestStandaloneInterviewDateRace, TestStandaloneInterviewDatePastRound, TestStandaloneFlutterMailHTTPS, TestStandaloneFlutterHTTPS. Unlinked dates only. Google Calendar sync remains separate.");
map(`${app}applications/[id]/part-actions`, "addEntryFromProfile", next, "applications/{id}/draft-profile-pull", "resume_sections", "Update from profile adds one missing built-in entry, custom entry or line with confirmation. DOSSIER_GO_DRAFT_PROFILE_PULL or sent-profile-pull with DOSSIER_GO_SENT_PROFILE_PULL. Sent copies keep hidden sections hidden. TestDraftEntries, TestDraftCustomTransfers and TestSentTransfers.");
map(`${app}applications/[id]/part-actions`, "addPartToProfile", next, "applications/{id}/draft-profile-push", "resume_sections", "Copy to shared profile inserts one private entry, line or whole inline section with explicit consent. DOSSIER_GO_DRAFT_PROFILE_PUSH or sent-profile-push with DOSSIER_GO_SENT_PROFILE_PUSH. TestDraftEntries, TestDraftCustomTransfers and TestSentTransfers.");
map(`${app}applications/[id]/part-actions`, "addResumeEntry", next, "applications/{id}/draft-entries", "resume_sections", "Add a résumé entry (DOSSIER_GO_DRAFT_ENTRIES or sent-entries with DOSSIER_GO_SENT_ENTRIES) or Add item to custom section (draft-custom-items or sent-custom-items with DOSSIER_GO_SENT_CUSTOM_ITEMS). Sent sections keep their visibility. TestDraftEntries, TestDraftCustomItems, TestSentTransfers, TestSentCustom and Windows/Web journeys.");
map(`${app}applications/[id]/part-actions`, "addResumeSection", next, "applications/{id}/draft-custom-sections", "resume_sections", "New section for this draft or New section for this copy (sent-custom-sections). DOSSIER_GO_DRAFT_CUSTOM_SECTIONS or DOSSIER_GO_SENT_CUSTOM_SECTIONS. TestDraftCustomSections, TestSentCustom and Windows/Web journeys. Additional custom items use addResumeEntry.");
map(`${app}jobs/actions`, "acceptArbeitsagenturNote", go, "workspace", "workspace_preferences", "TestWorkspacePreferencesAgentAndStartups");
map(`${app}jobs/actions`, "addPositionByHand dismissFoundPosting markAllPostingsSeen markPostingsSeen moveBackPostings removeAllArchived removeArchivedPostings removeJobSearch restorePosting saveDismissReason splitSameJob", go, "workspace", "workspace_postings", "TestWorkspaceRecords (stored results; explicit filtered IDs)");
map(`${app}jobs/actions`, "loadFullText retryPortalSearch", next);
map(`${app}jobs/actions`, "showMorePostings", next, "positions/search", "portal_search", "TestStandalonePortalCompletesAndReplaysAfterCancellation (FREEHIRE continuation only)");
map(`${app}new/actions`, "addGapSkill", go, "workspace", "workspace_preferences", "TestWorkspaceRecords");
map(`${app}new/actions`, "savePostingForLater", go, "workspace", "workspace_postings", "TestWorkspaceRecords (pasted text; AI reading stays in Next.js)");
map(`${app}new/actions`, "fetchPostingText handOffToClaude", next);
map(`${app}profile/actions`, "applyProfileImport discardProfileImport", next);
map(`${app}resume/actions`, "deleteTheme duplicateTheme importTheme saveTheme", next, "profile/themes", "theme_library", "TestStandaloneThemeLibrary (shared edits require confirmation)");
map(`${app}resume/actions`, "saveResumeSections", next, "profile/resume-sections", "resume_sections", "TestStandaloneResumeSections (one change at a time)");
map(`${app}resume/actions`, "setBaseResumeLanguage setBaseTheme setFitBaseResume setTailoringCaps", next, "profile/resume-settings", "resume_settings", "TestStandaloneResumeSettings");
map(`${app}settings/actions`, "saveExcludedEmployers", go, "workspace", "workspace_preferences", "TestWorkspacePreferencesAgentAndStartups");
map(`${app}settings/actions`, "addConnectorRedirect browsePortals checkUpdates deleteEverything disconnectApps installFromCatalog installPortalConfig keepWithdrawnPortal listAiModels listScoringAiModels makePersonalToken previewPortal removeConnectorRedirect removePortal saveAiProvider saveApiKey saveOpenRouterScoringModel savePortalField savePortalKey saveScorer saveScoringAiProvider saveScoringApiKey saveScoringKey setConnector setPortalOn testAiConnection testPortal testScoringAiConnection testScoringModel updatePortal", next);
map(`${app}settings/actions`, "saveGuidanceText restoreGuidanceText", next, "POST /api/browser/v1/writing-guidance", "writing_guidance", "TestWritingGuidance and TestGuidancePromptIsolation: browser-only edits and restoration for 18 versioned texts. Retain legacy daily note and inbox reply generation and full fixed-rule display.");
map(`${app}settings/actions`, "addDocumentLanguage saveAiThinking saveAiTimeout", next, "POST /api/browser/v1/writing-settings", "writing_settings", "TestWritingSettings: confirmed, browser-only defaults across profiles. Adding a language selects it. Saving thinking invalidates the previous connection test.");
map(`${app}settings/actions`, "updateSettings", next, "POST /api/browser/v1/writing-settings", "writing_settings", "Partial: TestWritingSettings covers creativity, strict mode, language, paper, date format, references and entry skills. Retain other preferences and callers.");
map(`${app}settings/actions`, "revokeToken", next, "DELETE /api/browser/v1/tokens/{id}", "connected_apps", "TestStandaloneWeb: same-origin browser only. Revoke a single credential and refresh the list separately. Token creation and disconnect-all remain open.");
map(`${app}settings/notifications-actions`, "testNotificationChannel", next, "POST /api/browser/v1/notification-test", "notification_channels", "TestNotificationTestSend: confirmed, allowlisted TLS sample only. Exact replay cannot resend. Unknown outcomes need manual review. Queued delivery is independently gated.");
map(`${app}settings/notifications-actions`, "deleteNotificationChannel saveNotificationChannel", next, "POST /api/browser/v1/notification-channels", "notification_channels", "TestNotificationChannels and TestChannelDeliveryFence: browser-only creation, replacement, rename and confirmed cascade deletion. Active deliveries block replacement and deletion. HTTPS required for new URL destinations.");
map(`${app}settings/notifications-actions`, "copyWebhookSecret", next, "POST /api/browser/v1/webhook-key", "notification_preferences", "TestWebhookKey: confirmed browser-only read of one revision-bound webhook secret. Clipboard requires a separate user action.");
map(`${app}settings/notifications-actions`, "regenerateNotificationSecret", next, "POST /api/browser/v1/webhook-key/rotate", "notification_preferences", "TestWebhookKey and TestWebhookEnvelope: exact rotation retries return no key. Copy separately after reload. Stop delivery before rotating.");
map(`${app}settings/notifications-actions`, "resumeNotificationChannel setNotificationEvent setNotificationOnlyNew", next, "POST /api/browser/v1/notification-preferences", "notification_preferences", "TestNotificationPreferences, TestDailyReminders and TestAutomaticNotificationWorker: browser-only preferences and paused channel reset. Daily interview and follow-up reminders and queued delivery have separate switches. Other event producers remain legacy.");
map(`${app}startups/actions`, "lookUpStartupAddresses refreshStartupsNow", next);
map(`${app}startups/actions`, "removeStartupForGood saveStartupNotes setStartupStatus", go, "workspace", "workspace_records", "TestWorkspacePreferencesAgentAndStartups");
map("lib/announcements/actions", "dismissAnnouncement", next);
map("lib/update-actions", "dismissUpdate", next);
map("lib/auth/actions", "signOut", next, "POST /logout", "live_screen", "TestStandalonePairing + TestStandaloneWeb: the form redirects to /login. Flutter uses DELETE /api/mobile/v1/session. Other browser sessions and paired devices remain active.");
map("lib/jobs/actions", "cancel retry", next);
map("lib/google/actions", "applySuggestedStatus checkInbox disconnectGoogleAccount loadFreeSlots rereadEmail saveGoogleClient saveGoogleSettings startDraftingReply", next);
map("app/(setup)/welcome/actions", "connectAi findLocalAi saveSetupGuide", next);
map("app/login/actions", "signIn signInWithForm", next, "POST /login", null, "TestStandalonePairing + TestStandaloneBoundaries + TestStandaloneLoginReservations: Go HTML form, persistent and known-browser cookies and database throttling. Redirect to the dashboard or pairing; legacy next paths and welcome toast differ.");
map("app/oauth/authorize/actions", "answerConnector", next);
for (const endpoint of [
  "desktop/browser-sign-in", "desktop/sign-in", "export", "google/callback",
  "google/connect", "jobs/[id]", "jobs/[id]/events", "oauth/metadata", "oauth/protected-resource",
]) map(`app/api/${endpoint}/route`, "GET", next);
map("app/api/health/route", "GET", next, "GET /api/health", null, "TestStandaloneHealthProjection + TestTransportAndSecurityHeaders: public 200/503 projection with a three-second database deadline.");
map("app/api/session/route", "GET", next, "GET /api/session", null, "TestStandaloneBrowserSessionProbe: desktop-browser-wait.tsx checks response.ok. Requires an active Go browser session. Passwordless desktop handoff remains open.");
map("app/api/downloads/[id]/route", "GET", next, "profile/documents.zip", "live_screen", "TestStandalonePDFArchive + TestStandaloneWeb: Settings downloads a bounded archive for one profile directly. Legacy one-use job URLs still need the old handler.");
for (const endpoint of ["desktop/browser-link", "import", "oauth/register", "oauth/token", "profile/import"]) {
  map(`app/api/${endpoint}/route`, "POST", next);
}
map("app/api/mcp/route", "GET POST DELETE", next);
map("app/api/pdf/route", "GET", next, "documents/{kind}/pdf", "live_documents_view", "TestStandalonePDFEndpoint + TestStandaloneBasePDF: application and email attachment links use authenticated bytes. Base résumé uses profile/resume.pdf with explicit profile.");
map("app/api/pdf/route", "POST", next, "documents/{kind}/pdf", "live_documents_view", "TestStandaloneFlutterHTTPS: DownloadPdfButton requests a temporary link; Flutter downloads bytes directly via GET. Keep the legacy URL handler for old clients.");
const clients = {desktop:"Desktop client", jobs:"Web job viewer", google:"Google authorization", internal:"Go signed RPC",
  mobile:"Paired app / approval page", oauth:"OAuth client", mcp:"MCP client", pdf:"Web print/export",
  health:"Service probe", session:"Web session client", profile:"Profile import", downloads:"Web download",
  import:"Backup restore", export:"Backup export"};
const report = [];
const ordered = [...actions.values(), ...routes].sort((a,b) => {
  const x = `${a.path}:${a.name}`, y = `${b.path}:${b.name}`;
  return x < y ? -1 : x > y ? 1 : 0;
});
const counts = {Migrate:0, Retain:0, Decide:0};
const openapi = read("backend/openapi.yaml");
const server = read("backend/internal/api/server.go");
const registered = new Set([...server.matchAll(/"(GET|POST|DELETE|PATCH|PUT) (\/api\/(?:mobile|web)\/v1\/[^"]+)"/g)].map(m => `${m[1]} ${m[2]}`));
const standalone = read("backend/internal/api/standalone.go");
const browserContract = read("backend/browser.openapi.yaml");
// Both the asset handler and the exact root form serve GET /.
const otherRoutes = new Set([...standalone.matchAll(/mux\.HandleFunc\("((?:GET|POST|DELETE|PATCH|PUT) \/[^"]*)"/g)].map(m => m[1].replace("/{$}", "/")));
if (server.includes('mux.HandleFunc("GET /api/health"')) otherRoutes.add("GET /api/health");
const documented = new Set();
let current;
for (const line of `${openapi}\n${browserContract}`.split("\n")) {
  if (/^  \//.test(line)) current = line.trim().slice(0, -1);
  const method = /^    (get|post|delete|patch|put):/.exec(line);
  if (method && current) documented.add(`${method[1].toUpperCase()} ${current}`);
}
const mobileCount = [...registered].filter(route => route.includes(" /api/mobile/")).length;
if (!mobileCount) throw Error("Missing mobile route definitions");
for (const route of new Set([...registered, ...otherRoutes, ...documented])) {
  if ((!registered.has(route) && !otherRoutes.has(route)) || !documented.has(route)) throw Error(`Go/OpenAPI mismatch: ${route}`);
}
const positionActions = new Map([
  ["savePostingForLater", "positions/{id}/save"],
  ["unsavePosting", "positions/{id}/unsave"],
]);
for (const [name, endpoint] of positionActions) {
  const key = `src/${app}jobs/actions.ts:${name}`;
  const mapping = mappings.get(key);
  if (!mapping || mapping[1] !== endpoint) throw Error(`Incorrect position action mapping: ${name} must target ${endpoint}`);
  const route = `POST /api/mobile/v1/${endpoint}`;
  if (!registered.has(route)) throw Error(`Missing position operation: ${route}`);
}
let previousPath, unmapped = 0, bridgeActions = 0, bridgeRoutes = 0;
for (const item of ordered) {
  const {path, name, callers} = item;
  if (path !== previousPath) {
    previousPath = path;
    report.push("", `## [\`${path}\`](<../${path}>)`, "", "| Export | Caller | Target | Related Go path | Flutter | Test lead |", "|---|---|---|---|---|---|");
  }
  const key = `${path}:${name}`;
  const [owner, endpoint, screen, test] = mappings.get(key) ?? [pending];
  mappings.delete(key);
  const web = endpoint?.startsWith("/api/web/v1/");
  if (owner === go && (!endpoint || (!web && !screen) || !test)) throw Error(`Incomplete migration mapping: ${key}`);
  if (!endpoint) unmapped++;
  else if (/^[A-Z]+ \//.test(endpoint)) {
    if (!otherRoutes.has(endpoint) || !test) throw Error(`Check standalone route ${endpoint}`);
  } else if (web ? !registered.has(`POST ${endpoint}`) : !openapi.includes(`/${endpoint}:`)) throw Error(`Check path ${endpoint}`);
  if (screen) read(`mobile/lib/features/${screen}.dart`);
  if (test?.startsWith("Bridge required:")) {
    if (callers) bridgeActions++;
    else bridgeRoutes++;
  }
  const client = callers ? [...callers].sort().map(p => `\`${p.slice(4)}\``).join("<br>") : clients[path.split("/")[3]];
  counts[owner]++;
  const goPath = web ? `web-only opt-in: POST ${endpoint}` : endpoint ?? "—";
  report.push(`| ${name} | ${client || "Trace manually"} | ${owner} | ${goPath} | ${screen ?? "—"} | ${test ?? "Gap"} |`);
}
if (mappings.size) throw Error(`Stale mappings: ${[...mappings.keys()]}`);
const title = `${actions.size} server actions and ${routes.length} HTTP methods. Proposed targets: ${counts.Migrate} migrate, ${counts.Retain} retain, ${counts.Decide} decide. ${mobileCount} mobile and ${registered.size - mobileCount} web method/path pairs match between Go and OpenAPI.`;
const output = `# Web operation inventory

${title}

${unmapped} of ${ordered.length} operations have no mapped Go path. ${ordered.length - unmapped} have a related handler, including partial replacements and bridge routes. These counts measure mapping coverage only. Full method and path entries include standalone browser and health routes checked against both OpenAPI contracts.

Among the mapped operations, ${bridgeActions} actions and ${bridgeRoutes} internal routes are explicitly marked **Bridge required** for agent preparation, Gmail or Calendar. Internal routes can serve the same workflows as actions. Other mappings still need caller and behavior review before cutover.

Generated from production TypeScript modules with a top-level use-server directive and explicit API method exports. Excludes dev pages, test fixtures, generated code, implicit HTTP methods and direct data reads from server components. Action callers are static references or imports relative to src; route callers are expected client categories. Trace dynamic use and external consumers before removal.

Current entry owner: Next.js for every module. The mobile catch-all forwards to Go; internal mobile routes execute in Next. \`rememberListView\` and \`reorderBoard\` also have web-only opt-in Go handlers, but their Next.js server actions remain the web entry points; these optional handlers are not a full cutover. Review the transaction owner separately before switching callers.

The proposed split records the original planning boundary. Standalone Go and Flutter now cover some retained workflows independently. See [standalone configuration and rollback](STANDALONE.md) and the test leads for scope limits. The original callers still need review before retirement. Mixed settings and destructive resets need a coordinated transaction before splitting. New exports default to Decide.

All ${counts.Migrate} targets have direct mappings. Two application preferences remain web-only delegations covered by \`TestWebApplicationPreferences\`. The eight [workspace areas](WORKSPACE.md) include Undo for the latest unambiguous status transition. See the [31-operation review](MIGRATION_PARITY.md) for behavioral differences. Standalone supports confirmed custom section format changes and paired-device translation. Profile file import still uses Next.js. Confirm usage of the three version actions without static callers before retirement. A single example per multiplexed RPC is shown; see the [backend guide](BACKEND.md#optional-mobile-services-in-080) for the other operations.

**Migrate** proposes moving eligible domain logic to Go. **Retain** keeps the Next boundary, including AI and rendering. **Decide** needs review. These are planning defaults, never cutover approval. A dash means no direct equivalent mapped. Mobile Go paths are suffixes of \`/api/mobile/v1\`; web-only opt-in handlers are shown with their full \`/api/web/v1\` route and do not imply Flutter support or cutover. Flutter names refer to \`mobile/lib/features\`, and test leads are related coverage only. Gap means cross-runtime parity evidence is still needed.

Regenerate with \`node scripts/migration-inventory.mjs\`; use \`--check\` to detect drift. Review all changes against [the checklist](MIGRATION_CHECKLIST.md).
${report.join("\n")}\n`;
const inventory = "docs/MIGRATION_INVENTORY.md";
if (process.argv.includes("--check")) {
  if (read(inventory) !== output) throw Error("Migration inventory is stale");
} else writeFileSync(inventory, output);
console.log(title);
