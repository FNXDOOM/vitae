//go:build integration

package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestDocumentReadContract(t *testing.T) {
	t.Parallel()
	environment := storetest.New(t)
	environment.SeedDocuments()
	documents, err := environment.Store.ListDocuments(t.Context(), "app-sent", "profile-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(documents) != 3 || documents[0].ID != "doc-resume" || documents[1].ID != "doc-letter" || documents[2].ID != "doc-email" {
		t.Fatalf("document order = %+v", documents)
	}
	if documents[0].VersionCount != 2 || len(documents[0].Trimmed) != 2 || !documents[0].UpdatedAt.Equal(environment.Now.Add(-2*time.Hour)) {
		t.Errorf("document summary = %+v", documents[0])
	}

	resume, err := environment.Store.GetDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindResume)
	if err != nil {
		t.Fatal(err)
	}
	if len(resume.Units) != 2 || resume.Units[0].Unverified == nil || (*resume.Units[0].Unverified)[0] != "Check" || resume.Units[0].Serves == nil || (*resume.Units[0].Serves)[0].Requirements[0] != "Go" {
		t.Errorf("resume units = %+v", resume.Units)
	}
	if len(resume.Trimmed) != 2 || resume.Trimmed[0].Index == nil || *resume.Trimmed[0].Index != 1 || resume.Trimmed[0].ByHand == nil || resume.Trimmed[1].Lines == nil || len(*resume.Trimmed[1].Lines) != 1 {
		t.Errorf("resume trimming = %+v", resume.Trimmed)
	}
	if resume.WrittenWith == nil || *resume.WrittenWith != "tailor-resume@1" || resume.ThemeID != nil {
		t.Errorf("resume provenance = %+v", resume)
	}
	letter, err := environment.Store.GetDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindCoverLetter)
	if err != nil {
		t.Fatal(err)
	}
	if letter.Units == nil || len(letter.Units) != 0 || letter.Trimmed != nil {
		t.Errorf("empty letter content = units %#v, trimmed %#v", letter.Units, letter.Trimmed)
	}

	versions, err := environment.Store.ListDocumentVersions(t.Context(), "app-sent", "profile-1", domain.DocumentKindResume)
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != 2 || versions[0].ID != "ver-new" || versions[1].ID != "ver-old" || versions[0].Units != nil || versions[1].Units != nil {
		t.Fatalf("version list = %+v", versions)
	}
	if versions[0].Cause != domain.VersionCauseRefined || versions[0].Detail != "Sharper" || versions[0].WrittenWith == nil || *versions[0].WrittenWith != "refine@2+own" {
		t.Errorf("newest version = %+v", versions[0])
	}
	old, err := environment.Store.GetDocumentVersion(t.Context(), domain.DocumentVersionScope{
		ApplicationID: "app-sent",
		ProfileID:     "profile-1",
		Kind:          domain.DocumentKindResume,
		VersionID:     "ver-old",
	})
	if err != nil {
		t.Fatal(err)
	}
	if old.DocumentID != "doc-resume" || old.Kind != domain.DocumentKindResume || len(old.Units) != 1 || old.Units[0].Text != "Old summary" || !old.CreatedAt.Equal(environment.Now.Add(-5*time.Hour)) {
		t.Errorf("old version = %+v", old)
	}

	for _, test := range []struct {
		name string
		call func() error
	}{
		{name: "cross profile documents", call: func() error {
			_, err := environment.Store.ListDocuments(t.Context(), "app-sent", "profile-2")
			return err
		}},
		{name: "cross kind version", call: func() error {
			_, err := environment.Store.GetDocumentVersion(t.Context(), domain.DocumentVersionScope{ApplicationID: "app-sent", ProfileID: "profile-1", Kind: domain.DocumentKindCoverLetter, VersionID: "ver-old"})
			return err
		}},
		{name: "cross application version", call: func() error {
			_, err := environment.Store.GetDocumentVersion(t.Context(), domain.DocumentVersionScope{ApplicationID: "app-other", ProfileID: "profile-2", Kind: domain.DocumentKindResume, VersionID: "ver-old"})
			return err
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := test.call(); !errors.Is(err, store.ErrNotFound) {
				t.Errorf("error = %v, want not found", err)
			}
		})
	}
}

func TestDocumentLayoutScope(t *testing.T) {
	t.Parallel()
	e := storetest.New(t)
	e.SeedDocuments()
	for _, test := range []struct {
		name, app, profile string
		kind               domain.DocumentKind
		want               error
	}{
		{"wrong profile", "app-sent", "profile-2", domain.DocumentKindResume, store.ErrNotFound},
		{"missing profile", "app-sent", "", domain.DocumentKindResume, store.ErrValidation},
		{"missing document", "app-empty", "profile-1", domain.DocumentKindResume, store.ErrNotFound},
		{"archived", "app-archived", "profile-1", domain.DocumentKindResume, store.ErrNotFound},
		{"awaiting review", "app-review", "profile-1", domain.DocumentKindResume, store.ErrNotFound},
		{"orphan", "app-orphan", "profile-1", domain.DocumentKindResume, store.ErrNotFound},
		{"email", "app-sent", "profile-1", domain.DocumentKindEmail, store.ErrValidation},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := e.Store.GetDocumentLayout(t.Context(), test.app, test.profile, test.kind)
			if !errors.Is(err, test.want) {
				t.Fatalf("layout error = %v, want %v", err, test.want)
			}
			_, err = e.Store.GetDocumentRenderContext(t.Context(), test.app, test.profile, test.kind, e.Now)
			if !errors.Is(err, test.want) {
				t.Fatalf("render error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestDocumentReadScopeAndInvalidContent(t *testing.T) {
	t.Parallel()
	environment := storetest.New(t)
	environment.SeedDocuments()
	empty, err := environment.Store.ListDocuments(t.Context(), "app-empty", "profile-1")
	if err != nil || empty == nil || len(empty) != 0 {
		t.Errorf("empty documents = %#v, %v", empty, err)
	}
	if _, err := environment.Store.GetDocument(t.Context(), "app-empty", "profile-1", domain.DocumentKindResume); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("empty document error = %v", err)
	}
	if _, err := environment.Store.ListDocumentVersions(t.Context(), "app-empty", "profile-1", domain.DocumentKindResume); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("empty versions error = %v", err)
	}

	invalid, err := environment.Store.GetDocument(t.Context(), "app-invalid", "profile-1", domain.DocumentKindResume)
	if err != nil {
		t.Fatal(err)
	}
	if invalid.Units != nil || invalid.Trimmed != nil || invalid.VersionCount != 1 {
		t.Errorf("invalid document content = %+v", invalid)
	}
	if _, err := environment.Store.GetDocumentRenderContext(t.Context(), "app-invalid", "profile-1", domain.DocumentKindResume, environment.Now); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("invalid document render error = %v", err)
	}
	versions, err := environment.Store.ListDocumentVersions(t.Context(), "app-invalid", "profile-1", domain.DocumentKindResume)
	if err != nil || len(versions) != 1 || versions[0].ID != "ver-invalid" {
		t.Fatalf("invalid version metadata = %+v, %v", versions, err)
	}
	version, err := environment.Store.GetDocumentVersion(t.Context(), domain.DocumentVersionScope{
		ApplicationID: "app-invalid",
		ProfileID:     "profile-1",
		Kind:          domain.DocumentKindResume,
		VersionID:     "ver-invalid",
	})
	if err != nil || version.Units != nil {
		t.Errorf("invalid version content = %+v, %v", version, err)
	}

	for _, applicationID := range []string{"app-archived", "app-review", "app-orphan"} {
		if _, err := environment.Store.ListDocuments(t.Context(), applicationID, "profile-1"); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s error = %v, want not found", applicationID, err)
		}
	}
	if _, err := environment.Store.ListDocuments(t.Context(), "app-other", "profile-1"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("cross-profile error = %v", err)
	}
	other, err := environment.Store.ListDocuments(t.Context(), "app-other", "profile-2")
	if err != nil || len(other) != 1 || other[0].ID != "doc-other" {
		t.Errorf("other profile documents = %+v, %v", other, err)
	}
	if _, err := environment.Store.GetDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKind("PDF")); !errors.Is(err, store.ErrValidation) {
		t.Errorf("invalid kind error = %v", err)
	}
}
