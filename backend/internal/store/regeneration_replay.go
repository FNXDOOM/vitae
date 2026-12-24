package store

import "context"

// UnitRegenerationReplayOperation returns the operation bound to one derived
// request key and verified token. A missing or cross-token mapping is deliberately
// indistinguishable from any other absent regeneration scope.
func (s *Store) UnitRegenerationReplayOperation(
	ctx context.Context,
	key string,
	tokenID string,
) (string, error) {
	var operation string
	err := s.db.QueryRowContext(
		ctx,
		s.rebind(`SELECT "operation" FROM "MobileRequest" WHERE "key" = ? AND "tokenId" = ?`),
		key,
		tokenID,
	).Scan(&operation)
	if err != nil {
		return "", notFoundOrWrap("unit regeneration replay", err)
	}
	return operation, nil
}
