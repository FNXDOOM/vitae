package api

import (
	"net/http"

	"github.com/FNXDOOM/vitae/backend/internal/store"
)

func (s *Server) profileTranslationReady() bool {
	return s.config.Standalone && s.config.IndependentProfileTranslation && s.config.ProfileManagement && s.translationWorker.Running() && s.translationWorker.SupportsProfileTranslation()
}

func (s *Server) handleProfileTranslation(w http.ResponseWriter, r *http.Request, source, name, language, revision string) {
	identity := identityFrom(r)
	if identity.ReadOnly || identity.Web || !s.profileTranslationReady() {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	command := store.TranslationCommand{TokenID: identity.ID, SourceID: source, Key: r.Header.Get("Idempotency-Key"), Name: name, Language: language, Revision: revision}
	result, err := s.store.BeginProfileTranslation(r.Context(), command, s.now().UTC())
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if result.Replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	} else {
		s.translationWorker.Wake()
	}
	code := http.StatusAccepted
	if result.Replayed {
		code = http.StatusOK
	}
	s.writeJSON(w, r, code, store.TranslationReceipt{ProfileID: result.ProfileID, Status: result.Status})
}

func (s *Server) profileTranslationStatus(w http.ResponseWriter, r *http.Request) {
	if !s.config.Standalone || !s.config.IndependentProfileTranslation || identityFrom(r).Web {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	source := r.PathValue("id")
	copy := r.PathValue("copyId")
	if source == "" || copy == "" || len(r.URL.Query()) != 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	result, err := s.store.ProfileTranslationStatus(r.Context(), identityFrom(r).ID, source, copy, s.now().UTC())
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	s.writeJSON(w, r, http.StatusOK, result)
}
