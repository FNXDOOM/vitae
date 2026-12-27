package store

import "context"

func (s *Store) JobType(ctx context.Context, id string) (string, error) {
	var kind string
	err := s.db.QueryRowContext(ctx, s.rebind(`SELECT type FROM "Job" WHERE id=?`), id).Scan(&kind)
	if err != nil {
		return "", notFoundOrWrap("job", err)
	}
	return kind, nil
}
