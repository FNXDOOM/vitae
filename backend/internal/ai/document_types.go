package ai

import (
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

type DocumentExecution = store.DocumentExecution
type DocumentAnswer = store.DocumentAnswer

type ResumePreferences struct {
	ProjectsLimit  int
	ItemsLimit     int
	KeepSkillOrder bool
	ThemeID        string
	Sections       ProfileSectionLayout
	Trimmed        []domain.TrimmedEntry
}
