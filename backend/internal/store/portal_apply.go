package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/jobsearch"
)

// CompletePortalSearch never holds a database lock during provider I/O.
// A final conditional job transition guards its entire scoped write.
func (s *Store) CompletePortalSearch(ctx context.Context, execution PortalExecution, page jobsearch.Page) (int, error) {
	var added int
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		if s.dialect == DialectPostgres {
			if _, err := tx.ExecContext(ctx, `LOCK TABLE "Posting" IN SHARE ROW EXCLUSIVE MODE NOWAIT`); err != nil {
				return err
			}
		}
		query, states, err := readPortalSearch(ctx, tx, execution.SearchID, s)
		if err != nil {
			return err
		}
		if query.Keywords != execution.Query.Keywords || query.Place != execution.Query.Place || query.Country != execution.Query.Country || query.PostedWithin != execution.Query.PostedWithin || query.RemoteOnly != execution.Query.RemoteOnly {
			return ErrConflict
		}
		states, err = portalChange(states, jobsearch.Freehire, map[string]any{"status": "searching", "message": nil})
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, s.rebind(`SELECT p.source,p."externalId" FROM "Posting" p JOIN "PostingFind" f ON f."postingId"=p.id WHERE f."searchId"=?`), execution.SearchID)
		if err != nil {
			return err
		}
		known := map[string]bool{}
		for rows.Next() {
			var source, id string
			if err := rows.Scan(&source, &id); err != nil {
				rows.Close()
				return err
			}
			known[source+":"+id] = true
		}
		if err := rows.Close(); err != nil {
			return err
		}
		var excludedRaw string
		err = tx.QueryRowContext(ctx, `SELECT value FROM "Setting" WHERE "key"='excludedEmployers'`).Scan(&excludedRaw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var excluded []string
		if excludedRaw != "" && json.Unmarshal([]byte(excludedRaw), &excluded) != nil {
			return ErrConflict
		}
		now := time.Now().UTC().Truncate(time.Millisecond)
		removed := page.RemovedByEmployer
		for _, posting := range page.Postings {
			if jobsearch.ExcludedEmployer(posting.Company, excluded) != "" {
				removed++
				continue
			}
			if known[posting.Source+":"+posting.ExternalID] {
				continue
			}
			if err := s.keepPortalPosting(ctx, tx, execution.SearchID, posting, now); err != nil {
				return err
			}
			added++
		}
		states, err = portalChange(states, jobsearch.Freehire, map[string]any{"status": "done", "found": added, "next": page.Next, "message": nil, "employers": removed})
		if err != nil {
			return err
		}
		resultJSON, _ := json.Marshal(struct {
			Found int `json:"found"`
		}{added})
		if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "Job" SET status='DONE',result=?,step=NULL,"finishedAt"=?,"updatedAt"=? WHERE id=? AND type='portal-search' AND status='RUNNING' AND "startedAt"=?`), string(resultJSON), timestampArg(s.dialect, now), timestampArg(s.dialect, now), execution.JobID, timestampArg(s.dialect, execution.StartedAt))); err != nil {
			return err
		}
		return updatePortalState(ctx, tx, s, execution.SearchID, states, now)
	})
	return added, err
}
