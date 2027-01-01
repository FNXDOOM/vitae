package api

import (
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

var pairingCodePattern = regexp.MustCompile(`^[0-9]{6}$`)

type createPairingRequest struct {
	DeviceName string `json:"deviceName"`
}

type pairingResponse struct {
	ID          string    `json:"id"`
	Code        string    `json:"code,omitempty"`
	Secret      string    `json:"secret,omitempty"`
	Status      string    `json:"status,omitempty"`
	ExpiresAt   time.Time `json:"expiresAt"`
	PollAfterMS int       `json:"pollAfterMs,omitempty"`
}

type exchangeRequest struct {
	Secret string `json:"secret"`
}

type approveRequest struct {
	Code string `json:"code"`
}

type exchangeResponse struct {
	Token        string          `json:"token"`
	TokenType    string          `json:"tokenType"`
	ExpiresAt    time.Time       `json:"expiresAt"`
	Capabilities map[string]bool `json:"capabilities"`
}

type sessionResponse struct {
	Name         string          `json:"name"`
	ExpiresAt    *time.Time      `json:"expiresAt"`
	Capabilities map[string]bool `json:"capabilities"`
}

type profileResponse struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Headline string `json:"headline"`
}

type profileListResponse struct {
	Items []profileResponse `json:"items"`
}

func (s *Server) handleCreatePairing(writer http.ResponseWriter, request *http.Request) {
	var input createPairingRequest
	if apiErr := s.decodeJSON(writer, request, &input, 4096); apiErr != nil {
		s.writeAPIError(writer, request, *apiErr)
		return
	}
	deviceName := strings.Join(strings.Fields(input.DeviceName), " ")
	if utf8.RuneCountInString(deviceName) > 80 {
		s.writeAPIError(writer, request, apiError{
			status:  http.StatusBadRequest,
			code:    "validation_error",
			message: "Check the request fields and try again.",
			fields:  map[string]string{"deviceName": "Use at most 80 characters."},
		})
		return
	}
	if deviceName == "" {
		deviceName = "Phone"
	}
	id, err := randomid.New("pair_")
	if err != nil {
		s.storeError(writer, request, err)
		return
	}
	secret, err := randomid.Token("dossier_pair_")
	if err != nil {
		s.storeError(writer, request, err)
		return
	}
	code, err := newPairingCode()
	if err != nil {
		s.storeError(writer, request, err)
		return
	}
	now := s.now().UTC()
	pairing := domain.Pairing{
		ID:         id,
		CodeHash:   auth.HashToken(code),
		SecretHash: auth.HashToken(secret),
		DeviceName: deviceName,
		Status:     domain.PairingPending,
		ExpiresAt:  now.Add(s.config.PairingTTL),
		CreatedAt:  now,
	}
	if err := s.store.CreatePairing(request.Context(), pairing); err != nil {
		s.storeError(writer, request, err)
		return
	}
	s.writeJSON(writer, request, http.StatusCreated, pairingResponse{
		ID:          id,
		Code:        code,
		Secret:      secret,
		Status:      domain.PairingPending.String(),
		ExpiresAt:   pairing.ExpiresAt,
		PollAfterMS: 2000,
	})
}

func newPairingCode() (string, error) {
	number, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", fmt.Errorf("generate pairing code: %w", err)
	}
	return fmt.Sprintf("%06d", number.Int64()), nil
}

func (s *Server) handlePairingStatus(writer http.ResponseWriter, request *http.Request) {
	id := request.PathValue("id")
	secret := request.Header.Get("X-Dossier-Pairing-Secret")
	if !validID(id) || secret == "" {
		s.storeError(writer, request, store.ErrInvalidPairing)
		return
	}
	pairing, err := s.store.PairingByID(request.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.storeError(writer, request, store.ErrInvalidPairing)
		return
	}
	if err != nil {
		s.storeError(writer, request, err)
		return
	}
	if subtle.ConstantTimeCompare([]byte(pairing.SecretHash), []byte(auth.HashToken(secret))) != 1 {
		s.storeError(writer, request, store.ErrInvalidPairing)
		return
	}
	status := pairing.Status.String()
	now := s.now().UTC()
	if !now.Before(pairing.ExpiresAt) {
		status = "EXPIRED"
	}
	s.writeJSON(writer, request, http.StatusOK, pairingResponse{
		ID:        pairing.ID,
		Status:    status,
		ExpiresAt: pairing.ExpiresAt,
	})
}

func (s *Server) handleApprovePairing(writer http.ResponseWriter, request *http.Request) {
	id := request.PathValue("id")
	if !validID(id) {
		s.storeError(writer, request, store.ErrNotFound)
		return
	}
	if !s.allowApproval(request, id) {
		writer.Header().Set("Retry-After", "60")
		s.writeAPIError(writer, request, apiError{
			status:  http.StatusTooManyRequests,
			code:    "rate_limited",
			message: "Too many approval attempts. Wait before trying again.",
		})
		return
	}
	var input approveRequest
	if apiErr := s.decodeJSON(writer, request, &input, 4096); apiErr != nil {
		s.writeAPIError(writer, request, *apiErr)
		return
	}
	if !pairingCodePattern.MatchString(input.Code) {
		s.writeAPIError(writer, request, apiError{
			status:  http.StatusBadRequest,
			code:    "validation_error",
			message: "Check the request fields and try again.",
			fields:  map[string]string{"code": "Enter the six-digit code shown on the phone."},
		})
		return
	}
	if _, err := s.store.ApprovePairing(request.Context(), id, auth.HashToken(input.Code), s.now().UTC()); err != nil {
		s.storeError(writer, request, err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func (s *Server) allowApproval(request *http.Request, id string) bool {
	ip := clientIP(s.config.TrustProxy, request)
	ipAllowed := s.limiter.allow("pairing-approve-ip", ip, 20, time.Minute)
	idAllowed := s.limiter.allow("pairing-approve-id", id, 5, time.Minute)
	return ipAllowed && idAllowed
}

func (s *Server) handleExchangePairing(writer http.ResponseWriter, request *http.Request) {
	id := request.PathValue("id")
	if !validID(id) {
		s.storeError(writer, request, store.ErrInvalidPairing)
		return
	}
	var input exchangeRequest
	if apiErr := s.decodeJSON(writer, request, &input, 8192); apiErr != nil {
		s.writeAPIError(writer, request, *apiErr)
		return
	}
	if len(input.Secret) < 20 || len(input.Secret) > 256 {
		s.storeError(writer, request, store.ErrInvalidPairing)
		return
	}
	rawToken, err := randomid.Token("dossier_pat_")
	if err != nil {
		s.storeError(writer, request, err)
		return
	}
	tokenID, err := randomid.New("token_")
	if err != nil {
		s.storeError(writer, request, err)
		return
	}
	now := s.now().UTC()
	token := domain.PersonalToken{
		ID:                  tokenID,
		Hash:                auth.HashToken(rawToken),
		ReadOnly:            false,
		PasswordFingerprint: s.auth.Fingerprint(),
		ExpiresAt:           now.Add(s.config.DeviceTokenTTL),
		CreatedAt:           now,
	}
	if _, err := s.store.ConsumePairing(
		request.Context(),
		id,
		auth.HashToken(input.Secret),
		token,
		now,
	); err != nil {
		s.storeError(writer, request, err)
		return
	}
	s.writeJSON(writer, request, http.StatusOK, exchangeResponse{
		Token:        rawToken,
		TokenType:    "Bearer",
		ExpiresAt:    token.ExpiresAt,
		Capabilities: s.capabilities(domain.Identity{}),
	})
}

func (s *Server) handleGetSession(writer http.ResponseWriter, request *http.Request) {
	identity := identityFrom(request)
	s.writeJSON(writer, request, http.StatusOK, sessionResponse{
		Name:         identity.Name,
		ExpiresAt:    identity.ExpiresAt,
		Capabilities: s.capabilities(identity),
	})
}

func (s *Server) handleDeleteSession(writer http.ResponseWriter, request *http.Request) {
	identity := identityFrom(request)
	if identity.Web {
		if err := s.store.EndWebSession(request.Context(), identity.ID); err != nil {
			s.storeError(writer, request, err)
			return
		}
		browserCookie(writer, auth.SessionCookieName(), "", -1)
		writer.WriteHeader(http.StatusNoContent)
		return
	}
	if err := s.store.RevokePersonalToken(request.Context(), identity.ID); err != nil {
		s.storeError(writer, request, err)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListProfiles(writer http.ResponseWriter, request *http.Request) {
	profiles, err := s.store.ListProfiles(request.Context(), s.now().UTC())
	if err != nil {
		s.storeError(writer, request, err)
		return
	}
	items := make([]profileResponse, 0, len(profiles))
	for _, profile := range profiles {
		items = append(items, profileResponse{ID: profile.ID, Name: profile.Name, Headline: profile.Headline})
	}
	s.writeJSON(writer, request, http.StatusOK, profileListResponse{Items: items})
}

func (s *Server) capabilities(identity domain.Identity) map[string]bool {
	allowed := capabilities()
	if s.config.Standalone {
		allowed["applications.web"] = false
		if identity.Web && s.config.NotificationChannels && s.config.FlutterDir != "" {
			allowed["settings.notificationChannels"] = true
			if s.config.NotificationTests && len(s.config.NotificationTargets)>0 {
				allowed["settings.notificationTests"] = true
			}
		}
		if identity.Web && s.config.NotificationLog && s.config.FlutterDir != "" {
			allowed["settings.notificationLog"] = true
		}
		if identity.Web && s.config.NotificationPreferences && s.config.FlutterDir != "" {
			allowed["settings.notifications"] = true
			if s.config.WebhookKeys {
				allowed["settings.webhookKeys"] = true
			}
		}
		if identity.Web && s.config.WritingGuidance && s.config.FlutterDir != "" {
			allowed["settings.guidance"] = true
		}
		if identity.Web && s.config.WritingSettings && s.config.FlutterDir != "" {
			allowed["settings.writing"] = true
		}
	}
	for area, enabled := range s.workspaceAreas() {
		if !enabled {
			continue
		}
		prefix := "workspace." + area + "."
		allowed[prefix+"read"] = true
		if area != "jump" {
			allowed[prefix+"change"] = !identity.ReadOnly
		}
		switch area {
		case "applications", "agent", "postings", "startups":
			allowed[prefix+"delete"] = !identity.ReadOnly && s.config.WorkspaceDeletion
		}
	}
	if s.config.ProfileManagement {
		allowed["profiles.manage.read"] = true
		allowed["profiles.manage.change"] = !identity.ReadOnly
		allowed["profiles.manage.translate"] = s.profileTranslationReady() && !identity.ReadOnly && !identity.Web
		allowed["profiles.manage.translation_status"] = s.config.Standalone && s.config.IndependentProfileTranslation && !identity.Web
		allowed["profiles.manage.delete"] = !identity.ReadOnly && s.config.ProfileDeletion
	}
	if s.config.Standalone && s.config.InterviewDate && !identity.ReadOnly {
		allowed["applications.interviewDate"] = true
	}
	if s.config.Standalone && s.config.MessageDrafts {
		allowed["applications.messageDraft.read"] = true
		allowed["applications.messageDraft.change"] = !identity.ReadOnly
		if s.messageWritingAllowed(http.MethodGet) && s.documentClientAllowed(identity) {
			allowed["applications.messageDraft.status"] = true
			allowed["applications.messageDraft.write"] = !identity.ReadOnly && s.messageWritingAllowed(http.MethodPost)
		}
	}
	if s.sentCopyEnabled() {
		allowed["documents.sentCopy.edit"] = !identity.ReadOnly
		for name, enabled := range map[string]bool{
			"addEntry": s.config.SentEntries, "pullEntry": s.config.SentProfilePull,
			"pushEntry": s.config.SentProfilePush, "syncProfile": s.config.SentProfileSync,
			"createSection": s.config.SentCustomSections, "addItem": s.config.SentCustomItems,
			"entrySkills":         s.config.SentEntrySkills,
			"editEntryWithSkills": s.config.SentEntrySkills,
			"sections":            s.config.SentSections,
		} {
			if enabled {
				allowed["documents.sentCopy."+name] = !identity.ReadOnly
			}
		}
	}
	if s.config.Standalone && s.config.DraftSections {
		allowed["documents.sections.read"] = true
		allowed["documents.sections.change"] = !identity.ReadOnly
		if s.entryEnabled(s.config.DraftEntryDetails && s.config.DraftEntrySkills) {
			allowed["documents.sections.editEntryWithSkills"] = !identity.ReadOnly
		}
		for name, enabled := range map[string]bool{"entrySkills": s.config.DraftEntrySkills, "syncProfile": s.config.DraftProfileSync, "editEntry": s.config.DraftEntryDetails, "header": s.config.DraftHeader, "addEntry": s.config.DraftEntries, "pullEntry": s.config.DraftProfilePull, "pushEntry": s.config.DraftProfilePush} {
			if s.entryEnabled(enabled) {
				allowed["documents.sections."+name] = !identity.ReadOnly
			}
		}
		if s.draftItemsEnabled() {
			allowed["documents.sections.addItem"] = !identity.ReadOnly
		}
		if s.draftCustomEnabled() {
			allowed["documents.sections.create"] = !identity.ReadOnly
		}
		if s.sectionAdditionsEnabled() {
			allowed["documents.sections.add"] = !identity.ReadOnly
		}
	}
	if s.config.Standalone && s.config.DraftAppearance {
		allowed["documents.appearance.read"] = true
		allowed["documents.appearance.change"] = !identity.ReadOnly
	}
	if s.config.Standalone && s.config.ThemeLibrary {
		allowed["profile.themes.read"] = true
		allowed["profile.themes.change"] = !identity.ReadOnly
	}
	if s.config.Standalone && s.config.ResumeSections {
		allowed["profile.resumeSections.read"] = true
		allowed["profile.resumeSections.change"] = !identity.ReadOnly
	}
	if s.config.Standalone && s.config.ResumeSettings {
		allowed["profile.resume.read"] = true
		allowed["profile.resume.change"] = !identity.ReadOnly
	}
	if s.config.ProfileTarget {
		allowed["profile.target.read"] = true
		allowed["profile.target.change"] = !identity.ReadOnly
	}
	if s.config.ProfileAskedSkills {
		allowed["profile.askedSkills.read"] = true
		allowed["profile.askedSkills.change"] = !identity.ReadOnly
	}
	if s.entryOrderEnabled() {
		allowed["profile.entryOrder.read"] = true
		allowed["profile.entryOrder.change"] = !identity.ReadOnly
	}
	if s.config.ProfileReferences {
		allowed["profile.references.read"] = true
		allowed["profile.references.change"] = !identity.ReadOnly
	}
	if s.config.ProfileCustomSections {
		allowed["profile.customSections.read"] = true
		allowed["profile.customSections.change"] = !identity.ReadOnly
		if s.config.Standalone && s.config.CustomSectionFormat {
			allowed["profile.customSections.format"] = !identity.ReadOnly
		}
	}
	if s.config.ProfileCertifications {
		allowed["profile.certifications.read"] = true
		allowed["profile.certifications.change"] = !identity.ReadOnly
	}
	if s.config.ProfilePublications {
		allowed["profile.publications.read"] = true
		allowed["profile.publications.change"] = !identity.ReadOnly
	}
	if s.config.ProfileProjects {
		allowed["profile.projects.read"] = true
		allowed["profile.projects.change"] = !identity.ReadOnly
		allowed["profile.projects.linkSkills"] = !identity.ReadOnly && s.config.ProfileSkills
	}
	if s.config.ProfileEducation {
		allowed["profile.education.read"] = true
		allowed["profile.education.change"] = !identity.ReadOnly
	}
	if s.config.ProfileExperience {
		allowed["profile.experience.read"] = true
		allowed["profile.experience.change"] = !identity.ReadOnly
		if s.config.ExperienceManage && !identity.ReadOnly {
			allowed["profile.experience.manage"] = true
			allowed["profile.experience.linkSkills"] = s.config.ProfileSkills
		}
	}
	if s.config.ProfileLanguages {
		allowed["profile.languages.read"] = true
		allowed["profile.languages.change"] = !identity.ReadOnly
	}
	if s.config.ProfilePhoto {
		allowed["profile.photo.read"] = true
		allowed["profile.photo.change"] = !identity.ReadOnly
		allowed["profile.photo.restore"] = !identity.ReadOnly
	}
	if s.config.ApplicationDetails && !identity.ReadOnly {
		allowed["applications.edit"] = true
	}
	if s.config.ProfileBasics {
		allowed["profile.basics.read"] = true
		allowed["profile.basics.change"] = !identity.ReadOnly
	}
	if s.config.ProfileSkills {
		allowed["profile.skills.read"] = true
		allowed["profile.skills.change"] = !identity.ReadOnly
		allowed["profile.skills.renameGroup"] = !identity.ReadOnly
		allowed["profile.skills.order"] = !identity.ReadOnly
	}
	if s.config.AgentReview {
		allowed["agentDrafts.read"] = true
		allowed["agentDrafts.web"] = !s.config.Standalone
		allowed["agentDrafts.documents"] = s.config.AgentDocuments
		allowed["agentDrafts.decide"] = s.agentDecisionsReady() && !identity.ReadOnly
		allowed["agentDrafts.prepare"] = s.config.NextInternalURL != "" && !identity.ReadOnly && s.config.AgentPrepare
	}
	if s.config.Activity {
		allowed["activity.read"] = true
		allowed["activity.change"] = !identity.ReadOnly
		if s.requirementsAllowed(http.MethodGet) && s.documentClientAllowed(identity) {
			allowed["activity.requirementsStatus"] = true
			allowed["activity.checkRequirements"] = !identity.ReadOnly && s.requirementsAllowed(http.MethodPost)
		}
		if s.preparationAllowed(http.MethodGet) && s.documentClientAllowed(identity) {
			allowed["activity.prepareStatus"] = true
			if !identity.ReadOnly && s.preparationAllowed(http.MethodPost) {
				allowed["activity.prepare"] = true
			}
		}
		if !identity.ReadOnly && s.config.NoteUndo {
			allowed["activity.deleteNote"] = true
		}
		if !identity.ReadOnly && s.config.InterviewPrep {
			allowed["activity.tickPrep"] = true
		}
		if s.config.MatchSkills && !identity.ReadOnly {
			allowed["profile.addMatchSkill"] = true
		}
	}
	if s.config.Positions {
		allowed["positions.read"] = true
		if s.config.Standalone && s.config.PositionStatus && !identity.Web {
			allowed["positions.status"] = true
		}
		allowed["positions.change"] = !identity.ReadOnly
		if s.config.PositionUnsave && !identity.ReadOnly {
			allowed["positions.unsave"] = true
		}
		if !identity.ReadOnly && s.config.PositionScore && (s.config.NextInternalURL != "" || s.mobileScoreReady() && !identity.Web) {
			allowed["positions.score"] = true
		}
		if !identity.ReadOnly && s.config.PositionSearch && (s.config.NextInternalURL != "" || s.portalSearchReady() && !identity.Web) {
			allowed["positions.search"] = true
			if s.config.Standalone && s.config.PortalPages {
				allowed["positions.searchMore"] = true
			}
		}
	}
	if identity.ReadOnly {
		allowed["applications.create"] = false
		allowed["applications.status"] = false
		allowed["applications.firstSend"] = false
	}
	allowed["documents.regenerateUnit"] = s.regenerationReady() && !identity.ReadOnly && !(s.config.Standalone && identity.Web)
	allowed["documents.regenerationStatus"] = s.regenerationAllowed(http.MethodGet) && !identity.Web
	documentClient := s.documentClientAllowed(identity)
	allowed["documents.generate"] = s.documentAIReady() && !identity.ReadOnly && documentClient
	allowed["documents.aiStatus"] = s.documentAIAllowed(http.MethodGet) && documentClient
	if s.documentLookupReady() && documentClient {
		allowed["documents.aiLookup"] = true
	}
	allowed["documents.refine"] = allowed["documents.generate"]
	if documentClient {
		if s.emailRefinementReady() {
			allowed["documents.emailAIStatus"] = true
		}
		if s.emailWritingReady() {
			allowed["documents.emailWritingStatus"] = true
		}
		if s.emailWritingReady() && allowed["documents.generate"] {
			allowed["documents.writeEmail"] = true
		}
		if s.emailRefinementReady() && allowed["documents.refine"] {
			allowed["documents.refineEmail"] = true
		}
	}
	if s.config.Standalone && s.config.DocumentChat && s.config.TargetedRefinement && allowed["documents.refine"] {
		allowed["documents.refineUnit"] = true
	}
	if s.savedMailReady() {
		allowed["gmail.read"] = true
		if s.config.Standalone && s.config.GmailStatus && !identity.ReadOnly && !identity.Web {
			allowed["gmail.status"] = true
		}
		allowed["inbox.read"] = true
		if s.config.GmailDrafts && !identity.ReadOnly {
			allowed["gmail.drafts"] = true
		}
		if s.config.InboxManage && !identity.ReadOnly {
			allowed["inbox.manage"] = true
			if s.config.InboxMove {
				allowed["inbox.move"] = true
			}
		}
	}
	if s.pdfStylesReady() {
		allowed["pdf.styles"] = true
	}
	allowed["pdf.export"] = s.pdfReady()
	if s.pdfArchiveReady() {
		allowed["pdf.archive"] = true
	}
	if s.basePDFReady() {
		allowed["pdf.base"] = true
	}
	if s.config.NextInternalURL != "" {
		if s.config.GmailRead {
			if s.config.GmailDelivery && !identity.ReadOnly {
				allowed["gmail.delivery"] = true
			}
			if allowed["gmail.drafts"] && s.config.GmailReply {
				allowed["gmail.reply"] = true
			}
		}
		if s.config.CalendarRead {
			allowed["calendar.read"] = true
			if s.config.CalendarChange && !identity.ReadOnly {
				allowed["calendar.change"] = true
			}
			if s.config.CalendarCreate && !identity.ReadOnly {
				allowed["calendar.create"] = true
			}
		}
	}
	if s.config.Standalone && s.config.DocumentChat {
		allowed["documents.chat"] = true
		if !identity.ReadOnly && s.config.PostingReply {
			allowed["documents.postingReply"] = true
		}
		if !identity.ReadOnly && documentClient && s.composerAllowed(http.MethodPost, "questions") {
			allowed["documents.ask"] = true
		}
		if documentClient && s.composerAllowed(http.MethodGet, "changes") {
			allowed["documents.refineSetStatus"] = true
			if !identity.ReadOnly && s.composerAllowed(http.MethodPost, "changes") {
				allowed["documents.refineSet"] = true
			}
		}
		if s.config.GoDocumentWrites && !identity.ReadOnly {
			allowed["documents.undoMessage"] = true
		}
	}
	if s.documentWritesReady() && !identity.ReadOnly {
		allowed["documents.change"] = true
		if s.config.UndoEmailRewrite && s.emailWritingReady() && documentClient {
			allowed["documents.undoEmailRewrite"] = true
		}
		if s.config.Standalone && s.config.DocumentRestore {
			allowed["documents.restoreGroup"] = true
		}
		if s.config.Standalone && s.config.DraftParts {
			allowed["documents.parts"] = true
		}
		if s.config.Standalone && s.config.UndoRewrite && !identity.Web {
			allowed["documents.undoRewrite"] = true
		}
	}
	return allowed
}

func capabilities() map[string]bool {
	return map[string]bool{
		"profiles.read":            true,
		"dashboard.read":           true,
		"applications.read":        true,
		"applications.create":      true,
		"applications.status":      true,
		"applications.firstSend":   true,
		"session.refresh":          false,
		"documents.read":           true,
		"documents.generate":       false,
		"documents.regenerateUnit": false,
		"documents.refine":         false,
		"pdf.export":               false,
		"gmail":                    false,
		"calendar":                 false,
	}
}

func validID(value string) bool {
	return value != "" && len(value) <= 100 && !strings.Contains(value, "/")
}
