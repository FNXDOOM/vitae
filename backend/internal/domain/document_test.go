package domain_test

import (
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestParseDocumentKind(t *testing.T) {
	t.Parallel()
	for _, value := range []string{"RESUME", "COVER_LETTER", "EMAIL"} {
		kind, err := domain.ParseDocumentKind(value)
		if err != nil || string(kind) != value {
			t.Errorf("ParseDocumentKind(%q) = %q, %v", value, kind, err)
		}
	}
	for _, value := range []string{"", "resume", "COVERLETTER", "PDF"} {
		if _, err := domain.ParseDocumentKind(value); err == nil {
			t.Errorf("ParseDocumentKind(%q) accepted invalid kind", value)
		}
	}
}

func TestParseVersionCause(t *testing.T) {
	t.Parallel()
	for _, value := range []string{"WRITTEN", "TRIMMED", "REGENERATED", "REFINED", "UNDONE", "BEFORE_RESTORE", "RESTORED", "BY_HAND"} {
		cause, err := domain.ParseVersionCause(value)
		if err != nil || string(cause) != value {
			t.Errorf("ParseVersionCause(%q) = %q, %v", value, cause, err)
		}
	}
	for _, value := range []string{"", "written", "DELETED"} {
		if _, err := domain.ParseVersionCause(value); err == nil {
			t.Errorf("ParseVersionCause(%q) accepted invalid cause", value)
		}
	}
}
