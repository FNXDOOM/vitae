package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
)

// Global profile data (not a profile's owned rows) has its own deterministic
// fingerprint. Its IDs are shared across copies, unlike the cloned profile
// whose own skills/items get new IDs. Photos are excluded by the loader.
func (s *Store) translationSharedRevision(ctx context.Context, tx *sql.Tx) (string, error) {
	fields, err := s.loadSnapshotProfileFieldsTx(ctx, tx)
	if err != nil {
		return "", err
	}
	basic := snapshotBasicsFromFields(fields, "", "")
	languages, err := querySnapshotRows(ctx, s, tx, `SELECT "id", "name", "level" FROM "Language" ORDER BY "sort" ASC, "createdAt" ASC`, nil,
		func(row rowScanner) (snapshotLanguage, error) {
			var language snapshotLanguage
			err := row.Scan(&language.ID, &language.Name, &language.Level)
			return language, err
		})
	if err != nil {
		return "", err
	}
	facts, err := querySnapshotRows(ctx, s, tx, `SELECT "id", "text" FROM "Fact" WHERE "applicationId" IS NULL ORDER BY "sort" ASC, "createdAt" ASC`, nil,
		func(row rowScanner) (snapshotFact, error) {
			var fact snapshotFact
			err := row.Scan(&fact.ID, &fact.Text)
			return fact, err
		})
	if err != nil {
		return "", err
	}
	encoded, err := json.Marshal(struct {
		Basic     snapshotBasics
		Languages []snapshotLanguage
		Facts     []snapshotFact
	}{basic, languages, facts})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}
