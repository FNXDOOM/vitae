package domain

import (
	"fmt"
	"time"
)

// DocumentKind identifies one of the three documents owned by an application.
type DocumentKind string

const (
	DocumentKindResume      DocumentKind = "RESUME"
	DocumentKindCoverLetter DocumentKind = "COVER_LETTER"
	DocumentKindEmail       DocumentKind = "EMAIL"
)

func ParseDocumentKind(value string) (DocumentKind, error) {
	switch DocumentKind(value) {
	case DocumentKindResume, DocumentKindCoverLetter, DocumentKindEmail:
		return DocumentKind(value), nil
	default:
		return "", fmt.Errorf("unknown document kind %q", value)
	}
}

// VersionCause is the reason a document version was retained.
type VersionCause string

const (
	VersionCauseWritten       VersionCause = "WRITTEN"
	VersionCauseTrimmed       VersionCause = "TRIMMED"
	VersionCauseRegenerated   VersionCause = "REGENERATED"
	VersionCauseRefined       VersionCause = "REFINED"
	VersionCauseUndone        VersionCause = "UNDONE"
	VersionCauseBeforeRestore VersionCause = "BEFORE_RESTORE"
	VersionCauseRestored      VersionCause = "RESTORED"
	VersionCauseByHand        VersionCause = "BY_HAND"
)

func ParseVersionCause(value string) (VersionCause, error) {
	switch VersionCause(value) {
	case VersionCauseWritten,
		VersionCauseTrimmed,
		VersionCauseRegenerated,
		VersionCauseRefined,
		VersionCauseUndone,
		VersionCauseBeforeRestore,
		VersionCauseRestored,
		VersionCauseByHand:
		return VersionCause(value), nil
	default:
		return "", fmt.Errorf("unknown version cause %q", value)
	}
}

// DocumentUnitServes maps one rendered line to the posting requirements it serves.
type DocumentUnitServes struct {
	Line         string   `json:"line"`
	Requirements []string `json:"requirements"`
}

// DocumentUnit is one editable part of a tailored document. Pointer slices
// preserve an explicitly present empty optional array versus an absent field.
type DocumentUnit struct {
	ID         string                `json:"id"`
	Label      string                `json:"label"`
	Text       string                `json:"text"`
	Unverified *[]string             `json:"unverified,omitempty"`
	Serves     *[]DocumentUnitServes `json:"serves,omitempty"`
}

// TrimmedEntry is either a whole omitted unit or omitted bullets from a unit.
// Only fields belonging to Kind are populated and serialized.
type TrimmedEntry struct {
	Kind         string        `json:"kind"`
	Unit         *DocumentUnit `json:"unit,omitempty"`
	Index        *int          `json:"index,omitempty"`
	ByHand       *bool         `json:"byHand,omitempty"`
	LessRelevant *bool         `json:"lessRelevant,omitempty"`
	UnitID       *string       `json:"unitId,omitempty"`
	Label        *string       `json:"label,omitempty"`
	Lines        *[]string     `json:"lines,omitempty"`
}

// Document is the persisted content and current metadata of one tailored document.
// A nil Units slice means unreadable JSON; a non-nil empty slice is valid content.
// A nil Trimmed slice represents SQL NULL, unreadable JSON, or an empty array.
type Document struct {
	ID            string
	ApplicationID string
	Kind          DocumentKind
	Units         []DocumentUnit
	ThemeID       *string
	WrittenWith   *string
	Trimmed       []TrimmedEntry
	UpdatedAt     time.Time
	VersionCount  int
}

// DocumentVersion is one retained version. Units are loaded only for detail reads.
type DocumentVersion struct {
	ID          string
	DocumentID  string
	Kind        DocumentKind
	Units       []DocumentUnit
	Cause       VersionCause
	Detail      string
	WrittenWith *string
	CreatedAt   time.Time
}

// DocumentVersionScope identifies a version within its explicit ownership path.
type DocumentVersionScope struct {
	ApplicationID string
	ProfileID     string
	Kind          DocumentKind
	VersionID     string
}
