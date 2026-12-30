package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const LegacyScoreJobType = "mobile-position-score"

func scoreHash(value any) (string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:]), nil
}

func (s *Store) scoreSourceTx(ctx context.Context, tx *sql.Tx, command MobileScoreCommand) (ScoreSource, string, error) {
	if command.TokenID == "" || strings.HasPrefix(command.TokenID, "web_") {
		return ScoreSource{}, "", ErrUnauthorized
	}
	if !validStoredID(command.PositionID, 100) || !validStoredID(command.ProfileID, 100) {
		return ScoreSource{}, "", ErrValidation
	}
	if err := s.requireWritableToken(ctx, tx, command.TokenID, time.Now().UTC()); err != nil {
		return ScoreSource{}, "", err
	}
	if err := s.lockProfile(ctx, tx, command.ProfileID, false); err != nil {
		return ScoreSource{}, "", err
	}
	var source ScoreSource
	var remote sql.NullBool
	var updated timestamp
	var remoteValue *bool
	lock := `SELECT id,source,"externalId",title,company,place,remote,salary,description,"updatedAt"
		FROM "Posting" WHERE id=? AND complete=true AND ` + visiblePosition
	if s.dialect == DialectPostgres {
		lock += ` FOR SHARE`
	}
	err := tx.QueryRowContext(ctx, s.rebind(lock), command.PositionID).Scan(&source.Posting.ID, &source.Posting.Source,
		&source.Posting.ExternalID, &source.Posting.Title, &source.Posting.Company, &source.Posting.Place,
		&remote, &source.Posting.Salary, &source.Posting.Description, &updated)
	if err != nil {
		return ScoreSource{}, "", notFoundOrWrap("score source", err)
	}
	if documentTrim(source.Posting.Description) == "" {
		return ScoreSource{}, "", ErrNotFound
	}
	source.Posting.Revision = updated.Time.UTC()
	if remote.Valid {
		remoteValue = &remote.Bool
	}
	source.Posting.Remote = remoteValue
	if command.Revision != "" {
		revision, parseErr := time.Parse(time.RFC3339Nano, command.Revision)
		if parseErr != nil || !source.Posting.Revision.Equal(revision) {
			return ScoreSource{}, "", ErrConflict
		}
	}
	if err := s.loadScoringProfile(ctx, tx, command.ProfileID, &source); err != nil {
		return ScoreSource{}, "", err
	}
	var score int
	var scoredWith, reasons, redFlags string
	var breakdown jsonColumn
	row := tx.QueryRowContext(ctx, s.rebind(`SELECT score,reasons,"redFlags","scoredWith",breakdown FROM "PostingScore" WHERE source=? AND "externalId"=? AND "profileId"=?`), source.Posting.Source, source.Posting.ExternalID, command.ProfileID)
	err = row.Scan(&score, &reasons, &redFlags, &scoredWith, &breakdown)
	type priorScore struct {
		Score      int             `json:"score"`
		Reasons    json.RawMessage `json:"reasons"`
		RedFlags   json.RawMessage `json:"redFlags"`
		ScoredWith string          `json:"scoredWith"`
		Breakdown  json.RawMessage `json:"breakdown"`
	}
	var prior *priorScore
	if err == nil {
		prior = &priorScore{Score: score, Reasons: json.RawMessage(reasons), RedFlags: json.RawMessage(redFlags), ScoredWith: scoredWith}
		if breakdown.Valid {
			prior.Breakdown = json.RawMessage(breakdown.Raw)
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return ScoreSource{}, "", err
	}
	fingerprint, err := scoreHash(struct {
		Posting ScoringPosting `json:"posting"`
		Profile struct {
			Data      json.RawMessage `json:"data"`
			Levels    any             `json:"levels"`
			Workplace any             `json:"workplace"`
		} `json:"profile"`
		Prior any `json:"prior"`
	}{
		Posting: source.Posting, Prior: prior,
		Profile: struct {
			Data      json.RawMessage `json:"data"`
			Levels    any             `json:"levels"`
			Workplace any             `json:"workplace"`
		}{Data: source.Profile, Levels: source.Levels, Workplace: source.Workplace},
	})
	return source, fingerprint, err
}

func (s *Store) loadScoringProfile(ctx context.Context, tx *sql.Tx, id string, source *ScoreSource) error {
	target, _, err := s.readProfileTarget(ctx, tx, id)
	if err != nil {
		return err
	}
	if target.Levels == nil {
		return ErrConflict
	}
	source.Levels, source.Workplace = *target.Levels, target.Workplace
	settings, headline, summary, err := s.loadSnapshotProfileSettingsTx(ctx, tx, id)
	if err != nil {
		return err
	}
	profile, err := s.loadSnapshotProfileTx(ctx, tx, id, headline, summary, settings)
	if err != nil {
		return err
	}
	source.Profile, err = json.Marshal(profile)
	return err
}
