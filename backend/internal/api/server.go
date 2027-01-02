package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/config"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/jobs"
	"github.com/FNXDOOM/vitae/backend/internal/jobsearch"
	"github.com/FNXDOOM/vitae/backend/internal/notification"
	"github.com/FNXDOOM/vitae/backend/internal/pdf"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

// Store is the persistence boundary consumed by the HTTP API.
type Store interface {
	BeginLogin(context.Context, string, string, time.Time) (time.Duration, func() error, error)
	StartWebSession(context.Context, string, time.Time, time.Time) error
	WebSessionActive(context.Context, string, time.Time) (bool, error)
	WritingSettings(context.Context, string, string, *domain.WritingEdit, time.Time) (domain.WritingSettings, bool, error)
	NotificationTest(context.Context, string, string, string, domain.WebhookReview, map[string]bool, store.SendNotification, time.Time) (string, bool, error)
	NotificationChannels(context.Context, string, string, string, domain.JSONObject, time.Time) (domain.ChannelList, bool, error)
	NotificationLog(context.Context, string, time.Time) (domain.NotificationLog, error)
	WebhookKey(context.Context, string, string, string, domain.WebhookReview, bool, time.Time) (string, bool, error)
	NotificationPreferences(context.Context, string, string, *domain.NotificationEdit, time.Time) (domain.NotificationPreferences, bool, error)
	WritingGuidance(context.Context, string, string, []domain.GuidanceItem, *domain.GuidanceEdit, time.Time) (domain.WritingGuidance, bool, error)
	EndWebSession(context.Context, string) error
	Ping(ctx context.Context) error
	ListProfiles(ctx context.Context, now time.Time) ([]domain.Profile, error)
	Dashboard(ctx context.Context, profile string, now time.Time) (domain.Dashboard, error)
	ListApplications(ctx context.Context, filter domain.ApplicationFilter) (domain.ApplicationPage, error)
	Positions(ctx context.Context, profile, after string, saved bool) ([]domain.Position, error)
	PositionScoreStatus(context.Context, string, string, string, time.Time) (domain.ScoreStatus, error)
	StartMobilePositionScore(context.Context, store.MobileScoreCommand, time.Time) (store.ScoreResult, error)
	PortalSearchStatus(context.Context, string, string, string, time.Time) (domain.SearchStatus, error)
	StartPortalSearch(context.Context, jobsearch.Command, time.Time) (jobsearch.SearchResult, error)
	SetPositionSaved(ctx context.Context, token, profile, id string, revision, now time.Time, saved bool) error
	RememberListView(ctx context.Context, view, sort string, status *string, now time.Time) error
	ReorderBoard(ctx context.Context, status domain.Status, ids []string) error
	GetApplication(ctx context.Context, id, profileID string) (domain.Application, error)
	AgentDrafts(context.Context, string, string) ([]domain.AgentDraft, error)
	DecideAgentDraft(context.Context, string, domain.AgentDecision, time.Time) (bool, error)
	AgentCandidates(context.Context, string, string) ([]domain.AgentCandidate, error)
	AgentDocuments(context.Context, string, string) (domain.AgentDocuments, error)
	Activity(context.Context, string, string, time.Time, bool, string) (domain.Activity, error)
	ProfileExperience(context.Context, string, string) (domain.ExperiencePage, error)
	ResumeEntries(context.Context, domain.EntryKind, string, string) (domain.ResumeEntryPage, error)
	ProfileReferences(context.Context, string, string) (domain.ReferencePage, error)
	ProfileTarget(context.Context, string) (domain.ProfileTarget, error)
	ResumeSettings(context.Context, string, string, time.Time) (domain.ResumeSettings, error)
	ThemeLibrary(context.Context, string, string, time.Time) (store.ThemeLibrary, error)
	ChangeTheme(context.Context, string, string, string, domain.JSONObject, time.Time) (bool, error)
	DraftAppearance(context.Context, string, string, string, time.Time) (domain.DraftAppearance, error)
	ApplicationMessage(context.Context, string, string, string, time.Time) (domain.ApplicationMessage, error)
	SetInterviewDate(context.Context, string, string, string, string, domain.InterviewDateChange, time.Time) (bool, error)
	ChangeApplicationMessage(context.Context, string, string, string, string, domain.MessageDraftChange, time.Time) (bool, error)
	DraftSections(context.Context, string, string, string, time.Time) (domain.DraftSections, error)
	DraftSectionAdditions(context.Context, string, string, string, string, *domain.DraftSectionAddition, time.Time, store.ProfileUnitFormatter, domain.SectionOperation) (domain.DraftSectionChoices, bool, error)
	ChangeDraftSections(context.Context, string, string, string, string, domain.ResumeSectionEdit, time.Time) (bool, error)
	SentSections(context.Context, string, string, string, string, *domain.ResumeSectionEdit, time.Time) (domain.DraftSections, bool, error)
	ChangeDraftAppearance(context.Context, string, string, string, string, domain.DraftAppearanceEdit, time.Time) (bool, error)
	ResumeSections(context.Context, string, string, time.Time) (domain.ResumeSections, error)
	ChangeResumeSections(context.Context, string, string, string, domain.ResumeSectionEdit, time.Time) (bool, error)
	ChangeResumeSettings(context.Context, string, string, string, domain.ResumeSettingsEdit, time.Time) (bool, error)
	ProfileManagement(context.Context, string) (domain.ProfileManagement, error)
	Workspace(context.Context, domain.WorkspaceScope, time.Time) (map[string]any, error)
	ChangeWorkspace(context.Context, domain.WorkspaceScope, string, string, map[string]any, time.Time) (bool, error)
	ManageProfile(context.Context, string, string, string, domain.ProfileCommand, time.Time) (string, bool, error)
	BeginProfileTranslation(context.Context, store.TranslationCommand, time.Time) (store.TranslationReceipt, error)
	ProfileTranslationStatus(context.Context, string, string, string, time.Time) (store.TranslationStatus, error)
	ChangeProfileTarget(context.Context, string, string, string, domain.ProfileTargetEdit, time.Time) (bool, error)
	ProfileAskedSkills(context.Context, string, time.Time) (domain.AskedSkills, error)
	ChangeAskedSkill(context.Context, string, string, string, domain.AskedSkillEdit, time.Time) (bool, error)
	ProfileEntryOrder(context.Context, string, domain.EntryKind) (domain.EntryOrder, error)
	ChangeEntryOrder(context.Context, string, string, string, domain.EntryOrderEdit, time.Time) (bool, error)
	ChangeReference(context.Context, domain.ReferenceWrite) (string, bool, error)
	CustomSections(context.Context, string) ([]domain.CustomHeading, error)
	CustomSection(context.Context, string, string) (domain.CustomSection, error)
	ChangeCustomSection(context.Context, domain.CustomWrite) (string, bool, error)
	CustomFormatPreview(context.Context, string, string, string, time.Time) (domain.CustomFormatPreview, error)
	ChangeCustomFormat(context.Context, string, string, string, domain.CustomFormatEdit, time.Time) (bool, error)
	ChangeResumeEntry(context.Context, domain.ResumeEntryWrite) (string, bool, error)
	ProfileEntries(context.Context, domain.EntryKind, string, string, bool) (domain.ProfileEntryPage, error)
	ChangeProfileEntry(context.Context, domain.EntryKind, string, string, string, domain.ProfileEntryCommand, time.Time) (string, bool, error)
	ChangeExperience(context.Context, string, string, string, domain.ExperienceEdit, time.Time) (bool, error)
	ExperienceDetails(context.Context, string, string, bool) (domain.ExperienceDetails, error)
	ManageExperience(context.Context, string, string, string, domain.ExperienceCommand, time.Time) (string, bool, error)
	SkillRoles(context.Context, string, string) ([]domain.SkillRole, error)
	ProfileSkills(context.Context, string) (domain.ProfileSkills, error)
	ProfileBasics(context.Context, string) (domain.ProfileBasics, error)
	ProfileLanguages(context.Context, string) (domain.ProfileLanguages, error)
	ChangeLanguage(context.Context, string, string, string, domain.LanguageEdit, time.Time) (bool, error)
	ProfilePhoto(context.Context, string) (domain.ProfilePhoto, error)
	ChangeProfilePhoto(context.Context, string, string, string, domain.PhotoEdit, time.Time) (bool, error)
	ChangeProfileBasics(context.Context, string, string, string, domain.BasicsEdit, time.Time) (bool, error)
	ProfileSkillOrder(context.Context, string) (domain.SkillOrder, error)
	ChangeSkillOrder(context.Context, string, string, string, domain.SkillOrderEdit, time.Time) (bool, error)
	ChangeProfileSkill(context.Context, string, string, string, domain.SkillEdit, time.Time) (bool, error)
	InboxMessages(context.Context, string, string, string, bool, time.Time) ([]domain.InboxMessage, error)
	SavedMailHeaders(context.Context, string, string, string, time.Time) ([]domain.SavedMailHeader, error)
	PDFStyles(context.Context, string, string, string, time.Time) (domain.PDFStyles, error)
	RenderPDF(context.Context, store.PDFRequest, func() time.Time, func(context.Context, store.DocumentRenderContext) ([]byte, error)) (store.PDFDownload, error)
	RenderBasePDF(context.Context, string, string, func() time.Time, func(context.Context, []byte) ([]byte, error)) (store.PDFDownload, error)
	RenderPDFArchive(context.Context, string, string, func() time.Time, func(context.Context, []byte) ([]byte, error)) (store.PDFDownload, error)
	ReplyDraft(context.Context, string, string, string, *domain.ReplyEdit, time.Time) (*domain.ReplyDraft, error)
	MailSent(context.Context, string, string, string, string, bool, time.Time) (bool, error)
	ManageMessage(context.Context, string, string, string, domain.MailChange, time.Time) (bool, error)
	EditDetails(context.Context, string, string, string, string, domain.DetailEdit, time.Time) (bool, error)
	ChangeActivity(context.Context, string, string, string, string, domain.ActivityChange, time.Time) (bool, error)
	CreateTrackedApplication(ctx context.Context, input domain.TrackedApplication, now time.Time) (domain.Application, bool, error)
	ChangeApplicationStatus(ctx context.Context, input domain.StatusChangeInput) (domain.Application, error)
	ListDocuments(ctx context.Context, applicationID, profileID string) ([]domain.Document, error)
	GetDocument(ctx context.Context, applicationID, profileID string, kind domain.DocumentKind) (domain.Document, error)
	GetEditorDocument(context.Context, string, string, domain.DocumentKind, store.EditorOptions, time.Time) (domain.Document, store.DocumentEditor, error)
	DocumentMessages(context.Context, string, string, string, string, time.Time, bool) (store.DocumentChat, error)
	UndoMessage(context.Context, string, string, string, string, string, string, time.Time) (bool, error)
	PostingReply(context.Context, string, string, string, string, string, string, time.Time) (bool, error)
	ListDocumentVersions(ctx context.Context, applicationID, profileID string, kind domain.DocumentKind) ([]domain.DocumentVersion, error)
	GetDocumentVersion(ctx context.Context, scope domain.DocumentVersionScope) (domain.DocumentVersion, error)
	ChangeDocument(context.Context, string, domain.DocumentChangeRequest, time.Time) (bool, error)
	RestoreDocuments(context.Context, string, string, []domain.DocumentChangeRequest, time.Time) (bool, error)
	VerifyUnitRegeneration(ctx context.Context, scope domain.UnitRegenerationScope) error
	UnitRegenerationStatus(context.Context, domain.UnitRegenerationScope, time.Time) (domain.UnitRegenerationStatus, error)
	DocumentAIStatus(context.Context, domain.DocumentJobScope, time.Time) (string, error)
	DocumentAIReceipt(context.Context, domain.DocumentJobScope, string, time.Time) (store.DocumentStartResult, error)
	StartDocumentJob(context.Context, store.DocumentStartRequest) (store.DocumentStartResult, error)
	UnitRegenerationReplayOperation(ctx context.Context, key, tokenID string) (string, error)
	StartUnitRegeneration(context.Context, store.UnitStartRequest) (store.UnitStartResult, error)
	CreatePairing(ctx context.Context, pairing domain.Pairing) error
	PairingByID(ctx context.Context, id string) (domain.Pairing, error)
	ApprovePairing(ctx context.Context, id, codeHash string, now time.Time) (domain.Pairing, error)
	ConsumePairing(ctx context.Context, id, secretHash string, token domain.PersonalToken, now time.Time) (domain.Pairing, error)
	VerifyPersonalToken(ctx context.Context, tokenHash, fingerprint string, now time.Time) (domain.Identity, error)
	RevokePersonalToken(ctx context.Context, id string) error
	ListTokens(context.Context, string, time.Time) ([]domain.TokenSummary, error)
}

// Server is the versioned mobile and compatibility HTTP surface.
type Server struct {
	verifyPassword    func(string) bool
	loginSlots        chan struct{}
	archiveSlot       chan struct{}
	sendNotification  store.SendNotification
	sourceLicense     []byte
	store             Store
	auth              *auth.Authenticator
	config            config.Config
	logger            *slog.Logger
	now               func() time.Time
	limiter           *rateLimiter
	internalClient    *http.Client
	pdfRenderer       func(context.Context, []byte) ([]byte, error)
	unitWorker        *jobs.UnitWorker
	documentWorker    *jobs.UnitWorker
	translationWorker *jobs.UnitWorker
	scoreWorker       *jobs.UnitWorker
	portalWorker      *jobs.PortalWorker
	dispatchReady     chan struct{}
	startupStops      []func(context.Context) error
	stopNotifications func(context.Context) error
	handler           http.Handler
}

// Option configures an independently reversible server integration.
type Option func(*Server) error

// WithPDFHTMLRenderer injects a local offline HTML renderer. Without it,
// standalone pdf.export is not advertised or routed.
func WithPDFHTMLRenderer(renderer func(context.Context, []byte) ([]byte, error)) Option {
	return func(server *Server) error {
		if renderer != nil {
			server.pdfRenderer = func(ctx context.Context, html []byte) ([]byte, error) {
				body, err := renderer(ctx, html)
				if errors.Is(err, pdf.ErrPDFTooLarge) {
					return nil, store.ErrPDFTooLarge
				}
				return body, err
			}
		}
		return nil
	}
}

// WithUnitWorker enables independently executing Go unit jobs only when
// standalone regeneration and the real provider dispatcher are configured.
func WithUnitWorker(lifetime context.Context, worker *jobs.UnitWorker) Option {
	return func(server *Server) error {
		unitEnabled := server.config.Standalone && server.config.DocumentRegeneration && server.config.GoRegenerationEnabled
		documentEnabled := server.config.Standalone && server.config.IndependentDocumentAI
		translationEnabled := server.config.Standalone && server.config.IndependentProfileTranslation && server.config.ProfileManagement
		scoreEnabled := server.config.Standalone && server.config.GoScoreWorker && server.config.Positions && server.config.PositionScore
		if !unitEnabled && !documentEnabled && !translationEnabled && !scoreEnabled {
			return nil
		}
		if worker == nil {
			return fmt.Errorf("standalone generation requires the provider dispatcher")
		}
		if err := worker.StartWhenReady(lifetime, jobs.EnabledQueues{
			Units: unitEnabled, Documents: documentEnabled, Translations: translationEnabled, Scores: scoreEnabled,
		}, server.dispatchReady); err != nil {
			return err
		}
		server.startupStops = append(server.startupStops, worker.Stop)
		if unitEnabled {
			server.unitWorker = worker
		}
		if documentEnabled {
			server.documentWorker = worker
		}
		if translationEnabled {
			server.translationWorker = worker
		}
		if scoreEnabled {
			server.scoreWorker = worker
		}
		return nil
	}
}

func WithNotificationDelivery(lifetime context.Context) Option {
	return func(server *Server) error {
		if !server.config.Standalone || !server.config.NotificationDelivery {
			return nil
		}
		db, ok := server.store.(*store.Store)
		if !ok {
			return fmt.Errorf("notification delivery requires the standalone database")
		}
		stop, err := jobs.StartNotificationDelivery(lifetime, db, server.config.Secret, server.config.NotificationTargets, server.sendNotification, server.logger, server.dispatchReady)
		if err != nil {
			return fmt.Errorf("start notification delivery: %w", err)
		}
		server.stopNotifications = stop
		server.startupStops = append(server.startupStops, stop)
		return nil
	}
}

func (s *Server) StopNotificationDelivery(ctx context.Context) error {
	if s.stopNotifications == nil {
		return nil
	}
	return s.stopNotifications(ctx)
}

// WithPortalWorker enables only the configured native portal operations.
func WithPortalWorker(lifetime context.Context, worker *jobs.PortalWorker) Option {
	return func(server *Server) error {
		if !server.config.Standalone || !server.config.GoPortalWorker || !server.config.Positions || !server.config.PositionSearch {
			return nil
		}
		if worker == nil || !worker.SupportsPortalSearch() {
			return fmt.Errorf("standalone portal search requires its real provider adapter")
		}
		if err := worker.StartWhenReady(lifetime, server.config.PortalPages, server.dispatchReady); err != nil {
			return err
		}
		server.startupStops = append(server.startupStops, worker.Stop)
		server.portalWorker = worker
		return nil
	}
}

// New constructs the API without opening listeners or changing traffic.
func New(
	store Store,
	authenticator *auth.Authenticator,
	configuration config.Config,
	logger *slog.Logger,
	options ...Option,
) (*Server, error) {
	if store == nil || authenticator == nil {
		return nil, fmt.Errorf("store and authenticator are required")
	}
	if configuration.Version == "" {
		return nil, fmt.Errorf("version is required")
	}
	nextInternalURL, err := config.NormalizeNextInternalURL(configuration.NextInternalURL)
	if err != nil {
		return nil, err
	}
	configuration.NextInternalURL = nextInternalURL
	if logger == nil {
		logger = slog.Default()
	}
	server := &Server{
		store:            store,
		auth:             authenticator,
		config:           configuration,
		logger:           logger,
		now:              time.Now,
		sendNotification: (&notification.Sender{}).Send,
		limiter:          newRateLimiter(),
		archiveSlot:      make(chan struct{}, 1),
		internalClient:   newRegenerationHTTPClient(),
		dispatchReady:    make(chan struct{}),
	}
	if configuration.Standalone {
		if nextInternalURL != "" {
			return nil, fmt.Errorf("standalone mode cannot call Next.js")
		}
		server.config.RequireTLS = true
		server.verifyPassword, err = authenticator.PasswordVerifier()
		if err != nil {
			return nil, err
		}
		server.loginSlots = make(chan struct{}, 2)
		if err := server.checkWebFiles(); err != nil {
			return nil, err
		}
	}
	for _, option := range options {
		if option != nil {
			if err := option(server); err != nil {
				// Only unwind leases acquired by this constructor. Dispatch
				// remains blocked, even if the second worker fails to start.
				for _, stop := range server.startupStops {
					ctx, cancel := context.WithTimeout(context.Background(), 16*time.Second)
					err = errors.Join(err, stop(ctx))
					cancel()
				}
				return nil, err
			}
		}
	}
	server.handler = server.middleware(server.routes())
	server.startupStops = nil
	close(server.dispatchReady)
	return server, nil
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	s.handler.ServeHTTP(writer, request)
}

func (s *Server) routes() *http.ServeMux {
	mux := http.NewServeMux()
	if s.config.Standalone {
		s.standaloneRoutes(mux)
	}
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("POST /api/web/v1/applications/view", s.requireBrowser(s.rememberListView))
	mux.HandleFunc("POST /api/web/v1/applications/order", s.requireBrowser(s.reorderBoard))
	mux.HandleFunc("POST /api/mobile/v1/pairings", s.limitRoute(
		"pairing-create",
		10,
		time.Minute,
		s.handleCreatePairing,
	))
	mux.HandleFunc("GET /api/mobile/v1/pairings/{id}", s.limitRoute(
		"pairing-status",
		60,
		time.Minute,
		s.handlePairingStatus,
	))
	mux.HandleFunc("POST /api/mobile/v1/pairings/{id}/approve", s.requireBrowser(s.handleApprovePairing))
	mux.HandleFunc("POST /api/mobile/v1/pairings/{id}/exchange", s.limitRoute(
		"pairing-exchange",
		30,
		time.Minute,
		s.handleExchangePairing,
	))
	mux.HandleFunc("GET /api/mobile/v1/session", s.requireDevice(s.handleGetSession, false))
	mux.HandleFunc("DELETE /api/mobile/v1/session", s.requireDevice(s.handleDeleteSession, false))
	mux.HandleFunc("GET /api/mobile/v1/profiles", s.requireDevice(s.handleListProfiles, false))
	mux.HandleFunc("GET /api/mobile/v1/dashboard", s.requireDevice(s.handleDashboard, false))
	mux.HandleFunc("GET /api/mobile/v1/agent-drafts", s.requireDevice(s.handleAgentDrafts, false))
	mux.HandleFunc("GET /api/mobile/v1/profile/skills", s.requireDevice(s.skills, false))
	mux.HandleFunc("GET /api/mobile/v1/profile/basics", s.requireDevice(s.basics, false))
	mux.HandleFunc("GET /api/mobile/v1/profile/resume.pdf", s.requireDevice(s.basePDF, false))
	mux.HandleFunc("GET /api/mobile/v1/profile/documents.zip", s.requireDevice(s.pdfArchive, false))
	mux.HandleFunc("GET /api/mobile/v1/profile/languages", s.requireDevice(s.languages, false))
	mux.HandleFunc("POST /api/mobile/v1/profile/languages", s.requireDevice(s.languages, true))
	mux.HandleFunc("GET /api/mobile/v1/profile/experience", s.requireDevice(s.experience, false))
	mux.HandleFunc("GET /api/mobile/v1/profile/projects", s.requireDevice(s.profileEntries(domain.Projects), false))
	mux.HandleFunc("POST /api/mobile/v1/profile/projects", s.requireDevice(s.profileEntries(domain.Projects), true))
	mux.HandleFunc("GET /api/mobile/v1/profile/education", s.requireDevice(s.profileEntries(domain.Education), false))
	mux.HandleFunc("POST /api/mobile/v1/profile/education", s.requireDevice(s.profileEntries(domain.Education), true))
	mux.HandleFunc("GET /api/mobile/v1/profile/certifications", s.requireDevice(s.resumeEntries(domain.Certifications), false))
	mux.HandleFunc("GET /api/mobile/v1/profile/custom-sections", s.requireDevice(s.customSections, false))
	mux.HandleFunc("POST /api/mobile/v1/profile/custom-sections", s.requireDevice(s.customSections, true))
	mux.HandleFunc("GET /api/mobile/v1/profile/custom-section-format", s.requireDevice(s.customSectionFormat, false))
	mux.HandleFunc("POST /api/mobile/v1/profile/custom-section-format", s.requireDevice(s.customSectionFormat, true))
	mux.HandleFunc("POST /api/mobile/v1/profile/certifications", s.requireDevice(s.resumeEntries(domain.Certifications), true))
	mux.HandleFunc("GET /api/mobile/v1/profile/publications", s.requireDevice(s.resumeEntries(domain.Publications), false))
	mux.HandleFunc("POST /api/mobile/v1/profile/publications", s.requireDevice(s.resumeEntries(domain.Publications), true))
	mux.HandleFunc("GET /api/mobile/v1/profile/references", s.requireDevice(s.references, false))
	mux.HandleFunc("POST /api/mobile/v1/profile/references", s.requireDevice(s.references, true))
	mux.HandleFunc("GET /api/mobile/v1/profile/target", s.requireDevice(s.profileTarget, false))
	mux.HandleFunc("GET /api/mobile/v1/profile/resume-settings", s.requireDevice(s.resumeSettings, false))
	mux.HandleFunc("GET /api/mobile/v1/profile/resume-sections", s.requireDevice(s.resumeSections, false))
	mux.HandleFunc("GET /api/mobile/v1/profile/themes", s.requireDevice(s.themes, false))
	mux.HandleFunc("POST /api/mobile/v1/profile/themes", s.requireDevice(s.themes, true))
	mux.HandleFunc("POST /api/mobile/v1/profile/resume-sections", s.requireDevice(s.resumeSections, true))
	mux.HandleFunc("POST /api/mobile/v1/profile/resume-settings", s.requireDevice(s.resumeSettings, true))
	mux.HandleFunc("GET /api/mobile/v1/profiles/{id}/translations/{copyId}", s.requireDevice(s.profileTranslationStatus, false))
	mux.HandleFunc("GET /api/mobile/v1/profiles/manage", s.requireDevice(s.manageProfile, false))
	mux.HandleFunc("GET /api/mobile/v1/workspace", s.requireDevice(s.workspace, false))
	mux.HandleFunc("POST /api/mobile/v1/workspace", s.requireDevice(s.workspace, true))
	mux.HandleFunc("POST /api/mobile/v1/profiles/manage", s.requireDevice(s.manageProfile, true))
	mux.HandleFunc("POST /api/mobile/v1/profile/target", s.requireDevice(s.profileTarget, true))
	mux.HandleFunc("GET /api/mobile/v1/profile/asked-skills", s.requireDevice(s.askedSkills, false))
	mux.HandleFunc("POST /api/mobile/v1/profile/asked-skills", s.requireDevice(s.askedSkills, true))
	mux.HandleFunc("GET /api/mobile/v1/profile/entry-order", s.requireDevice(s.entryOrder, false))
	mux.HandleFunc("POST /api/mobile/v1/profile/entry-order", s.requireDevice(s.entryOrder, true))
	mux.HandleFunc("POST /api/mobile/v1/profile/experience", s.requireDevice(s.experience, true))
	mux.HandleFunc("GET /api/mobile/v1/profile/experience/manage", s.requireDevice(s.manageExperience, true))
	mux.HandleFunc("POST /api/mobile/v1/profile/experience/manage", s.requireDevice(s.manageExperience, true))
	mux.HandleFunc("GET /api/mobile/v1/profile/photo", s.requireDevice(s.photo, false))
	mux.HandleFunc("POST /api/mobile/v1/profile/photo", s.requireDevice(s.photo, true))
	mux.HandleFunc("POST /api/mobile/v1/profile/basics", s.requireDevice(s.basics, true))
	mux.HandleFunc("POST /api/mobile/v1/profile/skills", s.requireDevice(s.skills, true))
	mux.HandleFunc("GET /api/mobile/v1/profile/skills/order", s.requireDevice(s.skillOrder, false))
	mux.HandleFunc("POST /api/mobile/v1/profile/skills/order", s.requireDevice(s.skillOrder, true))
	mux.HandleFunc("GET /api/mobile/v1/agent-candidates", s.requireDevice(s.handleAgentCandidates, true))
	mux.HandleFunc("POST /api/mobile/v1/agent-candidates/{id}/prepare", s.requireDevice(s.handleAgentCandidates, true))
	mux.HandleFunc("GET /api/mobile/v1/agent-drafts/{id}/documents", s.requireDevice(s.handleAgentDocuments, false))
	mux.HandleFunc("POST /api/mobile/v1/agent-drafts/{id}", s.requireDevice(s.handleAgentDrafts, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/activity", s.requireDevice(s.handleActivity, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/activity", s.requireDevice(s.handleActivity, true))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/details", s.requireDevice(s.handleEditDetails, true))
	mux.HandleFunc("GET /api/mobile/v1/positions", s.requireDevice(s.handlePositions, false))
	mux.HandleFunc("GET /api/mobile/v1/positions/{id}/score", s.requireDevice(s.handlePositionScore, !s.config.Standalone))
	mux.HandleFunc("POST /api/mobile/v1/positions/{id}/score", s.requireDevice(s.handlePositionScore, true))
	mux.HandleFunc("GET /api/mobile/v1/positions/search", s.requireDevice(s.handlePositionSearch, !s.config.Standalone))
	mux.HandleFunc("POST /api/mobile/v1/positions/search", s.requireDevice(s.handlePositionSearch, true))
	mux.HandleFunc("POST /api/mobile/v1/positions/{id}/save", s.requireDevice(s.positionSaved(true), true))
	mux.HandleFunc("POST /api/mobile/v1/positions/{id}/unsave", s.requireDevice(s.positionSaved(false), true))
	mux.HandleFunc("GET /api/mobile/v1/inbox", s.requireDevice(s.applicationRead("inbox"), false))
	mux.HandleFunc("GET /api/mobile/v1/inbox/messages", s.requireDevice(s.handleInboxMessages, true))
	mux.HandleFunc("POST /api/mobile/v1/inbox/messages", s.requireDevice(s.handleInboxMessages, true))
	mux.HandleFunc("GET /api/mobile/v1/applications", s.requireDevice(s.handleListApplications, false))
	mux.HandleFunc("POST /api/mobile/v1/applications", s.requireDevice(s.handleCreateApplication, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}", s.requireDevice(s.handleGetApplication, false))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/documents", s.requireDevice(s.handleListDocuments, false))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/documents/{kind}", s.requireDevice(s.handleGetDocument, false))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/documents/{kind}/versions", s.requireDevice(s.handleListDocumentVersions, false))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/documents/{kind}/versions/{versionId}", s.requireDevice(s.handleGetDocumentVersion, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/documents/{kind}/changes", s.requireDevice(s.handleDocumentChange, true))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/document-restore", s.requireDevice(s.handleDocumentRestore, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/document-chat", s.requireDevice(s.documentChat, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/document-chat", s.requireDevice(s.documentChat, true))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/document-chat/posting", s.requireDevice(s.documentComposer, true))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/document-chat/questions", s.requireDevice(s.documentComposer, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/document-chat/questions", s.requireDevice(s.documentComposer, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/requirements-check", s.requireDevice(s.requirementsCheck, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/requirements-check", s.requireDevice(s.requirementsCheck, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/interview-preparation", s.requireDevice(s.interviewPreparation, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/interview-preparation", s.requireDevice(s.interviewPreparation, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/document-chat/changes", s.requireDevice(s.documentComposer, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/document-chat/changes", s.requireDevice(s.documentComposer, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/documents/{kind}/ai", s.requireDevice(s.handleDocumentAI, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/documents/{kind}/ai", s.requireDevice(s.handleDocumentAI, false))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/documents/{kind}/ai/{jobId}", s.requireDevice(s.handleDocumentAI, false))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/pdf-styles", s.requireDevice(s.applicationRead("styles"), false))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/message-draft", s.requireDevice(s.messageDraft, false))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/message-writing", s.requireDevice(s.messageWriting, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/message-writing", s.requireDevice(s.messageWriting, true))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/message-draft", s.requireDevice(s.messageDraft, true))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/interview-date", s.requireDevice(s.interviewDate, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/draft-appearance", s.requireDevice(s.draftAppearance, false))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/draft-entries", s.requireDevice(s.draftEntries, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/draft-entries", s.requireDevice(s.draftEntries, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/draft-entry-skills", s.requireDevice(s.draftEntrySkills, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/draft-entry-skills", s.requireDevice(s.draftEntrySkills, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/draft-profile-sync", s.requireDevice(s.draftProfileSync, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/draft-profile-sync", s.requireDevice(s.draftProfileSync, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/sent-custom-sections", s.requireDevice(s.sentCustomSections, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/sent-custom-sections", s.requireDevice(s.sentCustomSections, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/sent-entry-skills", s.requireDevice(s.sentEntrySkills, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/sent-entry-skills", s.requireDevice(s.sentEntrySkills, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/sent-custom-items", s.requireDevice(s.sentCustomItems, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/sent-custom-items", s.requireDevice(s.sentCustomItems, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/sent-entries", s.requireDevice(s.sentEntries, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/sent-entries", s.requireDevice(s.sentEntries, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/sent-profile-sync", s.requireDevice(s.sentProfileSync, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/sent-profile-sync", s.requireDevice(s.sentProfileSync, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/sent-profile-pull", s.requireDevice(s.sentProfilePull, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/sent-profile-pull", s.requireDevice(s.sentProfilePull, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/sent-profile-push", s.requireDevice(s.sentProfilePush, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/sent-profile-push", s.requireDevice(s.sentProfilePush, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/sent-header", s.requireDevice(s.sentHeader, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/sent-header", s.requireDevice(s.sentHeader, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/sent-entry-details", s.requireDevice(s.sentEntryDetails, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/sent-entry-details", s.requireDevice(s.sentEntryDetails, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/draft-entry-details", s.requireDevice(s.draftEntryDetails, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/draft-entry-details", s.requireDevice(s.draftEntryDetails, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/draft-header", s.requireDevice(s.draftHeader, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/draft-header", s.requireDevice(s.draftHeader, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/draft-profile-pull", s.requireDevice(s.draftProfilePull, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/draft-profile-pull", s.requireDevice(s.draftProfilePull, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/draft-profile-push", s.requireDevice(s.draftProfilePush, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/draft-profile-push", s.requireDevice(s.draftProfilePush, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/draft-custom-items", s.requireDevice(s.draftCustomItems, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/draft-custom-items", s.requireDevice(s.draftCustomItems, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/draft-custom-sections", s.requireDevice(s.draftCustomSections, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/draft-custom-sections", s.requireDevice(s.draftCustomSections, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/draft-section-additions", s.requireDevice(s.draftSectionAdditions, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/draft-section-additions", s.requireDevice(s.draftSectionAdditions, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/sent-sections", s.requireDevice(s.sentSections, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/sent-sections", s.requireDevice(s.sentSections, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/draft-sections", s.requireDevice(s.resumeSections, false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/draft-sections", s.requireDevice(s.resumeSections, true))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/draft-appearance", s.requireDevice(s.draftAppearance, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/documents/{kind}/pdf", s.requireDevice(s.applicationRead("pdf"), false))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/gmail", s.requireDevice(s.applicationRead("gmail"), false))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/gmail/draft", s.requireDevice(s.replyDraft, true))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/gmail/draft", s.requireDevice(s.replyDraft, true))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/gmail/reply", s.requireDevice(s.gmailReply, true))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/gmail/delivery", s.requireDevice(s.gmailDelivery, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/gmail/delivery/{receipt}", s.requireDevice(s.gmailDelivery, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/gmail/reply/{receipt}", s.requireDevice(s.gmailReply, true))
	mux.HandleFunc("GET /api/mobile/v1/applications/{id}/calendar", s.requireDevice(s.applicationRead("calendar"), false))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/calendar/schedule", s.requireDevice(s.scheduleInterview, true))
	mux.HandleFunc("POST /api/mobile/v1/applications/{id}/calendar/change", s.requireDevice(s.changeInterview, true))
	mux.HandleFunc(
		"POST /api/mobile/v1/applications/{id}/documents/{kind}/regenerations",
		s.regenerationRoute(s.handleStartRegeneration, true),
	)
	mux.HandleFunc(
		"GET /api/mobile/v1/applications/{id}/documents/{kind}/regenerations/{jobId}",
		s.regenerationRoute(s.handleRegenerationStatus, false),
	)
	mux.HandleFunc("PATCH /api/mobile/v1/applications/{id}/status", s.requireDevice(s.handleChangeStatus, true))
	return mux
}

func (s *Server) handleHealth(writer http.ResponseWriter, request *http.Request) {
	ctx, cancel := context.WithTimeout(request.Context(), 3*time.Second)
	defer cancel()
	database := "ok"
	status := http.StatusOK
	if err := s.store.Ping(ctx); err != nil {
		database = "unreachable"
		status = http.StatusServiceUnavailable
	}
	s.writeJSON(writer, request, status, map[string]string{
		"status":  map[bool]string{true: "ok", false: "unavailable"}[status == http.StatusOK],
		"version": s.config.Version,
		"db":      database,
	})
}
