package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

var postingSchemePattern = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*://`)

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	profile := query.Get("profileId")
	if err != nil || len(query) != 1 || len(query["profileId"]) != 1 || !validID(profile) || strings.TrimSpace(profile) != profile {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose one profile."})
		return
	}
	data, err := s.store.Dashboard(r.Context(), profile, s.now())
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	s.writeJSON(w, r, http.StatusOK, data)
}

type applicationResponse struct {
	ID              string        `json:"id"`
	ProfileID       *string       `json:"profileId"`
	Title           string        `json:"title"`
	Company         string        `json:"company"`
	Role            string        `json:"role"`
	Location        string        `json:"location"`
	Mode            string        `json:"mode"`
	Salary          string        `json:"salary"`
	PostingURL      string        `json:"postingUrl"`
	Status          domain.Status `json:"status"`
	FurthestStage   *string       `json:"furthestStage"`
	SentAt          *time.Time    `json:"sentAt"`
	SentVia         *string       `json:"sentVia"`
	NextInterviewAt *time.Time    `json:"nextInterviewAt"`
	Deadline        *string       `json:"deadline"`
	CreatedAt       time.Time     `json:"createdAt"`
	UpdatedAt       time.Time     `json:"updatedAt"`
	Revision        string        `json:"revision"`
}

type applicationListResponse struct {
	Items      []applicationResponse `json:"items"`
	NextCursor *string               `json:"nextCursor"`
}

type createApplicationRequest struct {
	PostingID        string  `json:"postingId"`
	StartupID        string  `json:"startupId"`
	LinkRevision     string  `json:"linkRevision"`
	PositionID       string  `json:"positionId"`
	PositionRevision string  `json:"positionRevision"`
	Posting          string  `json:"posting"`
	PostingURL       string  `json:"postingUrl"`
	Company          string  `json:"company"`
	Role             string  `json:"role"`
	Location         string  `json:"location"`
	Mode             string  `json:"mode"`
	Salary           string  `json:"salary"`
	Status           string  `json:"status"`
	SentOn           *string `json:"sentOn"`
	Deadline         *string `json:"deadline"`
	Note             string  `json:"note"`
	ProfileID        string  `json:"profileId"`
}

type statusChangeRequest struct {
	ProfileID         string `json:"profileId"`
	Status            string `json:"status"`
	ExpectedUpdatedAt string `json:"expectedUpdatedAt"`
	SentVia           string `json:"sentVia"`
}

func (s *Server) handleListApplications(writer http.ResponseWriter, request *http.Request) {
	filter, fields := applicationFilter(request)
	if len(fields) > 0 {
		s.writeValidationError(writer, request, fields)
		return
	}
	page, err := s.store.ListApplications(request.Context(), filter)
	if err != nil {
		s.storeError(writer, request, err)
		return
	}
	items := make([]applicationResponse, 0, len(page.Items))
	for _, application := range page.Items {
		items = append(items, newApplicationResponse(application))
	}
	s.writeJSON(writer, request, http.StatusOK, applicationListResponse{
		Items:      items,
		NextCursor: page.NextCursor,
	})
}

func applicationFilter(request *http.Request) (domain.ApplicationFilter, map[string]string) {
	fields := map[string]string{}
	query := request.URL.Query()
	filter := domain.ApplicationFilter{
		ProfileID: strings.TrimSpace(query.Get("profileId")),
		Search:    strings.TrimSpace(query.Get("q")),
		Limit:     50,
	}
	if !validID(filter.ProfileID) {
		fields["profileId"] = "Choose a valid profile."
	}
	if value := query.Get("status"); value != "" {
		status, err := domain.ParseStatus(value)
		if err != nil {
			fields["status"] = "Choose a valid application status."
		} else {
			filter.Status = &status
		}
	}
	if utf8.RuneCountInString(filter.Search) > 200 {
		fields["q"] = "Use at most 200 characters."
	}
	if value := query.Get("cursor"); value != "" {
		cursor, err := domain.DecodeCursor(value)
		if err != nil {
			fields["cursor"] = "This cursor is invalid or expired."
		} else {
			filter.Cursor = &cursor
		}
	}
	if value := query.Get("limit"); value != "" {
		limit, err := strconv.Atoi(value)
		if err != nil || limit < 1 || limit > 100 {
			fields["limit"] = "Choose a limit between 1 and 100."
		} else {
			filter.Limit = limit
		}
	}
	return filter, fields
}

func (s *Server) handleGetApplication(writer http.ResponseWriter, request *http.Request) {
	id := request.PathValue("id")
	profileID := strings.TrimSpace(request.URL.Query().Get("profileId"))
	if !validID(id) || !validID(profileID) {
		s.writeValidationError(writer, request, map[string]string{"profileId": "Choose a valid application and profile."})
		return
	}
	application, err := s.store.GetApplication(request.Context(), id, profileID)
	if err != nil {
		s.storeError(writer, request, err)
		return
	}
	s.writeApplication(writer, request, http.StatusOK, application)
}

func (s *Server) handleCreateApplication(writer http.ResponseWriter, request *http.Request) {
	idempotencyKey := request.Header.Get("Idempotency-Key")
	if !validIdempotencyKey(idempotencyKey) {
		s.writeValidationError(writer, request, map[string]string{
			"Idempotency-Key": "Use 16–128 visible ASCII characters without spaces.",
		})
		return
	}
	var input createApplicationRequest
	if apiErr := s.decodeJSON(writer, request, &input, 128*1024); apiErr != nil {
		s.writeAPIError(writer, request, *apiErr)
		return
	}
	command, fields := parseCreateApplication(input, s.now().UTC())
	if input.PostingID != "" || input.StartupID != "" || input.LinkRevision != "" {
		if !s.config.WorkspaceApplications || input.PostingID != "" && !s.config.WorkspacePostings || input.StartupID != "" && !s.config.WorkspaceStartups {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		if (input.PostingID == "") == (input.StartupID == "") || input.PositionID != "" || input.PositionRevision != "" || !customID(command.ProfileID) || !customID(input.PostingID+input.StartupID) || !draftRevision.MatchString(input.LinkRevision) {
			fields["linkRevision"] = "Choose one current posting or startup."
		}
		command.PostingID, command.StartupID, command.LinkRevision = input.PostingID, input.StartupID, input.LinkRevision
	}
	if input.PositionID != "" || input.PositionRevision != "" {
		if !s.config.Positions {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		rev, err := domain.ParseDocumentRevision(input.PositionRevision)
		if err != nil || !validID(input.PositionID) || !validID(command.ProfileID) || command.Status != domain.StatusDraft || input.Posting != "" || input.PostingURL != "" {
			fields["positionId"] = "Choose a current position and profile for the draft."
		}
		command.PositionID, command.PositionRevision = input.PositionID, rev.UTC().Format(time.RFC3339Nano)
	}
	if len(fields) > 0 {
		s.writeValidationError(writer, request, fields)
		return
	}
	identity := identityFrom(request)
	command.TokenID = identity.ID
	command.IdempotencyKey = idempotencyKey
	application, replayed, err := s.store.CreateTrackedApplication(request.Context(), command, s.now().UTC())
	if errors.Is(err, store.ErrValidation) {
		s.writeValidationError(writer, request, map[string]string{"profileId": "Choose an existing profile."})
		return
	}
	if err != nil {
		s.storeError(writer, request, err)
		return
	}
	if replayed {
		writer.Header().Set("Idempotency-Replayed", "true")
	}
	profileID := ""
	if application.ProfileID != nil {
		profileID = *application.ProfileID
	}
	writer.Header().Set("Location", fmt.Sprintf(
		"/api/mobile/v1/applications/%s?profileId=%s",
		url.PathEscape(application.ID),
		url.QueryEscape(profileID),
	))
	status := http.StatusCreated
	if replayed {
		status = http.StatusOK
	}
	s.writeApplication(writer, request, status, application)
}

func parseCreateApplication(
	input createApplicationRequest,
	now time.Time,
) (domain.TrackedApplication, map[string]string) {
	fields := map[string]string{}
	command := domain.TrackedApplication{
		Posting:   strings.TrimSpace(input.Posting),
		Company:   strings.TrimSpace(input.Company),
		Role:      strings.TrimSpace(input.Role),
		Location:  strings.TrimSpace(input.Location),
		Mode:      strings.TrimSpace(input.Mode),
		Salary:    strings.TrimSpace(input.Salary),
		Note:      input.Note,
		ProfileID: strings.TrimSpace(input.ProfileID),
	}
	validateLength(fields, "posting", command.Posting, 100_000)
	validateLength(fields, "company", command.Company, 200)
	validateLength(fields, "role", command.Role, 200)
	validateLength(fields, "location", command.Location, 200)
	validateLength(fields, "mode", command.Mode, 200)
	validateLength(fields, "salary", command.Salary, 200)
	validateLength(fields, "note", command.Note, 5000)
	validateLength(fields, "profileId", command.ProfileID, 100)
	validateLength(fields, "postingUrl", input.PostingURL, 2000)
	if command.Company == "" && command.Role == "" {
		fields["company"] = "Give the company or the role."
	}
	link, err := normalizePostingLink(input.PostingURL)
	if err != nil {
		fields["postingUrl"] = "Enter a valid http(s) address or leave it empty."
	} else {
		command.PostingURL = link
	}
	status, err := domain.ParseStatus(input.Status)
	if err != nil {
		fields["status"] = "Choose a valid application status."
	} else {
		command.Status = status
	}
	sent := command.Status != domain.StatusDraft && command.Status != domain.StatusUnknown
	if sent && (input.SentOn == nil || strings.TrimSpace(*input.SentOn) == "") {
		fields["sentOn"] = "Give the day you sent it."
	}
	if input.SentOn != nil && strings.TrimSpace(*input.SentOn) != "" {
		date, dateErr := time.Parse("2006-01-02", strings.TrimSpace(*input.SentOn))
		if dateErr != nil {
			fields["sentOn"] = "Use a date in YYYY-MM-DD form."
		} else if sent {
			noon := date.Add(12 * time.Hour)
			command.SentOn = &noon
			if date.After(now.Add(24 * time.Hour)) {
				fields["sentOn"] = "The day you sent it cannot be in the future."
			}
		}
	}
	if input.Deadline != nil && strings.TrimSpace(*input.Deadline) != "" {
		date, dateErr := time.Parse("2006-01-02", strings.TrimSpace(*input.Deadline))
		if dateErr != nil {
			fields["deadline"] = "Use a date in YYYY-MM-DD form."
		} else {
			command.Deadline = &date
		}
	}
	return command, fields
}

func validateLength(fields map[string]string, field, value string, maximum int) {
	if utf8.RuneCountInString(value) > maximum {
		fields[field] = fmt.Sprintf("Use at most %d characters.", maximum)
	}
}

func normalizePostingLink(value string) (string, error) {
	link := strings.TrimSpace(value)
	if link == "" {
		return "", nil
	}
	if !postingSchemePattern.MatchString(link) {
		link = "https://" + link
	}
	parsed, err := url.Parse(link)
	if err == nil {
		parsed.Scheme = strings.ToLower(parsed.Scheme)
	}
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("invalid posting URL")
	}
	if parsed.Path == "" {
		parsed.Path = "/"
	}
	return parsed.String(), nil
}

func validIdempotencyKey(value string) bool {
	if len(value) < 16 || len(value) > 128 {
		return false
	}
	for index := 0; index < len(value); index++ {
		if value[index] < 0x21 || value[index] > 0x7e {
			return false
		}
	}
	return true
}

func (s *Server) handleChangeStatus(writer http.ResponseWriter, request *http.Request) {
	id := request.PathValue("id")
	if !validID(id) {
		s.storeError(writer, request, store.ErrNotFound)
		return
	}
	var input statusChangeRequest
	if apiErr := s.decodeJSON(writer, request, &input, 8192); apiErr != nil {
		s.writeAPIError(writer, request, *apiErr)
		return
	}
	fields := map[string]string{}
	input.ProfileID = strings.TrimSpace(input.ProfileID)
	input.SentVia = strings.TrimSpace(input.SentVia)
	if !domain.ValidSentVia(input.SentVia) {
		fields["sentVia"] = "Choose how it was sent, or leave it empty."
	}
	if !validID(input.ProfileID) {
		fields["profileId"] = "Choose a valid profile."
	}
	status, err := domain.ParseStatus(input.Status)
	if err != nil {
		fields["status"] = "Choose a valid application status."
	}
	expected, err := time.Parse(time.RFC3339Nano, input.ExpectedUpdatedAt)
	if err != nil || expected.IsZero() {
		fields["expectedUpdatedAt"] = "Refresh the application and supply its current revision."
	}
	if len(fields) > 0 {
		s.writeValidationError(writer, request, fields)
		return
	}
	application, err := s.store.ChangeApplicationStatus(request.Context(), domain.StatusChangeInput{
		ApplicationID:     id,
		ProfileID:         input.ProfileID,
		To:                status,
		ExpectedUpdatedAt: expected,
		Now:               s.now().UTC(),
		SentVia:           input.SentVia,
	})
	if err != nil {
		s.storeError(writer, request, err)
		return
	}
	s.writeApplication(writer, request, http.StatusOK, application)
}

func (s *Server) writeApplication(
	writer http.ResponseWriter,
	request *http.Request,
	status int,
	application domain.Application,
) {
	writer.Header().Set("ETag", `"`+application.UpdatedAt.UTC().Format(time.RFC3339Nano)+`"`)
	s.writeJSON(writer, request, status, newApplicationResponse(application))
}

func newApplicationResponse(application domain.Application) applicationResponse {
	return applicationResponse{
		ID:              application.ID,
		ProfileID:       application.ProfileID,
		Title:           application.Title,
		Company:         application.Company,
		Role:            application.Role,
		Location:        application.Location,
		Mode:            application.Mode,
		Salary:          application.Salary,
		PostingURL:      application.PostingURL,
		Status:          application.Status,
		FurthestStage:   stagePointer(application.FurthestStage),
		SentAt:          utcPointer(application.SentAt),
		SentVia:         application.SentVia,
		NextInterviewAt: utcPointer(application.NextInterviewAt),
		Deadline:        datePointer(application.Deadline),
		CreatedAt:       application.CreatedAt.UTC(),
		UpdatedAt:       application.UpdatedAt.UTC(),
		Revision:        application.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func stagePointer(stage *domain.FunnelStage) *string {
	if stage == nil {
		return nil
	}
	value := stage.String()
	return &value
}

func utcPointer(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copy := value.UTC()
	return &copy
}

func datePointer(value *time.Time) *string {
	if value == nil {
		return nil
	}
	formatted := value.UTC().Format("2006-01-02")
	return &formatted
}

func (s *Server) writeValidationError(
	writer http.ResponseWriter,
	request *http.Request,
	fields map[string]string,
) {
	s.writeAPIError(writer, request, apiError{
		status:  http.StatusBadRequest,
		code:    "validation_error",
		message: "Check the highlighted fields and try again.",
		fields:  fields,
	})
}
