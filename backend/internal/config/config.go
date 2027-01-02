// Package config loads the Go backend's environment without logging secrets.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config contains the process settings needed by the first migration slice.
type Config struct {
	Addr                          string
	DatabaseURL                   string
	Secret                        string
	PasswordHash                  string
	Version                       string
	RequireTLS                    bool
	TrustProxy                    bool
	Standalone                    bool
	Retention                     bool
	RetentionDataDir              string
	TLSCert                       string
	TLSKey                        string
	FlutterDir                    string
	SourceArchive                 string
	GoRegenerationEnabled         bool
	DocumentRegeneration          bool
	RegenerationStatus            bool
	DocumentAIStatus              bool
	DocumentAILookup              bool
	WebDocumentAI                 bool
	GoDocumentWrites              bool
	DraftParts                    bool
	UndoRewrite                   bool
	DocumentRestore               bool
	DocumentChat                  bool
	TargetedRefinement            bool
	EmailRefinement               bool
	EmailWriting                  bool
	UndoEmailRewrite              bool
	DocumentQuestions             bool
	DocumentSetRefinement         bool
	PostingReply                  bool
	MessageDrafts                 bool
	MessageWriting                bool
	Requirements                  bool
	InterviewDate                 bool
	GoDocumentAI                  bool
	IndependentDocumentAI         bool
	IndependentProfileTranslation bool
	GoPortalWorker                bool
	PortalPages                   bool
	GoScoreWorker                 bool
	PDFRead                       bool
	BasePDF                       bool
	PDFArchive                    bool
	ResumeSettings                bool
	ResumeSections                bool
	ThemeLibrary                  bool
	DraftAppearance               bool
	DraftSections                 bool
	DraftSectionAdditions         bool
	DraftCustomSections           bool
	DraftCustomItems              bool
	DraftEntries                  bool
	DraftProfilePull              bool
	DraftHeader                   bool
	SentCopyEdits                 bool
	SentEntries                   bool
	SentCustomSections            bool
	SentCustomItems               bool
	SentEntrySkills               bool
	SentSections                  bool
	WritingSettings               bool
	WritingGuidance               bool
	NotificationPreferences       bool
	NotificationChannels          bool
	NotificationTests             bool
	NotificationDelivery          bool
	NotificationRetention         bool
	NotificationReminders         bool
	NotificationTargets           map[string]bool
	NotificationLog               bool
	WebhookKeys                   bool
	SentProfilePull               bool
	SentProfileSync               bool
	SentProfilePush               bool
	DraftEntryDetails             bool
	DraftEntrySkills              bool
	DraftProfileSync              bool
	DraftProfilePush              bool
	PDFChromium                   string
	PDFStyles                     bool
	Positions                     bool
	PositionUnsave                bool
	WebApplications               bool
	PositionSearch                bool
	PositionScore                 bool
	PositionStatus                bool
	Activity                      bool
	NoteUndo                      bool
	InterviewPrep                 bool
	InterviewPreparation          bool
	ProfileExperience             bool
	ExperienceManage              bool
	ProfileProjects               bool
	ProfileEducation              bool
	ProfileCertifications         bool
	ProfilePublications           bool
	ProfileCustomSections         bool
	CustomSectionFormat           bool
	ProfileReferences             bool
	ProfileEntryOrder             bool
	ProfileAskedSkills            bool
	ProfileTarget                 bool
	ProfileManagement             bool
	ProfileDeletion               bool
	WorkspaceFacts                bool
	WorkspacePreferences          bool
	DisableArbeitsagentur         bool
	JobSource                     string
	WorkspaceAgent                bool
	WorkspaceApplications         bool
	WorkspaceStartups             bool
	WorkspaceGap                  bool
	WorkspacePostings             bool
	WorkspaceJump                 bool
	WorkspaceDeletion             bool
	MatchSkills                   bool
	ApplicationDetails            bool
	AgentReview                   bool
	AgentDecisions                bool
	AgentDocuments                bool
	AgentPrepare                  bool
	ProfileSkills                 bool
	ProfileBasics                 bool
	ProfilePhoto                  bool
	ProfileLanguages              bool
	GmailRead                     bool
	InboxManage                   bool
	InboxMove                     bool
	GmailDrafts                   bool
	GmailReply                    bool
	GmailDelivery                 bool
	GmailStatus                   bool
	CalendarRead                  bool
	CalendarCreate                bool
	CalendarChange                bool
	NextInternalURL               string
	PairingTTL                    time.Duration
	DeviceTokenTTL                time.Duration
}

// FromEnv reads configuration from the process environment.
func FromEnv() (Config, error) {
	return Parse(os.Getenv)
}

// Parse reads configuration through getenv, which keeps tests hermetic.
func Parse(getenv func(string) string) (Config, error) {
	configuration := Config{
		Addr:                  valueOr(getenv("DOSSIER_GO_ADDR"), "127.0.0.1:8081"),
		DatabaseURL:           getenv("DATABASE_URL"),
		Secret:                getenv("DOSSIER_SECRET"),
		PasswordHash:          getenv("DOSSIER_PASSWORD"),
		TLSCert:               getenv("DOSSIER_GO_TLS_CERT"),
		TLSKey:                getenv("DOSSIER_GO_TLS_KEY"),
		FlutterDir:            getenv("DOSSIER_GO_FLUTTER_DIR"),
		SourceArchive:         getenv("DOSSIER_GO_SOURCE_ARCHIVE"),
		RetentionDataDir:      getenv("DOSSIER_GO_RETENTION_DATA_DIR"),
		PDFChromium:           getenv("DOSSIER_GO_PDF_CHROMIUM"),
		Version:               valueOr(getenv("DOSSIER_GO_VERSION"), "0.8.0"),
		NextInternalURL:       getenv("DOSSIER_NEXT_INTERNAL_URL"),
		DisableArbeitsagentur: strings.EqualFold(strings.TrimSpace(getenv("DOSSIER_JOBS_ARBEITSAGENTUR")), "off"),
		JobSource:             strings.ToUpper(strings.TrimSpace(getenv("DOSSIER_JOBS_SOURCE"))),
		PairingTTL:            5 * time.Minute,
		DeviceTokenTTL:        30 * 24 * time.Hour,
	}
	var problems []string
	if configuration.DatabaseURL == "" {
		problems = append(problems, "missing DATABASE_URL")
	}
	if configuration.Secret == "" {
		problems = append(problems, "missing DOSSIER_SECRET")
	}
	if configuration.PasswordHash == "" {
		problems = append(problems, "missing DOSSIER_PASSWORD")
	}

	var err error
	if configuration.RequireTLS, err = boolValue(getenv("DOSSIER_GO_REQUIRE_TLS")); err != nil {
		problems = append(problems, err.Error())
	}
	if configuration.TrustProxy, err = boolValue(getenv("DOSSIER_GO_TRUST_PROXY")); err != nil {
		problems = append(problems, err.Error())
	}
	if configuration.GoRegenerationEnabled, err = boolValue(getenv("DOSSIER_GO_REGENERATION_ENABLED")); err != nil {
		problems = append(problems, err.Error())
	}
	if configuration.GoDocumentWrites, err = boolValue(getenv("DOSSIER_GO_DOCUMENT_WRITES")); err != nil {
		problems = append(problems, err.Error())
	}
	if configuration.GoDocumentAI, err = boolValue(getenv("DOSSIER_GO_DOCUMENT_AI")); err != nil {
		problems = append(problems, err.Error())
	}
	goRegenerationFlag, err := boolValue(getenv("DOSSIER_GO_DOCUMENT_REGENERATION"))
	if err != nil {
		problems = append(problems, err.Error())
	}
	configuration.DocumentRegeneration = goRegenerationFlag
	profileTranslationFlag, err := boolValue(getenv("DOSSIER_GO_PROFILE_TRANSLATION"))
	if err != nil {
		problems = append(problems, err.Error())
	}
	scoreWorkerFlag, err := boolValue(getenv("DOSSIER_GO_POSITION_SCORE_WORKER"))
	if err != nil {
		problems = append(problems, err.Error())
	}
	portalWorkerFlag, err := boolValue(getenv("DOSSIER_GO_PORTAL_WORKER"))
	if err != nil {
		problems = append(problems, err.Error())
	}
	normalizedInternalURL, urlErr := NormalizeNextInternalURL(configuration.NextInternalURL)
	for name, target := range map[string]*bool{
		"DOSSIER_GO_STANDALONE":              &configuration.Standalone,
		"DOSSIER_GO_RETENTION":               &configuration.Retention,
		"DOSSIER_GO_PDF_READ":                &configuration.PDFRead,
		"DOSSIER_GO_BASE_PDF":                &configuration.BasePDF,
		"DOSSIER_GO_PDF_ARCHIVE":             &configuration.PDFArchive,
		"DOSSIER_GO_RESUME_SETTINGS":         &configuration.ResumeSettings,
		"DOSSIER_GO_RESUME_SECTIONS":         &configuration.ResumeSections,
		"DOSSIER_GO_THEME_LIBRARY":           &configuration.ThemeLibrary,
		"DOSSIER_GO_DRAFT_APPEARANCE":        &configuration.DraftAppearance,
		"DOSSIER_GO_DRAFT_SECTIONS":          &configuration.DraftSections,
		"DOSSIER_GO_DRAFT_SECTION_ADDITIONS": &configuration.DraftSectionAdditions,
		"DOSSIER_GO_DRAFT_CUSTOM_SECTIONS":   &configuration.DraftCustomSections,
		"DOSSIER_GO_DRAFT_CUSTOM_ITEMS":      &configuration.DraftCustomItems,
		"DOSSIER_GO_DRAFT_ENTRIES":           &configuration.DraftEntries,
		"DOSSIER_GO_DRAFT_PROFILE_PULL":      &configuration.DraftProfilePull,
		"DOSSIER_GO_DRAFT_HEADER":            &configuration.DraftHeader,
		"DOSSIER_GO_SENT_COPY_EDITS":         &configuration.SentCopyEdits,
		"DOSSIER_GO_SENT_ENTRIES":            &configuration.SentEntries,
		"DOSSIER_GO_SENT_CUSTOM_SECTIONS":    &configuration.SentCustomSections,
		"DOSSIER_GO_SENT_CUSTOM_ITEMS":       &configuration.SentCustomItems,
		"DOSSIER_GO_SENT_ENTRY_SKILLS":       &configuration.SentEntrySkills,
		"DOSSIER_GO_SENT_SECTIONS":           &configuration.SentSections,
		"DOSSIER_GO_WRITING_SETTINGS":        &configuration.WritingSettings,
		"DOSSIER_GO_WRITING_GUIDANCE":        &configuration.WritingGuidance,
		"DOSSIER_GO_SENT_PROFILE_PULL":       &configuration.SentProfilePull,
		"DOSSIER_GO_SENT_PROFILE_SYNC":       &configuration.SentProfileSync,
		"DOSSIER_GO_SENT_PROFILE_PUSH":       &configuration.SentProfilePush,
		"DOSSIER_GO_DRAFT_ENTRY_DETAILS":     &configuration.DraftEntryDetails,
		"DOSSIER_GO_DRAFT_ENTRY_SKILLS":      &configuration.DraftEntrySkills,
		"DOSSIER_GO_DRAFT_PROFILE_SYNC":      &configuration.DraftProfileSync,
		"DOSSIER_GO_DRAFT_PROFILE_PUSH":      &configuration.DraftProfilePush,
		"DOSSIER_GO_DRAFT_PARTS":             &configuration.DraftParts,
		"DOSSIER_GO_UNDO_REWRITE":            &configuration.UndoRewrite,
		"DOSSIER_GO_DOCUMENT_RESTORE":        &configuration.DocumentRestore,
		"DOSSIER_GO_DOCUMENT_CHAT":           &configuration.DocumentChat,
		"DOSSIER_GO_TARGETED_REFINEMENT":     &configuration.TargetedRefinement,
		"DOSSIER_GO_EMAIL_REFINEMENT":        &configuration.EmailRefinement,
		"DOSSIER_GO_EMAIL_WRITING":           &configuration.EmailWriting,
		"DOSSIER_GO_UNDO_EMAIL_REWRITE":      &configuration.UndoEmailRewrite,
		"DOSSIER_GO_DOCUMENT_QUESTIONS":      &configuration.DocumentQuestions,
		"DOSSIER_GO_DOCUMENT_SET_REFINEMENT": &configuration.DocumentSetRefinement,
		"DOSSIER_GO_POSTING_REPLY":           &configuration.PostingReply,
		"DOSSIER_GO_MESSAGE_DRAFTS":          &configuration.MessageDrafts,
		"DOSSIER_GO_MESSAGE_WRITING":         &configuration.MessageWriting,
		"DOSSIER_GO_REQUIREMENTS":            &configuration.Requirements,
		"DOSSIER_GO_INTERVIEW_DATE":          &configuration.InterviewDate,
		"DOSSIER_GO_PDF_STYLES":              &configuration.PDFStyles,
		"DOSSIER_GO_POSITIONS":               &configuration.Positions,
		"DOSSIER_GO_POSITION_UNSAVE":         &configuration.PositionUnsave,
		"DOSSIER_GO_WEB_APPLICATIONS":        &configuration.WebApplications,
		"DOSSIER_GO_POSITION_SEARCH":         &configuration.PositionSearch,
		"DOSSIER_GO_PORTAL_PAGES":            &configuration.PortalPages,
		"DOSSIER_GO_POSITION_SCORE":          &configuration.PositionScore,
		"DOSSIER_GO_POSITION_STATUS":         &configuration.PositionStatus,
		"DOSSIER_GO_REGENERATION_STATUS":     &configuration.RegenerationStatus,
		"DOSSIER_GO_DOCUMENT_AI_STATUS":      &configuration.DocumentAIStatus,
		"DOSSIER_GO_DOCUMENT_AI_LOOKUP":      &configuration.DocumentAILookup,
		"DOSSIER_GO_WEB_DOCUMENT_AI":         &configuration.WebDocumentAI,
		"DOSSIER_GO_ACTIVITY":                &configuration.Activity,
		"DOSSIER_GO_NOTE_UNDO":               &configuration.NoteUndo,
		"DOSSIER_GO_INTERVIEW_PREP":          &configuration.InterviewPrep,
		"DOSSIER_GO_INTERVIEW_PREPARATION":   &configuration.InterviewPreparation,
		"DOSSIER_GO_PROFILE_EXPERIENCE":      &configuration.ProfileExperience,
		"DOSSIER_GO_EXPERIENCE_MANAGE":       &configuration.ExperienceManage,
		"DOSSIER_GO_PROFILE_PROJECTS":        &configuration.ProfileProjects,
		"DOSSIER_GO_PROFILE_EDUCATION":       &configuration.ProfileEducation,
		"DOSSIER_GO_PROFILE_CERTIFICATIONS":  &configuration.ProfileCertifications,
		"DOSSIER_GO_PROFILE_PUBLICATIONS":    &configuration.ProfilePublications,
		"DOSSIER_GO_PROFILE_CUSTOM_SECTIONS": &configuration.ProfileCustomSections,
		"DOSSIER_GO_CUSTOM_SECTION_FORMAT":   &configuration.CustomSectionFormat,
		"DOSSIER_GO_PROFILE_REFERENCES":      &configuration.ProfileReferences,
		"DOSSIER_GO_PROFILE_ENTRY_ORDER":     &configuration.ProfileEntryOrder,
		"DOSSIER_GO_PROFILE_ASKED_SKILLS":    &configuration.ProfileAskedSkills,
		"DOSSIER_GO_PROFILE_TARGET":          &configuration.ProfileTarget,
		"DOSSIER_GO_PROFILE_MANAGEMENT":      &configuration.ProfileManagement,
		"DOSSIER_GO_PROFILE_DELETION":        &configuration.ProfileDeletion,
		"DOSSIER_GO_WORKSPACE_FACTS":         &configuration.WorkspaceFacts,
		"DOSSIER_GO_WORKSPACE_PREFERENCES":   &configuration.WorkspacePreferences,
		"DOSSIER_GO_WORKSPACE_AGENT":         &configuration.WorkspaceAgent,
		"DOSSIER_GO_WORKSPACE_APPLICATIONS":  &configuration.WorkspaceApplications,
		"DOSSIER_GO_WORKSPACE_STARTUPS":      &configuration.WorkspaceStartups,
		"DOSSIER_GO_WORKSPACE_GAP":           &configuration.WorkspaceGap,
		"DOSSIER_GO_WORKSPACE_POSTINGS":      &configuration.WorkspacePostings,
		"DOSSIER_GO_WORKSPACE_JUMP":          &configuration.WorkspaceJump,
		"DOSSIER_GO_WORKSPACE_DELETION":      &configuration.WorkspaceDeletion,
		"DOSSIER_GO_MATCH_SKILLS":            &configuration.MatchSkills,
		"DOSSIER_GO_APPLICATION_DETAILS":     &configuration.ApplicationDetails,
		"DOSSIER_GO_AGENT_REVIEW":            &configuration.AgentReview,
		"DOSSIER_GO_AGENT_DECISIONS":         &configuration.AgentDecisions,
		"DOSSIER_GO_AGENT_DOCUMENTS":         &configuration.AgentDocuments,
		"DOSSIER_GO_AGENT_PREPARE":           &configuration.AgentPrepare,
		"DOSSIER_GO_PROFILE_SKILLS":          &configuration.ProfileSkills,
		"DOSSIER_GO_PROFILE_BASICS":          &configuration.ProfileBasics,
		"DOSSIER_GO_PROFILE_PHOTO":           &configuration.ProfilePhoto,
		"DOSSIER_GO_PROFILE_LANGUAGES":       &configuration.ProfileLanguages,
		"DOSSIER_GO_GMAIL_READ":              &configuration.GmailRead,
		"DOSSIER_GO_INBOX_MANAGE":            &configuration.InboxManage,
		"DOSSIER_GO_INBOX_MOVE":              &configuration.InboxMove,
		"DOSSIER_GO_GMAIL_DRAFTS":            &configuration.GmailDrafts,
		"DOSSIER_GO_GMAIL_REPLY":             &configuration.GmailReply,
		"DOSSIER_GO_GMAIL_DELIVERY":          &configuration.GmailDelivery,
		"DOSSIER_GO_GMAIL_STATUS":            &configuration.GmailStatus,
		"DOSSIER_GO_CALENDAR_READ":           &configuration.CalendarRead,
		"DOSSIER_GO_CALENDAR_CREATE":         &configuration.CalendarCreate,
		"DOSSIER_GO_CALENDAR_CHANGE":         &configuration.CalendarChange,

		"DOSSIER_GO_NOTIFICATION_PREFERENCES": &configuration.NotificationPreferences,
		"DOSSIER_GO_NOTIFICATION_CHANNELS":    &configuration.NotificationChannels,
		"DOSSIER_GO_NOTIFICATION_TESTS":       &configuration.NotificationTests,
		"DOSSIER_GO_NOTIFICATION_DELIVERY":    &configuration.NotificationDelivery,
		"DOSSIER_GO_NOTIFICATION_RETENTION":   &configuration.NotificationRetention,
		"DOSSIER_GO_NOTIFICATION_REMINDERS":   &configuration.NotificationReminders,
		"DOSSIER_GO_NOTIFICATION_LOG":         &configuration.NotificationLog,
		"DOSSIER_GO_WEBHOOK_KEYS":             &configuration.WebhookKeys,
	} {
		if *target, err = boolValue(getenv(name)); err != nil {
			problems = append(problems, err.Error())
		}
	}
	configuration.IndependentDocumentAI = configuration.Standalone && configuration.GoDocumentAI && configuration.GoRegenerationEnabled
	configuration.IndependentProfileTranslation = configuration.Standalone && profileTranslationFlag && configuration.GoRegenerationEnabled
	configuration.GoPortalWorker = configuration.Standalone && portalWorkerFlag
	configuration.GoScoreWorker = configuration.Standalone && scoreWorkerFlag && configuration.GoRegenerationEnabled
	if urlErr != nil {
		problems = append(problems, urlErr.Error())
	} else {
		configuration.NextInternalURL = normalizedInternalURL
	}
	if (configuration.TLSCert == "") != (configuration.TLSKey == "") {
		problems = append(problems, "configure both DOSSIER_GO_TLS_CERT and DOSSIER_GO_TLS_KEY")
	}
	if !configuration.Standalone && (configuration.FlutterDir != "" || configuration.SourceArchive != "") {
		problems = append(problems, "serving Flutter or the source archive requires DOSSIER_GO_STANDALONE")
	}
	if configuration.NotificationTests && !configuration.NotificationChannels {
		problems = append(problems, "DOSSIER_GO_NOTIFICATION_TESTS requires DOSSIER_GO_NOTIFICATION_CHANNELS")
	}
	if configuration.NotificationDelivery && !configuration.Standalone {
		problems = append(problems, "DOSSIER_GO_NOTIFICATION_DELIVERY requires standalone mode")
	}
	if configuration.NotificationRetention && !configuration.Standalone {
		problems = append(problems, "DOSSIER_GO_NOTIFICATION_RETENTION requires standalone mode")
	}
	if configuration.NotificationReminders && !configuration.Standalone {
		problems = append(problems, "DOSSIER_GO_NOTIFICATION_REMINDERS requires standalone mode")
	}
	if configuration.NotificationTests || configuration.NotificationDelivery {
		configuration.NotificationTargets = map[string]bool{}
		for _, entry := range strings.Split(getenv("DOSSIER_GO_NOTIFICATION_TARGETS"), ",") {
			kind, address, _ := strings.Cut(strings.TrimSpace(entry), "=")
			u, err := url.Parse(address)
			if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" ||
				address != u.Scheme+"://"+u.Host || strings.HasSuffix(u.Host, ":") || strings.ContainsAny(u.Host, "*%\\") ||
				!((kind == "EMAIL" && u.Scheme == "smtp" && u.Port() != "") || ((kind == "WEBHOOK" || kind == "NTFY") && u.Scheme == "https")) {
				problems = append(problems, "DOSSIER_GO_NOTIFICATION_TARGETS requires comma-separated WEBHOOK=https://host, NTFY=https://host or EMAIL=smtp://host:port entries")
				break
			}
			if p := u.Port(); p != "" {
				n, err := strconv.Atoi(p)
				if err != nil || n < 1 || n > 65535 {
					problems = append(problems, "invalid notification destination port")
					break
				}
			}
			configuration.NotificationTargets[kind+"="+strings.ToLower(address)] = true
		}
	}
	if configuration.NotificationChannels && (!configuration.Standalone || configuration.FlutterDir == "") {
		problems = append(problems, "DOSSIER_GO_NOTIFICATION_CHANNELS requires standalone mode and Flutter Web")
	}
	if configuration.NotificationLog && (!configuration.Standalone || configuration.FlutterDir == "") {
		problems = append(problems, "DOSSIER_GO_NOTIFICATION_LOG requires standalone mode and Flutter Web")
	}
	if configuration.WebhookKeys && !configuration.NotificationPreferences {
		problems = append(problems, "DOSSIER_GO_WEBHOOK_KEYS requires DOSSIER_GO_NOTIFICATION_PREFERENCES")
	}
	if configuration.NotificationPreferences && (!configuration.Standalone || configuration.FlutterDir == "") {
		problems = append(problems, "DOSSIER_GO_NOTIFICATION_PREFERENCES requires standalone mode and Flutter Web")
	}
	if configuration.WritingGuidance && (!configuration.Standalone || configuration.FlutterDir == "") {
		problems = append(problems, "DOSSIER_GO_WRITING_GUIDANCE requires standalone mode and Flutter Web")
	}
	if configuration.WritingSettings && (!configuration.Standalone || configuration.FlutterDir == "") {
		problems = append(problems, "DOSSIER_GO_WRITING_SETTINGS requires standalone mode and Flutter Web")
	}
	if configuration.Retention && !configuration.Standalone {
		problems = append(problems, "DOSSIER_GO_RETENTION requires standalone mode")
	}
	if portalWorkerFlag && !configuration.GoPortalWorker {
		problems = append(problems, "DOSSIER_GO_PORTAL_WORKER requires standalone mode")
	}
	if configuration.PortalPages && (!configuration.GoPortalWorker || !configuration.Positions || !configuration.PositionStatus || !configuration.PositionSearch) {
		problems = append(problems, "DOSSIER_GO_PORTAL_PAGES requires standalone portal execution, positions, search and status")
	}
	if scoreWorkerFlag && !configuration.GoScoreWorker {
		problems = append(problems, "DOSSIER_GO_POSITION_SCORE_WORKER requires standalone mode and DOSSIER_GO_REGENERATION_ENABLED")
	}
	if configuration.DocumentRegeneration && (!configuration.Standalone || !configuration.GoRegenerationEnabled) {
		problems = append(problems, "DOSSIER_GO_DOCUMENT_REGENERATION requires standalone mode and DOSSIER_GO_REGENERATION_ENABLED")
	}
	if configuration.RegenerationStatus && !configuration.Standalone {
		problems = append(problems, "DOSSIER_GO_REGENERATION_STATUS requires standalone mode")
	}
	if configuration.DocumentAIStatus && !configuration.Standalone {
		problems = append(problems, "DOSSIER_GO_DOCUMENT_AI_STATUS requires standalone mode")
	}
	if configuration.DocumentAILookup && (!configuration.Standalone || !configuration.DocumentAIStatus && !configuration.IndependentDocumentAI) {
		problems = append(problems, "DOSSIER_GO_DOCUMENT_AI_LOOKUP requires standalone document AI or DOSSIER_GO_DOCUMENT_AI_STATUS")
	}
	if configuration.WebDocumentAI && (!configuration.Standalone || !configuration.DocumentAILookup || configuration.FlutterDir == "") {
		problems = append(problems, "DOSSIER_GO_WEB_DOCUMENT_AI requires standalone Flutter Web and DOSSIER_GO_DOCUMENT_AI_LOOKUP")
	}
	if configuration.PDFChromium != "" && (!configuration.Standalone || !configuration.PDFRead) {
		problems = append(problems, "DOSSIER_GO_PDF_CHROMIUM requires standalone mode and DOSSIER_GO_PDF_READ")
	}
	if configuration.BasePDF && (!configuration.Standalone || !configuration.PDFRead || configuration.PDFChromium == "") {
		problems = append(problems, "DOSSIER_GO_BASE_PDF requires standalone PDF read and Chromium")
	}
	if configuration.PDFArchive && (!configuration.Standalone || !configuration.PDFRead || configuration.PDFChromium == "") {
		problems = append(problems, "DOSSIER_GO_PDF_ARCHIVE requires standalone PDF read and Chromium")
	}
	if configuration.ResumeSections && !configuration.Standalone {
		problems = append(problems, "DOSSIER_GO_RESUME_SECTIONS requires standalone mode")
	}
	if configuration.ThemeLibrary && !configuration.Standalone {
		problems = append(problems, "DOSSIER_GO_THEME_LIBRARY requires standalone mode")
	}
	if configuration.CustomSectionFormat && (!configuration.Standalone || !configuration.ProfileCustomSections) {
		problems = append(problems, "DOSSIER_GO_CUSTOM_SECTION_FORMAT requires standalone mode and DOSSIER_GO_PROFILE_CUSTOM_SECTIONS")
	}
	if configuration.DraftSections && !configuration.Standalone {
		problems = append(problems, "DOSSIER_GO_DRAFT_SECTIONS requires standalone mode")
	}
	if configuration.SentCopyEdits && (!configuration.Standalone || !configuration.GoDocumentWrites) {
		problems = append(problems, "DOSSIER_GO_SENT_COPY_EDITS requires standalone mode and document writes")
	}
	if (configuration.SentEntries || configuration.SentProfilePull || configuration.SentProfilePush || configuration.SentProfileSync ||
		configuration.SentCustomSections || configuration.SentCustomItems || configuration.SentEntrySkills || configuration.SentSections) && !configuration.SentCopyEdits {
		problems = append(problems, "sent résumé entries, custom sections and profile operations require DOSSIER_GO_SENT_COPY_EDITS")
	}
	if (configuration.DraftEntrySkills || configuration.DraftProfileSync || configuration.DraftEntryDetails || configuration.DraftHeader || configuration.DraftEntries || configuration.DraftProfilePull || configuration.DraftProfilePush) && (!configuration.Standalone || !configuration.GoDocumentWrites || !configuration.DraftSections) {
		problems = append(problems, "draft headers, entries and profile synchronization require standalone draft sections and document writes")
	}
	if configuration.DraftCustomItems && (!configuration.Standalone || !configuration.GoDocumentWrites || !configuration.DraftSections) {
		problems = append(problems, "DOSSIER_GO_DRAFT_CUSTOM_ITEMS requires standalone draft sections and document writes")
	}
	if configuration.DraftCustomSections && (!configuration.Standalone || !configuration.GoDocumentWrites || !configuration.DraftSections) {
		problems = append(problems, "DOSSIER_GO_DRAFT_CUSTOM_SECTIONS requires standalone draft sections and document writes")
	}
	if configuration.DraftSectionAdditions && (!configuration.Standalone || !configuration.GoDocumentWrites || !configuration.DraftSections) {
		problems = append(problems, "DOSSIER_GO_DRAFT_SECTION_ADDITIONS requires standalone draft sections and document writes")
	}
	if configuration.DraftParts && (!configuration.Standalone || !configuration.GoDocumentWrites) {
		problems = append(problems, "DOSSIER_GO_DRAFT_PARTS requires standalone mode and DOSSIER_GO_DOCUMENT_WRITES")
	}
	if configuration.UndoRewrite && (!configuration.Standalone || !configuration.GoDocumentWrites) {
		problems = append(problems, "DOSSIER_GO_UNDO_REWRITE requires standalone mode and DOSSIER_GO_DOCUMENT_WRITES")
	}
	if configuration.DocumentRestore && (!configuration.Standalone || !configuration.GoDocumentWrites) {
		problems = append(problems, "DOSSIER_GO_DOCUMENT_RESTORE requires standalone mode and DOSSIER_GO_DOCUMENT_WRITES")
	}
	if configuration.DocumentChat && !configuration.Standalone {
		problems = append(problems, "DOSSIER_GO_DOCUMENT_CHAT requires standalone mode")
	}
	if configuration.DocumentQuestions && (!configuration.DocumentChat || !configuration.IndependentDocumentAI || !configuration.DocumentAILookup) {
		problems = append(problems, "DOSSIER_GO_DOCUMENT_QUESTIONS requires standalone document AI, chat and receipt lookup")
	}
	if configuration.Requirements && (!configuration.Standalone || !configuration.Activity || !configuration.DocumentAILookup) {
		problems = append(problems, "DOSSIER_GO_REQUIREMENTS requires standalone activity and document AI lookup")
	}
	if configuration.MessageWriting && (!configuration.MessageDrafts || !configuration.DocumentAILookup) {
		problems = append(problems, "DOSSIER_GO_MESSAGE_WRITING requires message drafts and document AI lookup")
	}
	if configuration.MessageDrafts && !configuration.Standalone {
		problems = append(problems, "DOSSIER_GO_MESSAGE_DRAFTS requires standalone mode")
	}
	if configuration.InterviewDate && !configuration.Standalone {
		problems = append(problems, "DOSSIER_GO_INTERVIEW_DATE requires standalone mode")
	}
	if configuration.PostingReply && !configuration.DocumentChat {
		problems = append(problems, "DOSSIER_GO_POSTING_REPLY requires standalone document chat")
	}
	if configuration.TargetedRefinement && (!configuration.DocumentChat || !configuration.IndependentDocumentAI) {
		problems = append(problems, "DOSSIER_GO_TARGETED_REFINEMENT requires standalone document AI and DOSSIER_GO_DOCUMENT_CHAT")
	}
	if configuration.EmailRefinement && (!configuration.DocumentChat || !configuration.DocumentAILookup) {
		problems = append(problems, "DOSSIER_GO_EMAIL_REFINEMENT requires standalone document chat and AI receipt lookup")
	}
	if configuration.InterviewPreparation && (!configuration.Activity || !configuration.InterviewPrep || !configuration.DocumentAILookup) {
		problems = append(problems, "DOSSIER_GO_INTERVIEW_PREPARATION requires activity, interview prep and document AI lookup")
	}
	if configuration.DocumentSetRefinement && (!configuration.EmailRefinement || !configuration.GoDocumentWrites) {
		problems = append(problems, "DOSSIER_GO_DOCUMENT_SET_REFINEMENT requires email refinement and document writes")
	}
	if configuration.EmailWriting && !configuration.DocumentAILookup {
		problems = append(problems, "DOSSIER_GO_EMAIL_WRITING requires standalone document AI receipt lookup")
	}
	if configuration.UndoEmailRewrite && (!configuration.EmailWriting || !configuration.GoDocumentWrites) {
		problems = append(problems, "DOSSIER_GO_UNDO_EMAIL_REWRITE requires email writing and document writes")
	}
	if configuration.DraftAppearance && !configuration.Standalone {
		problems = append(problems, "DOSSIER_GO_DRAFT_APPEARANCE requires standalone mode")
	}
	if configuration.ResumeSettings && !configuration.Standalone {
		problems = append(problems, "DOSSIER_GO_RESUME_SETTINGS requires standalone mode")
	}
	if configuration.PDFStyles && !configuration.Standalone {
		problems = append(problems, "DOSSIER_GO_PDF_STYLES requires standalone mode")
	}
	if configuration.GmailStatus && (!configuration.Standalone || !configuration.GmailRead) {
		problems = append(problems, "DOSSIER_GO_GMAIL_STATUS requires standalone mode and Gmail read")
	}
	if configuration.PositionStatus && (!configuration.Standalone || !configuration.Positions) {
		problems = append(problems, "DOSSIER_GO_POSITION_STATUS requires standalone mode and positions")
	}
	if configuration.AgentDecisions && (!configuration.Standalone || !configuration.AgentReview || !configuration.AgentDocuments) {
		problems = append(problems, "DOSSIER_GO_AGENT_DECISIONS requires standalone mode, agent review and agent documents")
	}
	if dir := configuration.RetentionDataDir; dir != "" && (!configuration.Retention || !filepath.IsAbs(dir) || filepath.Dir(filepath.Clean(dir)) == filepath.Clean(dir)) {
		problems = append(problems, "DOSSIER_GO_RETENTION_DATA_DIR requires retention and an absolute private data directory")
	}
	if configuration.Standalone {
		configuration.RequireTLS = true
		if configuration.NextInternalURL != "" {
			problems = append(problems, "standalone mode requires an empty DOSSIER_NEXT_INTERNAL_URL")
		}
		if configuration.TLSCert == "" && !configuration.TrustProxy {
			problems = append(problems, "standalone mode requires a TLS certificate or a trusted HTTPS proxy")
		}
	}
	if configuration.PairingTTL, err = durationValue(getenv("DOSSIER_GO_PAIRING_TTL"), configuration.PairingTTL); err != nil {
		problems = append(problems, err.Error())
	}
	if configuration.DeviceTokenTTL, err = durationValue(getenv("DOSSIER_GO_DEVICE_TTL"), configuration.DeviceTokenTTL); err != nil {
		problems = append(problems, err.Error())
	}
	if configuration.PairingTTL < 30*time.Second || configuration.PairingTTL > 15*time.Minute {
		problems = append(problems, "DOSSIER_GO_PAIRING_TTL must be between 30s and 15m")
	}
	if configuration.DeviceTokenTTL < time.Hour || configuration.DeviceTokenTTL > 365*24*time.Hour {
		problems = append(problems, "DOSSIER_GO_DEVICE_TTL must be between 1h and 8760h")
	}
	if len(problems) > 0 {
		return Config{}, fmt.Errorf("invalid environment: %s", strings.Join(problems, "; "))
	}
	return configuration, nil
}

var errInvalidNextInternalURL = errors.New(
	"DOSSIER_NEXT_INTERNAL_URL must be an absolute HTTP(S) origin without userinfo, query, fragment, or a non-root path",
)

// NormalizeNextInternalURL validates the only upstream origin the public
// regeneration adapter may call. Plain HTTP is restricted to explicit loopback
// hosts so enabling the adapter cannot silently send device credentials over an
// unencrypted remote connection.
func NormalizeNextInternalURL(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", errInvalidNextInternalURL
	}
	scheme := strings.ToLower(parsed.Scheme)
	hostname := parsed.Hostname()
	if !parsed.IsAbs() || parsed.Opaque != "" {
		return "", errInvalidNextInternalURL
	}
	if parsed.Host == "" || hostname == "" {
		return "", errInvalidNextInternalURL
	}
	if parsed.User != nil {
		return "", errInvalidNextInternalURL
	}
	if parsed.RawQuery != "" || parsed.ForceQuery {
		return "", errInvalidNextInternalURL
	}
	hasFragment := parsed.Fragment != "" || parsed.RawFragment != ""
	if hasFragment || strings.Contains(raw, "#") {
		return "", errInvalidNextInternalURL
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return "", errInvalidNextInternalURL
	}
	supportedScheme := scheme == "http" || scheme == "https"
	if !supportedScheme {
		return "", errInvalidNextInternalURL
	}
	loopback := strings.EqualFold(hostname, "localhost")
	switch hostname {
	case "127.0.0.1", "::1":
		loopback = true
	}
	if scheme == "http" && !loopback {
		return "", errInvalidNextInternalURL
	}
	parsed.Scheme = scheme
	return parsed.String(), nil
}

func valueOr(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func boolValue(value string) (bool, error) {
	if value == "" {
		return false, nil
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("invalid boolean %q", value)
	}
	return parsed, nil
}

func durationValue(value string, fallback time.Duration) (time.Duration, error) {
	if value == "" {
		return fallback, nil
	}
	parsed, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q", value)
	}
	return parsed, nil
}
