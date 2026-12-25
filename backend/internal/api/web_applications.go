package api

import (
	"net/http"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// These installation-wide web actions require a browser session. Device
// pairings are scoped differently and cannot invoke them through the bridge.
func (s *Server) rememberListView(w http.ResponseWriter, r *http.Request) {
	var input struct {
		View   string  `json:"view"`
		Sort   string  `json:"sort"`
		Status *string `json:"status"`
	}
	if e := s.decodeJSON(w, r, &input, 1024); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	valid := input.View == "list" || input.View == "board"
	switch strings.TrimPrefix(input.Sort, "-") {
	case "role", "status", "match", "location", "sent", "updated":
	default:
		valid = false
	}
	if input.Status != nil && *input.Status != "closed" {
		status, err := domain.ParseStatus(strings.ToUpper(*input.Status))
		valid = valid && err == nil && *input.Status == strings.ToLower(status.String())
	}
	if !valid {
		s.writeValidationError(w, r, map[string]string{"view": "Check the view, sort and status."})
		return
	}
	if err := s.store.RememberListView(r.Context(), input.View, input.Sort, input.Status, s.now()); err != nil {
		s.storeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) reorderBoard(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Status domain.Status `json:"status"`
		IDs    []string      `json:"ids"`
	}
	if e := s.decodeJSON(w, r, &input, 1<<20); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	if input.Status == domain.StatusUnknown || len(input.IDs) == 0 {
		s.writeValidationError(w, r, map[string]string{"ids": "Choose a column and at least one card."})
		return
	}
	for _, id := range input.IDs {
		if !validID(id) {
			s.writeValidationError(w, r, map[string]string{"ids": "Check the card IDs."})
			return
		}
	}
	if err := s.store.ReorderBoard(r.Context(), input.Status, input.IDs); err != nil {
		s.storeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
