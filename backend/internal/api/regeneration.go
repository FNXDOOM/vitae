package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

type startRegenerationRequest struct {
	UnitID                   string `json:"unitId"`
	ExpectedDocumentRevision string `json:"expectedDocumentRevision"`
}

type regenerationPublicScope struct {
	applicationID string
	profileID     string
	kind          domain.DocumentKind
	unitID        string
}

type regenerationStartCommand struct {
	scope                    regenerationPublicScope
	expectedDocumentRevision string
	revision                 time.Time
	idempotencyKey           string
	tokenID                  string
}

func (s *Server) regenerationReady() bool {
	return !s.config.Standalone && s.config.GoRegenerationEnabled && s.config.NextInternalURL != "" ||
		s.config.Standalone && s.config.GoRegenerationEnabled && s.config.DocumentRegeneration && s.unitWorker.Running()
}

func (s *Server) regenerationAllowed(method string) bool {
	return s.regenerationReady() || (method == http.MethodGet && s.config.Standalone && s.config.RegenerationStatus)
}

func isRegenerationRequest(request *http.Request) bool {
	escapedSegments := strings.Split(strings.Trim(request.URL.EscapedPath(), "/"), "/")
	if len(escapedSegments) != 8 && len(escapedSegments) != 9 {
		return false
	}
	segments := make([]string, len(escapedSegments))
	for index, segment := range escapedSegments {
		decoded, err := url.PathUnescape(segment)
		if err != nil {
			return false
		}
		segments[index] = decoded
	}
	if strings.Join(segments[:4], "/") != "api/mobile/v1/applications" {
		return false
	}
	if segments[4] == "" || segments[6] == "" {
		return false
	}
	if segments[5] != "documents" || segments[7] != "regenerations" {
		return false
	}
	return len(segments) == 8 || segments[8] != ""
}

func (s *Server) regenerationRoute(next http.HandlerFunc, write bool) http.HandlerFunc {
	device := s.requireDevice(next, write)
	return func(writer http.ResponseWriter, request *http.Request) {
		if !s.regenerationAllowed(request.Method) {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		device(writer, request)
	}
}

func (s *Server) handleStartRegeneration(writer http.ResponseWriter, request *http.Request) {
	if !s.regenerationReady() || (s.config.Standalone && identityFrom(request).Web) {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	var input startRegenerationRequest
	if apiErr := s.decodeJSON(writer, request, &input, 4096); apiErr != nil {
		s.writeAPIError(writer, request, *apiErr)
		return
	}
	scope, fields := regenerationScope(request, input.UnitID)
	switch scope.kind {
	case domain.DocumentKindResume, domain.DocumentKindCoverLetter:
		if !regenerationUnitEligible(scope.kind, scope.unitID) {
			fields["unitId"] = "This part cannot be regenerated on mobile."
		}
	}
	revision, revisionErr := domain.ParseDocumentRevision(input.ExpectedDocumentRevision)
	if revisionErr != nil {
		fields["expectedDocumentRevision"] = "Choose a valid document revision."
	}
	idempotencyValues := request.Header.Values("Idempotency-Key")
	idempotencyKey := ""
	if len(idempotencyValues) == 1 {
		idempotencyKey = idempotencyValues[0]
	}
	if !validIdempotencyKey(idempotencyKey) {
		fields["idempotencyKey"] = "Choose a valid idempotency key."
	}
	if len(fields) > 0 {
		s.writeValidationError(writer, request, fields)
		return
	}
	command := regenerationStartCommand{
		scope:                    scope,
		expectedDocumentRevision: input.ExpectedDocumentRevision,
		revision:                 revision,
		idempotencyKey:           idempotencyKey,
		tokenID:                  identityFrom(request).ID,
	}
	if command.tokenID == "" {
		s.writeAPIError(writer, request, apiError{
			status:  http.StatusUnauthorized,
			code:    "unauthorized",
			message: "This device session is invalid, expired or revoked.",
		})
		return
	}
	if s.config.Standalone {
		s.startStandaloneRegeneration(writer, request, command)
		return
	}
	replay, err := s.durableRegenerationReplay(request.Context(), command)
	if err != nil {
		s.storeError(writer, request, err)
		return
	}
	if !replay {
		validationErr := s.validateNewRegenerationStart(request.Context(), command)
		if validationErr != nil {
			replay, err = s.durableRegenerationReplay(request.Context(), command)
			if err != nil {
				s.storeError(writer, request, err)
				return
			}
			if !replay {
				s.storeError(writer, request, validationErr)
				return
			}
		}
	}
	result, err := s.callRegenerationInternal(
		request.Context(),
		request.Header.Get("Authorization"),
		regenerationInternalStart{
			Operation:                regenerationOperationStart,
			ProfileID:                scope.profileID,
			ApplicationID:            scope.applicationID,
			Kind:                     scope.kind,
			UnitID:                   scope.unitID,
			ExpectedDocumentRevision: input.ExpectedDocumentRevision,
			IdempotencyKey:           idempotencyKey,
		},
	)
	if err != nil {
		s.writeRegenerationInternalError(writer, request, err)
		return
	}
	if result.status != http.StatusAccepted && result.status != http.StatusOK {
		s.writeRegenerationInternalError(writer, request, errRegenerationUnavailable)
		return
	}
	invalidReplay := result.status != http.StatusOK || !result.replayed
	if replay && invalidReplay {
		s.writeRegenerationInternalError(writer, request, errRegenerationUnavailable)
		return
	}
	writer.Header().Set("Location", publicRegenerationLocation(scope, result.projection.JobID))
	if result.replayed {
		writer.Header().Set("Idempotency-Replayed", "true")
	}
	s.writeJSON(writer, request, result.status, result.projection)
}

func (s *Server) durableRegenerationReplay(
	ctx context.Context,
	command regenerationStartCommand,
) (bool, error) {
	operationHash, err := domain.MobileOperationHash(domain.MobileOperation{
		ProfileID:                command.scope.profileID,
		ApplicationID:            command.scope.applicationID,
		UnitID:                   command.scope.unitID,
		ExpectedDocumentRevision: command.expectedDocumentRevision,
		Kind:                     command.scope.kind,
	})
	if err != nil {
		return false, err
	}
	key := domain.UnitRegenerationRequestKey(command.tokenID, command.idempotencyKey)
	operation, err := s.store.UnitRegenerationReplayOperation(ctx, key, command.tokenID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	expectedOperation := domain.UnitRegenerationJobType + ":" + operationHash
	if operation != expectedOperation {
		return false, store.ErrConflict
	}
	return true, nil
}

func (s *Server) validateNewRegenerationStart(
	ctx context.Context,
	command regenerationStartCommand,
) error {
	document, err := s.store.GetDocument(
		ctx,
		command.scope.applicationID,
		command.scope.profileID,
		command.scope.kind,
	)
	if err != nil {
		return err
	}
	if command.revision.UnixMilli() != document.UpdatedAt.UnixMilli() {
		return store.ErrConflict
	}
	if !persistedRegenerationUnit(document, command.scope.unitID) {
		return store.ErrNotFound
	}
	return nil
}

func (s *Server) handleRegenerationStatus(writer http.ResponseWriter, request *http.Request) {
	if !s.regenerationAllowed(request.Method) || identityFrom(request).Web {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	scope, fields := regenerationScope(request, request.URL.Query().Get("unitId"))
	if s.config.Standalone {
		query, err := url.ParseQuery(request.URL.RawQuery)
		if err != nil || len(query) != 2 || len(query["profileId"]) != 1 || len(query["unitId"]) != 1 {
			fields["unitId"] = "Choose one profile and one document part."
		}
	}
	jobID := request.PathValue("jobId")
	if !validID(jobID) {
		fields["jobId"] = "Choose a valid regeneration job."
	}
	if len(fields) > 0 {
		s.writeValidationError(writer, request, fields)
		return
	}
	identity := identityFrom(request)
	if identity.ID == "" {
		s.writeAPIError(writer, request, apiError{
			status:  http.StatusUnauthorized,
			code:    "unauthorized",
			message: "This device session is invalid, expired or revoked.",
		})
		return
	}
	jobScope := domain.UnitRegenerationScope{
		JobID:         jobID,
		ProfileID:     scope.profileID,
		ApplicationID: scope.applicationID,
		TokenID:       identity.ID,
		UnitID:        scope.unitID,
		Kind:          scope.kind,
	}
	if s.config.Standalone {
		s.writeSavedRegeneration(writer, request, jobScope)
		return
	}
	if err := s.store.VerifyUnitRegeneration(request.Context(), jobScope); err != nil {
		s.storeError(writer, request, err)
		return
	}
	result, err := s.callRegenerationInternal(
		request.Context(),
		request.Header.Get("Authorization"),
		regenerationInternalStatus{
			Operation:     regenerationOperationStatus,
			ProfileID:     scope.profileID,
			ApplicationID: scope.applicationID,
			Kind:          scope.kind,
			UnitID:        scope.unitID,
			JobID:         jobID,
		},
	)
	if err != nil {
		s.writeRegenerationInternalError(writer, request, err)
		return
	}
	if result.status != http.StatusOK || result.projection.JobID != jobID {
		s.writeRegenerationInternalError(writer, request, errRegenerationUnavailable)
		return
	}
	s.writeJSON(writer, request, http.StatusOK, result.projection)
}

func (s *Server) startStandaloneRegeneration(w http.ResponseWriter, r *http.Request, command regenerationStartCommand) {
	scope := command.scope
	started, err := s.store.StartUnitRegeneration(r.Context(), store.UnitStartRequest{
		Scope: domain.UnitRegenerationScope{
			ProfileID: scope.profileID, ApplicationID: scope.applicationID, TokenID: command.tokenID,
			UnitID: scope.unitID, Kind: scope.kind,
		},
		ExpectedRevision: command.expectedDocumentRevision, IdempotencyKey: command.idempotencyKey, Now: s.now().UTC(),
	})
	if errors.Is(err, store.ErrRegenerationExpired) {
		s.writeAPIError(w, r, apiError{status: http.StatusGone, code: "expired", message: "This regeneration request no longer has a job. Start a new request."})
		return
	}
	if errors.Is(err, store.ErrLegacyExecution) {
		s.writeAPIError(w, r, apiError{status: http.StatusConflict, code: "conflict", message: "This job belongs to the original worker. Let it finish before changing workers."})
		return
	}
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if started.Created || !started.Replayed {
		s.unitWorker.Wake()
	}
	statusCode := http.StatusAccepted
	if started.Replayed {
		statusCode = http.StatusOK
		w.Header().Set("Idempotency-Replayed", "true")
	}
	projection, err := s.savedRegenerationProjection(r.Context(), domain.UnitRegenerationScope{
		JobID: started.JobID, ProfileID: scope.profileID, ApplicationID: scope.applicationID,
		TokenID: command.tokenID, Kind: scope.kind, UnitID: scope.unitID,
	}, s.now().UTC())
	if err != nil {
		s.writeRegenerationInternalError(w, r, errRegenerationUnavailable)
		return
	}
	w.Header().Set("Location", publicRegenerationLocation(scope, started.JobID))
	s.writeJSON(w, r, statusCode, projection)
}

func (s *Server) savedRegenerationProjection(ctx context.Context, scope domain.UnitRegenerationScope, now time.Time) (regenerationProjection, error) {
	result, err := s.store.UnitRegenerationStatus(ctx, scope, now)
	if err != nil {
		return regenerationProjection{}, err
	}
	revision := func(t time.Time) regenerationTimestamp {
		return regenerationTimestamp(t.UTC().Truncate(time.Millisecond).Format(time.RFC3339Nano))
	}
	retryable := false
	projection := regenerationProjection{JobID: scope.JobID, Status: result.Status, Step: result.Step, Error: result.Failure,
		JobRevision: revision(result.JobRevision), DocumentRevision: revision(result.DocumentRevision),
		Retryable: &retryable, OutcomeUnknown: &result.OutcomeUnknown, Outcome: result.Outcome}
	if result.LatestVersionID != "" {
		projection.CurrentLatestVersion = &regenerationVersion{ID: result.LatestVersionID, CreatedAt: revision(result.LatestVersionTime)}
	}
	if !projection.valid() {
		return regenerationProjection{}, store.ErrRewriteResult
	}
	return projection, nil
}

func (s *Server) writeSavedRegeneration(w http.ResponseWriter, r *http.Request, scope domain.UnitRegenerationScope) {
	projection, err := s.savedRegenerationProjection(r.Context(), scope, s.now().UTC())
	if errors.Is(err, store.ErrRewriteResult) {
		s.writeRegenerationInternalError(w, r, errRegenerationUnavailable)
		return
	}
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	s.writeJSON(w, r, http.StatusOK, projection)
}

func regenerationScope(request *http.Request, unitID string) (regenerationPublicScope, map[string]string) {
	applicationID, profileID, fields := documentScopeFields(request)
	kind := domain.DocumentKind(request.PathValue("kind"))
	if kind != domain.DocumentKindResume && kind != domain.DocumentKindCoverLetter {
		fields["kind"] = "Choose RESUME or COVER_LETTER."
	}
	if !validRegenerationUnitID(unitID) {
		fields["unitId"] = "Choose a valid document part."
	}
	return regenerationPublicScope{
		applicationID: applicationID,
		profileID:     profileID,
		kind:          kind,
		unitID:        unitID,
	}, fields
}

func validRegenerationUnitID(value string) bool {
	return value != "" && validUnitString(value, 200)
}

func validUnitString(value string, limit int) bool {
	if !utf8.ValidString(value) {
		return false
	}
	length := 0
	for _, character := range value {
		length++
		if character > 0xffff {
			length++
		}
		if length > limit {
			return false
		}
	}
	return true
}

func regenerationUnitEligible(kind domain.DocumentKind, unitID string) bool {
	switch kind {
	case domain.DocumentKindResume:
		for _, prefix := range []string{
			"publication:",
			"certification:",
			"custom-entry:",
			"custom-line:",
			"custom-inline:",
		} {
			if strings.HasPrefix(unitID, prefix) {
				return false
			}
		}
		return true
	case domain.DocumentKindCoverLetter:
		switch unitID {
		case "sender", "date", "signature":
			return false
		default:
			return true
		}
	default:
		return false
	}
}

func persistedRegenerationUnit(document domain.Document, unitID string) bool {
	for _, unit := range document.Units {
		if unit.ID == unitID {
			return true
		}
	}
	return false
}

func publicRegenerationLocation(scope regenerationPublicScope, jobID string) string {
	path := "/api/mobile/v1/applications/" + url.PathEscape(scope.applicationID) +
		"/documents/" + url.PathEscape(string(scope.kind)) +
		"/regenerations/" + url.PathEscape(jobID)
	query := url.Values{
		"profileId": {scope.profileID},
		"unitId":    {scope.unitID},
	}.Encode()
	return path + "?" + query
}

func (s *Server) writeRegenerationInternalError(
	writer http.ResponseWriter,
	request *http.Request,
	err error,
) {
	s.writeInternalError(writer, request, err, true)
}

func (s *Server) writeInternalError(writer http.ResponseWriter, request *http.Request, err error, regeneration bool) {
	var statusError *regenerationInternalStatusError
	if errors.As(err, &statusError) {
		switch statusError.status {
		case http.StatusBadRequest:
			s.writeAPIError(writer, request, apiError{
				status:  http.StatusBadRequest,
				code:    "validation_error",
				message: "Check the request fields and try again.",
			})
			return
		case http.StatusUnauthorized:
			s.writeAPIError(writer, request, apiError{
				status:  http.StatusUnauthorized,
				code:    "unauthorized",
				message: "This device session is invalid, expired or revoked.",
			})
			return
		case http.StatusForbidden:
			s.writeAPIError(writer, request, apiError{
				status:  http.StatusForbidden,
				code:    "read_only",
				message: "This device token is read-only.",
			})
			return
		case http.StatusNotFound:
			s.writeAPIError(writer, request, apiError{
				status:  http.StatusNotFound,
				code:    "not_found",
				message: "Resource not found.",
			})
			return
		case http.StatusConflict:
			s.writeAPIError(writer, request, apiError{
				status:  http.StatusConflict,
				code:    "conflict",
				message: "The resource changed or the request was already used. Refresh and try again.",
			})
			return
		case http.StatusGone:
			if !regeneration {
				break
			}
			s.writeAPIError(writer, request, apiError{
				status:  http.StatusGone,
				code:    "regeneration_expired",
				message: "This regeneration request expired. Start a new one.",
			})
			return
		}
	}
	message := "The regeneration service is unavailable. Try again later."
	if !regeneration {
		message = "Could not confirm the change. Reload the document or retry with the same request key."
	}
	s.writeAPIError(writer, request, apiError{
		status:  http.StatusBadGateway,
		code:    "backend_unavailable",
		message: message,
	})
}
