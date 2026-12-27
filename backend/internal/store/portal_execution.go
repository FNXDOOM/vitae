package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/jobsearch"
)

type PortalExecution struct {
	JobID     string
	SearchID  string
	Query     jobsearch.Query
	StartedAt time.Time
}

type PortalPageResult struct {
	Added  int
	States []jobsearch.PortalState
	Found  int
}

type portalJob struct {
	SearchID string   `json:"searchId"`
	Portals  []string `json:"portals"`
	More     bool     `json:"more"`
}

func (s *Store) QueuedPortalJobIDs(ctx context.Context, limit int) ([]string, error) {
	if limit < 1 || limit > 100 {
		return nil, ErrValidation
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT j.id FROM "GoJobExecution" g JOIN "Job" j ON j.id=g."jobId" WHERE j.type='portal-search' AND j.status='QUEUED' ORDER BY j."createdAt",j.id LIMIT ?`), limit)
	if err != nil {
		return nil, err
	}
	return stringsFromRows(rows)
}

func portalInput(raw []byte) (portalJob, error) {
	var input portalJob
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || !validStoredID(input.SearchID, 100) || len(input.Portals) != 1 || input.Portals[0] != jobsearch.Freehire || input.More {
		return input, fmt.Errorf("%w: first-page input", ErrLegacyExecution)
	}
	return input, nil
}

// ClaimPortalSearch claims only newly registered work, just as the ordinary
// legacy executor's conditional QUEUED-to-RUNNING claim does.
func (s *Store) ClaimPortalSearch(ctx context.Context, jobID string) (PortalExecution, bool, error) {
	var execution PortalExecution
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		var raw jsonColumn
		var status string
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT j.input,j.status FROM "Job" j JOIN "GoJobExecution" g ON g."jobId"=j.id WHERE j.id=? AND j.type='portal-search'`), jobID).Scan(&raw, &status)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if status != "QUEUED" {
			return nil
		}
		input, err := portalInput(raw.Raw)
		if err != nil {
			return err
		}
		query, states, err := readPortalSearch(ctx, tx, input.SearchID, s)
		if err != nil {
			return err
		}
		if len(states) != 1 || states[0].Status != "waiting" {
			return ErrConflict
		}
		states, err = portalChange(states, jobsearch.Freehire, map[string]any{"status": "searching", "message": nil})
		if err != nil {
			return err
		}
		if err := updatePortalState(ctx, tx, s, input.SearchID, states, time.Now().UTC()); err != nil {
			return err
		}
		now := time.Now().UTC().Truncate(time.Millisecond)
		rows, err := tx.ExecContext(ctx, s.rebind(`UPDATE "Job" SET status='RUNNING',step='0 of 1 portal answered',"startedAt"=?,"updatedAt"=? WHERE id=? AND type='portal-search' AND status='QUEUED'`), timestampArg(s.dialect, now), timestampArg(s.dialect, now), jobID)
		if err != nil {
			return err
		}
		if count, err := rows.RowsAffected(); err != nil {
			return err
		} else if count != 1 {
			return nil
		}
		execution = PortalExecution{JobID: jobID, SearchID: input.SearchID, Query: query, StartedAt: now}
		return nil
	})
	return execution, execution.JobID != "" && err == nil, err
}

// readPortalSearch validates the exact first-page scope, not arbitrary portal ids.
func readPortalSearch(ctx context.Context, tx *sql.Tx, id string, s *Store) (jobsearch.Query, []jobsearch.PortalState, error) {
	var queryRaw, portalsRaw jsonColumn
	statement := `SELECT query,portals FROM "PostingSearch" WHERE id=?`
	if s.dialect == DialectPostgres {
		statement += " FOR SHARE"
	}
	err := tx.QueryRowContext(ctx, s.rebind(statement), id).Scan(&queryRaw, &portalsRaw)
	if err != nil {
		return jobsearch.Query{}, nil, err
	}
	var query jobsearch.Query
	decoder := json.NewDecoder(bytes.NewReader(queryRaw.Raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&query); err != nil {
		return jobsearch.Query{}, nil, err
	}
	validated, err := query.Validate(true)
	if err != nil {
		return jobsearch.Query{}, nil, err
	}
	var states []jobsearch.PortalState
	if err := json.Unmarshal(portalsRaw.Raw, &states); err != nil || len(states) != 1 || states[0].ID != jobsearch.Freehire {
		return jobsearch.Query{}, nil, fmt.Errorf("%w: first-page search state", ErrLegacyExecution)
	}
	return validated, states, nil
}
