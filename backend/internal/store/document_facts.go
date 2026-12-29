package store

import (
	"context"
	"database/sql"
)

func (s *Store) currentDocumentFacts(ctx context.Context, tx *sql.Tx, applicationID string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, s.rebind(`SELECT text FROM "Fact" WHERE "applicationId"=? ORDER BY sort,"createdAt",id`), applicationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	facts := []string{}
	for rows.Next() {
		var fact string
		if err := rows.Scan(&fact); err != nil {
			return nil, err
		}
		if fact = documentTrim(fact); fact != "" {
			facts = append(facts, fact)
		}
	}
	return facts, rows.Err()
}
