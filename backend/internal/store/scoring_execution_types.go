package store

import (
	"encoding/json"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// Source fields are interchangeable with the live mobile scoring command;
// no browser-cookie identity or generic Job state is admitted here.
type MobileScoreCommand struct {
	TokenID, PositionID, ProfileID string
	Revision, RequestKey string
}

type ScoreResult struct {
	Status string `json:"status"`
	Score *int `json:"score"`
	Replayed bool `json:"-"`
}

type ScoringPosting struct {
	ID, Source, ExternalID string
	Title, Company, Place, Salary, Description string
	Remote *bool
	Revision time.Time
}

// RawProfile includes identity/contact data only for the source fingerprint.
// Scoring input construction never emits it to an external caller/provider.
type ScoreSource struct {
	requirementSettings map[string]string
	Posting ScoringPosting
	Profile json.RawMessage
	Levels domain.ProfileLevels
	Workplace domain.Workplace
}

type MobileScoreInput struct {
	PositionID string `json:"positionId"`
	ProfileID string `json:"profileId"`
	TokenID string `json:"tokenId"`
	Revision string `json:"revision"`
	Snapshot string `json:"snapshot"`
	Scorer string `json:"scorer"`
}

type MobileScoreExecution struct {
	JobID string
	Scope MobileScoreCommand
	Slot string
	Source ScoreSource
	Snapshot string
	Scorer string
	StartedAt time.Time
	ProviderStarted bool
}

type ScoreAnswer struct {
	Fit ScoreFit
	ScoredWith string
}
