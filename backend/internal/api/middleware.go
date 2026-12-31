package api

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

type identityContextKey struct{}

func (s *Server) middleware(next http.Handler) http.Handler {
	return s.observe(s.securityHeaders(s.requireTransport(next)))
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (w *statusRecorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusRecorder) WriteHeader(status int) {
	if w.wrote {
		return
	}
	w.status = status
	w.wrote = true
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusRecorder) Write(payload []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(payload)
}

func logPath(request *http.Request) string {
	path := request.URL.Path
	for _, marker := range []string{"/gmail/reply/", "/gmail/delivery/"} {
		if prefix, _, found := strings.Cut(path, marker); found {
			return prefix + marker + "{receipt}"
		}
	}
	return path
}

func (s *Server) observe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requestID, err := randomid.New("req_")
		if err != nil {
			s.writeAPIError(writer, request, apiError{
				status:  http.StatusInternalServerError,
				code:    "internal_error",
				message: "Unexpected server error.",
			})
			return
		}
		writer.Header().Set("X-Request-ID", requestID)
		recorder := &statusRecorder{ResponseWriter: writer, status: http.StatusOK}
		started := time.Now()
		defer func() {
			if recovered := recover(); recovered != nil {
				s.logger.Error("panic recovered",
					"error_type", fmt.Sprintf("%T", recovered),
					"request_id", requestID,
					"path", logPath(request),
				)
				if !recorder.wrote {
					s.writeAPIError(recorder, request, apiError{
						status:  http.StatusInternalServerError,
						code:    "internal_error",
						message: "Unexpected server error.",
					})
				}
			}
			s.logger.Info("http request",
				"method", request.Method,
				"path", logPath(request),
				"status", recorder.status,
				"duration_ms", float64(time.Since(started).Microseconds())/1000,
				"request_id", requestID,
			)
		}()
		next.ServeHTTP(recorder, request)
	})
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		header := writer.Header()
		header.Set("Cache-Control", "private, no-store")
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("X-Frame-Options", "DENY")
		header.Set("Referrer-Policy", "no-referrer")
		header.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		next.ServeHTTP(writer, request)
	})
}

// Keep disabled services invisible before TLS checks and token lookups.
func (s *Server) disabledApplicationService(request *http.Request) bool {
	method, path := request.Method, request.URL.Path
	if path == "/api/mobile/v1/profile/themes" {
		return !s.config.Standalone || !s.config.ThemeLibrary
	}
	if path == "/api/mobile/v1/profile/documents.zip" {
		return !s.pdfArchiveReady()
	}
	if path == "/api/mobile/v1/profile/resume-sections" {
		return !s.config.Standalone || !s.config.ResumeSections
	}
	if path == "/api/mobile/v1/profile/resume-settings" {
		return !s.config.Standalone || !s.config.ResumeSettings
	}
	if path == "/api/mobile/v1/profile/resume.pdf" {
		return !s.basePDFReady()
	}
	if path == "/api/mobile/v1/profiles/manage" {
		return !s.config.ProfileManagement
	}
	if strings.HasPrefix(path, "/api/web/") {
		return !s.config.WebApplications
	}
	if path == "/api/mobile/v1/profile/custom-section-format" {
		return !s.config.Standalone || !s.config.ProfileCustomSections || !s.config.CustomSectionFormat
	}
	if path == "/api/mobile/v1/profile/custom-sections" {
		return !s.config.ProfileCustomSections
	}
	if path == "/api/mobile/v1/profile/references" {
		return !s.config.ProfileReferences
	}
	if path == "/api/mobile/v1/profile/target" {
		return !s.config.ProfileTarget
	}
	if path == "/api/mobile/v1/profile/asked-skills" {
		return !s.config.ProfileAskedSkills
	}
	if path == "/api/mobile/v1/profile/entry-order" {
		return !s.entryOrderEnabled()
	}
	if path == "/api/mobile/v1/profile/projects" {
		return !s.config.ProfileProjects
	}
	if path == "/api/mobile/v1/profile/certifications" {
		return !s.config.ProfileCertifications
	}
	if path == "/api/mobile/v1/profile/publications" {
		return !s.config.ProfilePublications
	}
	if path == "/api/mobile/v1/profile/education" {
		return !s.config.ProfileEducation
	}
	if path == "/api/mobile/v1/profile/experience" {
		return !s.config.ProfileExperience
	}
	if path == "/api/mobile/v1/profile/experience/manage" {
		return !s.config.ProfileExperience || !s.config.ExperienceManage
	}
	if path == "/api/mobile/v1/profile/languages" {
		return !s.config.ProfileLanguages
	}
	if path == "/api/mobile/v1/profile/photo" {
		return !s.config.ProfilePhoto
	}
	if path == "/api/mobile/v1/profile/basics" {
		return !s.config.ProfileBasics
	}
	if path == "/api/mobile/v1/profile/skills" || path == "/api/mobile/v1/profile/skills/order" {
		return !s.config.ProfileSkills
	}
	if path == "/api/mobile/v1/agent-candidates" || strings.HasPrefix(path, "/api/mobile/v1/agent-candidates/") {
		return !s.config.AgentReview || !s.config.AgentPrepare || s.config.NextInternalURL == ""
	}
	if path == "/api/mobile/v1/agent-drafts" || strings.HasPrefix(path, "/api/mobile/v1/agent-drafts/") {
		if strings.HasSuffix(path, "/documents") {
			return !s.config.AgentReview || !s.config.AgentDocuments
		}
		return !s.config.AgentReview || (path != "/api/mobile/v1/agent-drafts" && !s.agentDecisionsReady())
	}
	if path == "/api/mobile/v1/inbox/messages" {
		return !s.config.InboxManage || !s.savedMailReady()
	}
	if path == "/api/mobile/v1/inbox" {
		return !s.savedMailReady()
	}
	if s.config.Standalone && method == http.MethodPost && strings.HasSuffix(path, "/score") && s.mobileScoreReady() {
		return false
	}
	if s.config.Standalone && method == http.MethodPost && path == "/api/mobile/v1/positions/search" && s.portalSearchReady() {
		return false
	}
	if s.config.Standalone && (path == "/api/mobile/v1/positions/search" ||
		strings.HasPrefix(path, "/api/mobile/v1/positions/") && strings.HasSuffix(path, "/score")) {
		return method != http.MethodGet || !s.config.PositionStatus || !s.config.Positions
	}
	if path == "/api/mobile/v1/positions/search" {
		return !s.config.Positions || !s.config.PositionSearch || s.config.NextInternalURL == ""
	}
	if path == "/api/mobile/v1/positions" || strings.HasPrefix(path, "/api/mobile/v1/positions/") {
		if strings.HasSuffix(path, "/unsave") {
			return !s.config.Positions || !s.config.PositionUnsave
		}
		if strings.HasSuffix(path, "/score") {
			return !s.config.Positions || !s.config.PositionScore || s.config.NextInternalURL == ""
		}
		return !s.config.Positions
	}
	const prefix = "/api/mobile/v1/applications/"
	if !strings.HasPrefix(path, prefix) {
		return false
	}
	parts := strings.Split(strings.TrimSuffix(path[len(prefix):], "/"), "/")
	if len(parts) == 2 && parts[1] == "requirements-check" {
		return !s.requirementsAllowed(method) || len(request.Header.Values(webScopeHeader)) != 0 && !s.documentClientAllowed(domain.Identity{Web: true})
	}
	if len(parts) == 2 && parts[1] == "message-writing" {
		return !s.messageWritingAllowed(method) || len(request.Header.Values(webScopeHeader)) != 0 && !s.documentClientAllowed(domain.Identity{Web: true})
	}
	if len(parts) == 2 && parts[1] == "interview-preparation" {
		return !s.preparationAllowed(method) || len(request.Header.Values(webScopeHeader)) != 0 && !s.documentClientAllowed(domain.Identity{Web: true})
	}
	if s.config.Standalone && len(request.Header.Values(webScopeHeader)) != 0 &&
		(len(parts) == 3 && parts[1] == "document-chat" && (parts[2] == "questions" || parts[2] == "changes") ||
			len(parts) >= 4 && parts[1] == "documents" && parts[3] == "ai") &&
		!s.documentClientAllowed(domain.Identity{Web: true}) {
		return true
	}
	if len(parts) == 3 && parts[1] == "document-chat" {
		return !s.composerAllowed(method, parts[2])
	}
	if len(parts) == 3 && parts[1] == "calendar" && parts[2] == "change" {
		return !s.config.CalendarRead || !s.config.CalendarChange || s.config.NextInternalURL == ""
	}
	if len(parts) == 3 && parts[1] == "calendar" && parts[2] == "schedule" {
		return !s.config.CalendarRead || !s.config.CalendarCreate || s.config.NextInternalURL == ""
	}
	if s.config.Standalone && len(parts) == 4 && parts[1] == "gmail" && (parts[2] == "reply" || parts[2] == "delivery") {
		return !s.config.GmailRead || !s.config.GmailStatus
	}
	if len(parts) >= 3 && parts[1] == "gmail" && parts[2] == "delivery" {
		return !s.config.GmailRead || !s.config.GmailDelivery || s.config.NextInternalURL == ""
	}
	if len(parts) >= 3 && parts[1] == "gmail" && parts[2] == "reply" {
		return !s.config.GmailRead || !s.config.GmailDrafts || !s.config.GmailReply || s.config.NextInternalURL == ""
	}
	if len(parts) == 3 && parts[1] == "gmail" && parts[2] == "draft" {
		return !s.savedMailReady() || !s.config.GmailDrafts
	}
	if len(parts) == 2 {
		switch parts[1] {
		case "details":
			return !s.config.ApplicationDetails
		case "activity":
			return !s.config.Activity
		case "pdf-styles":
			return !s.pdfStylesReady()
		case "draft-appearance":
			return !s.config.Standalone || !s.config.DraftAppearance
		case "message-draft":
			return !s.config.Standalone || !s.config.MessageDrafts
		case "interview-date":
			return !s.config.Standalone || !s.config.InterviewDate
		case "draft-entries":
			return !s.entryEnabled(s.config.DraftEntries)
		case "draft-entry-skills":
			return !s.entryEnabled(s.config.DraftEntrySkills)
		case "draft-profile-sync":
			return !s.entryEnabled(s.config.DraftProfileSync)
		case "sent-custom-sections":
			return !s.sentCopyEnabled() || !s.config.SentCustomSections
		case "sent-sections":
			return !s.sentCopyEnabled() || !s.config.SentSections
		case "sent-entry-skills":
			return !s.sentCopyEnabled() || !s.config.SentEntrySkills
		case "sent-custom-items":
			return !s.sentCopyEnabled() || !s.config.SentCustomItems
		case "sent-entries":
			return !s.sentCopyEnabled() || !s.config.SentEntries
		case "sent-profile-sync":
			return !s.sentCopyEnabled() || !s.config.SentProfileSync
		case "sent-profile-pull":
			return !s.sentCopyEnabled() || !s.config.SentProfilePull
		case "sent-profile-push":
			return !s.sentCopyEnabled() || !s.config.SentProfilePush
		case "sent-header", "sent-entry-details":
			return !s.sentCopyEnabled()
		case "draft-entry-details":
			return !s.entryEnabled(s.config.DraftEntryDetails)
		case "draft-header":
			return !s.entryEnabled(s.config.DraftHeader)
		case "draft-profile-pull":
			return !s.entryEnabled(s.config.DraftProfilePull)
		case "draft-profile-push":
			return !s.entryEnabled(s.config.DraftProfilePush)
		case "draft-custom-items":
			return !s.draftItemsEnabled()
		case "draft-custom-sections":
			return !s.draftCustomEnabled()
		case "draft-section-additions":
			return !s.sectionAdditionsEnabled()
		case "draft-sections":
			return !s.config.Standalone || !s.config.DraftSections
		case "document-restore":
			return !s.config.Standalone || !s.config.GoDocumentWrites || !s.config.DocumentRestore
		case "document-chat":
			return !s.config.Standalone || !s.config.DocumentChat || method != http.MethodGet && !s.config.GoDocumentWrites
		case "gmail":
			return !s.savedMailReady()
		case "calendar":
			return !s.config.CalendarRead || s.config.NextInternalURL == ""
		}
	}
	if len(parts) >= 4 && parts[1] == "documents" {
		switch parts[3] {
		case "ai":
			if parts[2] == "EMAIL" && !s.emailRefinementReady() && !s.emailWritingReady() {
				return true
			}
			if len(parts) == 4 && method != http.MethodPost {
				return method != http.MethodGet || !s.documentLookupReady()
			}
			return !s.documentAIAllowed(method)
		case "pdf":
			return !s.pdfReady()
		}
	}
	return false
}

func (s *Server) requireTransport(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if (request.URL.Path == "/api/mobile/v1/workspace" && !s.workspaceAreas()[request.URL.Query().Get("area")]) || s.disabledApplicationService(request) ||
			(isRegenerationRequest(request) && !s.regenerationAllowed(request.Method)) ||
			(!s.documentWritesReady() && isDocumentChangeRequest(request)) {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		apiPath := strings.HasPrefix(request.URL.Path, "/api/mobile/") || strings.HasPrefix(request.URL.Path, "/api/web/")
		if !s.config.RequireTLS || (!apiPath && (!s.config.Standalone || request.URL.Path == "/api/health")) {
			next.ServeHTTP(writer, request)
			return
		}
		if requestScheme(request, s.config.TrustProxy) != "https" {
			s.writeAPIError(writer, request, apiError{
				status:  http.StatusBadRequest,
				code:    "insecure_transport",
				message: "This connection requires HTTPS.",
			})
			return
		}
		next.ServeHTTP(writer, request)
	})
}

func (s *Server) requireDevice(next http.HandlerFunc, write bool) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if s.config.Standalone && s.config.FlutterDir != "" && len(request.Header.Values(webScopeHeader)) > 0 {
			s.withWebSession(writer, request, next)
			return
		}
		scheme, token, found := strings.Cut(request.Header.Get("Authorization"), " ")
		if !found || !strings.EqualFold(scheme, "Bearer") || token == "" || strings.Contains(token, " ") {
			s.writeAPIError(writer, request, apiError{
				status:  http.StatusUnauthorized,
				code:    "unauthorized",
				message: "Use a valid device bearer token.",
			})
			return
		}
		if !auth.ValidTokenPrefix(token) {
			s.writeAPIError(writer, request, apiError{
				status:  http.StatusUnauthorized,
				code:    "unauthorized",
				message: "Use a valid device bearer token.",
			})
			return
		}
		identity, err := s.store.VerifyPersonalToken(
			request.Context(),
			auth.HashToken(token),
			s.auth.Fingerprint(),
			s.now().UTC(),
		)
		if err != nil {
			s.writeAPIError(writer, request, apiError{
				status:  http.StatusUnauthorized,
				code:    "unauthorized",
				message: "This device session is invalid, expired or revoked.",
			})
			return
		}
		if write && identity.ReadOnly {
			s.writeAPIError(writer, request, apiError{
				status:  http.StatusForbidden,
				code:    "read_only",
				message: "This device token is read-only.",
			})
			return
		}
		ctx := context.WithValue(request.Context(), identityContextKey{}, identity)
		next.ServeHTTP(writer, request.WithContext(ctx))
	}
}

func identityFrom(request *http.Request) domain.Identity {
	identity, _ := request.Context().Value(identityContextKey{}).(domain.Identity)
	return identity
}

func (s *Server) requireBrowser(next http.HandlerFunc) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if !sameOrigin(request, s.config.TrustProxy) {
			s.writeAPIError(writer, request, apiError{
				status:  http.StatusForbidden,
				code:    "cross_origin",
				message: "This request must come from the Vitae web app.",
			})
			return
		}
		if _, valid := s.browserSession(request); !valid {
			s.writeAPIError(writer, request, apiError{
				status:  http.StatusUnauthorized,
				code:    "unauthorized",
				message: "Sign in to Vitae to continue.",
			})
			return
		}
		next.ServeHTTP(writer, request)
	}
}

func requestScheme(request *http.Request, trustProxy bool) string {
	if trustProxy {
		if proto := request.Header.Get("X-Forwarded-Proto"); proto != "" {
			return strings.TrimSpace(strings.Split(proto, ",")[0])
		}
	}
	if request.TLS != nil {
		return "https"
	}
	return "http"
}

func sameOrigin(request *http.Request, trustProxy bool) bool {
	safeMethod := request.Method == http.MethodGet || request.Method == http.MethodHead || request.Method == http.MethodOptions
	fetchSite := request.Header.Get("Sec-Fetch-Site")
	if fetchSite == "cross-site" || fetchSite == "same-site" {
		return false
	}
	originValues, present := request.Header[http.CanonicalHeaderKey("Origin")]
	if !present {
		return safeMethod
	}
	if len(originValues) != 1 {
		return false
	}
	origin, err := url.Parse(originValues[0])
	if err != nil || origin.Host == "" || origin.User != nil || origin.Path != "" ||
		origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" ||
		(origin.Scheme != "https" && origin.Scheme != "http") || origin.Scheme != requestScheme(request, trustProxy) {
		return false
	}
	requestHost := request.Host
	if trustProxy && request.Header.Get("X-Forwarded-Host") != "" {
		requestHost = strings.TrimSpace(strings.Split(request.Header.Get("X-Forwarded-Host"), ",")[0])
	}
	return strings.EqualFold(origin.Host, requestHost)
}

func (s *Server) limitRoute(
	bucket string,
	limit int,
	window time.Duration,
	next http.HandlerFunc,
) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if !s.limiter.allow(bucket, clientIP(s.config.TrustProxy, request), limit, window) {
			writer.Header().Set("Retry-After", "60")
			s.writeAPIError(writer, request, apiError{
				status:  http.StatusTooManyRequests,
				code:    "rate_limited",
				message: "Too many attempts. Wait before trying again.",
			})
			return
		}
		next.ServeHTTP(writer, request)
	}
}

func clientIP(trustProxy bool, request *http.Request) string {
	if trustProxy {
		forwarded := strings.TrimSpace(strings.Split(request.Header.Get("X-Forwarded-For"), ",")[0])
		if forwarded != "" {
			return forwarded
		}
	}
	host, _, err := net.SplitHostPort(request.RemoteAddr)
	if err == nil {
		return host
	}
	return request.RemoteAddr
}
