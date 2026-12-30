package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
)

// UnitProfileJSON resolves the same pinned profile used for tailoring. Frozen
// applications retain their captured profile; live applications read current,
// ordered profile data. No internal photo or encrypted secret is added.
func (s *Store) UnitProfileJSON(ctx context.Context, execution UnitExecution) (json.RawMessage, error) {
	if existing, _, _, ok := readExistingSnapshot(jsonColumn{Raw: execution.Frozen, Valid: len(execution.Frozen) > 0}); ok {
		encoded, err := json.Marshal(existing)
		return json.RawMessage(encoded), err
	}
	var profile snapshotProfile
	err := s.inTransaction(ctx, func(tx *sql.Tx) error {
		settings, headline, summary, err := s.loadSnapshotProfileSettingsTx(ctx, tx, execution.ProfileID)
		if err != nil {
			return err
		}
		profile, err = s.loadSnapshotProfileTx(ctx, tx, execution.ProfileID, headline, summary, settings)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("load generation profile: %w", err)
	}
	encoded, err := json.Marshal(profile)
	return json.RawMessage(encoded), err
}

// UnitSettingKeys is the provider/task configuration snapshot needed only by
// the internal worker. Encrypted key material is decrypted inside the provider
// factory; these values never cross an HTTP boundary.
func (s *Store) UnitSettings(ctx context.Context) (map[string]string, error) {
	return unitSettings(ctx, s.db)
}

func unitSettings(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}) (map[string]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT key,value FROM "Setting" WHERE key IN
		('provider','baseUrl','model','apiKeyEnc','aiTimeoutSeconds','aiThinking','creativity','strict','docLanguage','guidance','scorer','scoringProvider','scoringBaseUrl','scoringModel','scoringApiKeyEnc')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := make(map[string]string)
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		values[key] = value
	}
	return values, rows.Err()
}
