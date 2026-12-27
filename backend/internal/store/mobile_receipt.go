package store

import (
	"context"
	"database/sql"
	"time"
)

// Call only after locking and checking the writer. A newly inserted binding
// becomes a receipt when the enclosing mutation commits.
func (s *Store) bindMobileReceipt(ctx context.Context, tx *sql.Tx, token, key, operation, resource string, now time.Time) (bool, error) {
	result, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "MobileRequest" ("key","tokenId",operation,"resourceId","createdAt")
		VALUES (?,?,?,?,?) ON CONFLICT ("key") DO NOTHING`), key, token, operation, resource, timestampArg(s.dialect, now))
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil || n == 1 {
		return false, err
	}
	var match bool
	err = tx.QueryRowContext(ctx, s.rebind(`SELECT EXISTS(SELECT 1 FROM "MobileRequest" WHERE "key"=? AND "tokenId"=? AND operation=? AND "resourceId"=?)`), key, token, operation, resource).Scan(&match)
	if err != nil {
		return false, err
	}
	if !match {
		return false, ErrConflict
	}
	return true, nil
}
