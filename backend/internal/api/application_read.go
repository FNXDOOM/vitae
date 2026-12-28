package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

type mailHeader struct {
	Subject   string    `json:"subject"`
	Direction string    `json:"direction"`
	SentAt    time.Time `json:"sentAt"`
}

type calendarInterview struct {
	Start time.Time  `json:"start"`
	End   *time.Time `json:"end"`
	Place string     `json:"place"`
}

var mobileResourceID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,100}$`)

func (s *Server) pdfReady() bool {
	if !s.config.PDFRead {
		return false
	}
	if s.config.Standalone {
		return s.pdfRenderer != nil
	}
	return s.config.NextInternalURL != ""
}

func (s *Server) basePDFReady() bool {
	return s.config.Standalone && s.config.BasePDF && s.pdfReady()
}

func (s *Server) pdfArchiveReady() bool {
	return s.config.Standalone && s.config.PDFArchive && s.pdfReady()
}

func (s *Server) pdfProfile(w http.ResponseWriter, r *http.Request) string {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query) != 1 || len(query["profileId"]) != 1 || !mobileResourceID.MatchString(query.Get("profileId")) {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose one profile."})
		return ""
	}
	return query.Get("profileId")
}

func (s *Server) pdfArchive(w http.ResponseWriter, r *http.Request) {
	profile := s.pdfProfile(w, r)
	if profile == "" {
		return
	}
	select {
	case s.archiveSlot <- struct{}{}:
		defer func() { <-s.archiveSlot }()
	default:
		s.writeAPIError(w, r, apiError{status: 429, code: "archive_busy", message: "Another PDF export is running."})
		return
	}
	// Extend only this authenticated response, leaving ordinary requests at 30s.
	const budget = 2 * time.Minute
	controller := http.NewResponseController(w)
	err := controller.SetWriteDeadline(time.Now().Add(budget + 30*time.Second))
	if err != nil && !errors.Is(err, http.ErrNotSupported) {
		s.storeError(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), budget)
	defer cancel()
	file, err := s.store.RenderPDFArchive(ctx, identityFrom(r).ID, profile, s.now, s.pdfRenderer)
	if errors.Is(err, context.DeadlineExceeded) {
		err = store.ErrPDFRender
	}
	if errors.Is(err, store.ErrPDFTooLarge) {
		s.writeAPIError(w, r, apiError{status: 413, code: "archive_too_large", message: "The export exceeds the PDF archive limits."})
		return
	}
	if err != nil {
		s.writePDF(w, r, store.PDFDownload{}, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Length", strconv.Itoa(len(file.Body)))
	w.Header().Set("Content-Disposition", file.ContentDisposition)
	_, _ = w.Write(file.Body)
}

func (s *Server) basePDF(w http.ResponseWriter, r *http.Request) {
	profile := s.pdfProfile(w, r)
	if profile == "" {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	download, err := s.store.RenderBasePDF(ctx, identityFrom(r).ID, profile, s.now, s.pdfRenderer)
	if errors.Is(err, context.DeadlineExceeded) {
		err = store.ErrPDFRender
	}
	s.writePDF(w, r, download, err)
}

func (s *Server) writePDF(w http.ResponseWriter, r *http.Request, download store.PDFDownload, err error) {
	switch {
	case errors.Is(err, store.ErrPDFTooLarge):
		s.writeAPIError(w, r, apiError{status: http.StatusRequestEntityTooLarge, code: "pdf_too_large", message: "The PDF exceeds the mobile download limit."})
	case errors.Is(err, store.ErrPDFRender):
		s.writeAPIError(w, r, apiError{status: http.StatusBadGateway, code: "pdf_unavailable", message: "The PDF could not be rendered. Try again."})
	case err != nil:
		s.storeError(w, r, err)
	default:
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", download.ContentDisposition)
		_, _ = w.Write(download.Body)
	}
}

func (s *Server) pdfStylesReady() bool {
	if s.config.Standalone {
		return s.config.PDFStyles
	}
	return s.config.PDFRead && s.config.NextInternalURL != ""
}

func (s *Server) applicationRead(operation string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		enabled := map[string]bool{"pdf": s.config.PDFRead, "styles": s.pdfStylesReady(), "gmail": s.config.GmailRead, "inbox": s.config.GmailRead, "calendar": s.config.CalendarRead}
		local := s.config.Standalone && (operation == "gmail" || operation == "inbox" || operation == "styles" || operation == "pdf" && s.pdfRenderer != nil)
		if !enabled[operation] || (!local && s.config.NextInternalURL == "") || operation == "pdf" && !s.pdfReady() {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		app, profile, fields := documentScopeFields(r)
		query, err := url.ParseQuery(r.URL.RawQuery)
		var pdfRevision time.Time
		command := map[string]any{"applicationId": app, "profileId": profile, "operation": operation}
		if operation == "inbox" {
			delete(fields, "id")
			delete(command, "applicationId")
		}
		expected := 1
		if operation == "pdf" {
			expected++
			kind := documentRequestKind(r, fields)
			if kind != "RESUME" && kind != "COVER_LETTER" {
				fields["kind"] = "Choose a resume or cover letter."
			}
			revision, parseErr := domain.ParseDocumentRevision(query.Get("revision"))
			pdfRevision = revision
			if len(query["revision"]) != 1 || parseErr != nil || pdfRevision.Nanosecond()%1000000 != 0 {
				fields["revision"] = "Send a valid document revision."
			}
			command["revision"], command["kind"] = pdfRevision, kind
			for _, key := range []string{"themeId", "headFont", "bodyFont"} {
				if values, ok := query[key]; ok {
					expected++
					if len(values) != 1 || !mobileResourceID.MatchString(values[0]) {
						fields[key] = "Choose one PDF style option."
						continue
					}
					command[key] = values[0]
				}
			}
		}
		if err != nil || len(query) != expected || len(query["profileId"]) != 1 {
			fields["profileId"] = "Choose one profile."
		}
		if len(fields) > 0 {
			s.writeValidationError(w, r, fields)
			return
		}
		if local {
			if !mobileResourceID.MatchString(profile) || (operation != "inbox" && !mobileResourceID.MatchString(app)) {
				s.writeValidationError(w, r, map[string]string{"profileId": "Choose a valid profile and application."})
				return
			}
			if operation == "pdf" {
				download, renderErr := s.store.RenderPDF(r.Context(), store.PDFRequest{
					TokenID: identityFrom(r).ID, ProfileID: profile, ApplicationID: app,
					Kind: domain.DocumentKind(documentRequestKind(r, map[string]string{})), Revision: pdfRevision,
					Style: store.PDFStyle{ThemeID: query.Get("themeId"), HeadFont: query.Get("headFont"), BodyFont: query.Get("bodyFont")},
				}, s.now, func(ctx context.Context, doc store.DocumentRenderContext) ([]byte, error) {
					html, err := doc.PrintHTML()
					if err != nil {
						return nil, err
					}
					return s.pdfRenderer(ctx, html)
				})
				s.writePDF(w, r, download, renderErr)
				return
			}
			if operation == "styles" {
				catalog, err := s.store.PDFStyles(r.Context(), identityFrom(r).ID, profile, app, s.now().UTC())
				if err != nil {
					s.storeError(w, r, err)
					return
				}
				s.writeJSON(w, r, http.StatusOK, catalog)
				return
			}
			items, err := s.store.SavedMailHeaders(r.Context(), identityFrom(r).ID, profile, app, s.now().UTC())
			if err != nil {
				s.storeError(w, r, err)
				return
			}
			s.writeJSON(w, r, 200, map[string]any{"items": items})
			return
		}
		reply, err := s.postMobileInternal(r.Context(), r.Header.Get("Authorization"), auth.MobileReadPath, command)
		if err != nil {
			s.writeReadError(w, r, err)
			return
		}
		if reply.status == 200 && !reply.replayed {
			if operation == "pdf" {
				if strings.HasPrefix(reply.filename, "attachment;") && bytes.HasPrefix(reply.body, []byte("%PDF-")) &&
					bytes.HasSuffix(bytes.TrimSpace(reply.body), []byte("%%EOF")) {
					w.Header().Set("Content-Type", "application/pdf")
					w.Header().Set("Content-Disposition", reply.filename)
					_, _ = w.Write(reply.body)
					return
				}
			} else if data := decodeApplicationRead(operation, reply.body); data != nil {
				s.writeJSON(w, r, 200, data)
				return
			}
		}
		s.writeReadError(w, r, errRegenerationUnavailable)
	}
}

func (s *Server) writeReadError(w http.ResponseWriter, r *http.Request, err error) {
	var rejected *regenerationInternalStatusError
	if errors.As(err, &rejected) {
		switch rejected.status {
		case 400, 401, 404, 409:
			s.writeInternalError(w, r, err, false)
			return
		case 403:
			s.writeAPIError(w, r, apiError{status: 403, code: "access_denied", message: "Check your connected account permissions."})
			return
		case 413:
			s.writeAPIError(w, r, apiError{status: 413, code: "pdf_too_large", message: "The PDF exceeds the mobile download limit."})
			return
		}
	}
	s.writeAPIError(w, r, apiError{status: 502, code: "backend_unavailable", message: "Could not load the requested item."})
}

func decodeApplicationRead(operation string, body []byte) any {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if operation == "styles" {
		var data domain.PDFStyles
		if !json.Valid(body) || decoder.Decode(&data) != nil || data.Themes == nil || len(data.Fonts) == 0 {
			return nil
		}
		for _, choices := range [][]domain.PDFChoice{data.Themes, data.Fonts} {
			seen := map[string]bool{}
			for _, item := range choices {
				if seen[item.ID] || !mobileResourceID.MatchString(item.ID) || strings.TrimSpace(item.Name) == "" {
					return nil
				}
				seen[item.ID] = true
			}
		}
		return data
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil || len(fields) != 1 {
		return nil
	}
	if operation == "inbox" && fields["items"] != nil {
		var data struct {
			Items []struct {
				ApplicationID string    `json:"applicationId"`
				Subject       string    `json:"subject"`
				SentAt        time.Time `json:"sentAt"`
			} `json:"items"`
		}
		if decoder.Decode(&data) != nil || data.Items == nil || len(data.Items) > 20 {
			return nil
		}
		for _, item := range data.Items {
			if !validID(item.ApplicationID) || item.SentAt.IsZero() || len([]rune(item.Subject)) > 300 {
				return nil
			}
		}
		return data
	}
	if operation == "gmail" && fields["items"] != nil {
		var data struct {
			Items []mailHeader `json:"items"`
		}
		if decoder.Decode(&data) != nil || data.Items == nil || len(data.Items) > 20 {
			return nil
		}
		for _, item := range data.Items {
			if item.SentAt.IsZero() || (item.Direction != "INCOMING" && item.Direction != "OUTGOING") {
				return nil
			}
		}
		return data
	}
	if operation == "calendar" && fields["event"] != nil {
		var data struct {
			Event *calendarInterview `json:"event"`
		}
		if decoder.Decode(&data) == nil && (data.Event == nil || !data.Event.Start.IsZero()) {
			return data
		}
	}
	return nil
}
