package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/jobsearch"
)

type PortalExecution struct {
	JobID     string
	SearchID  string
	Query     jobsearch.Query
	Offset    int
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
	Previous string   `json:"previous,omitempty"`
	Offset   int      `json:"offset,omitempty"`
}

func (s *Store) QueuedPortalJobIDs(ctx context.Context, limit int) ([]string, error) {
	return s.PortalQueue(ctx, limit, true)
}

func (s *Store) PortalQueue(ctx context.Context, limit int, pages bool) ([]string, error) {
	if limit < 1 || limit > 100 {
		return nil, ErrValidation
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT j.id FROM "GoJobExecution" g JOIN "Job" j ON j.id=g."jobId"
		WHERE j.type='portal-search' AND j.status='QUEUED' AND (? OR NOT EXISTS
		(SELECT 1 FROM "GoPortalScope" b WHERE b."jobId"=j.id AND b.operation LIKE 'portal-search:page:%'))
		ORDER BY j."createdAt",j.id LIMIT ?`), pages, limit)
	if err != nil {
		return nil, err
	}
	return stringsFromRows(rows)
}

func portalInput(raw []byte) (portalJob, error) {
	var input portalJob
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || !json.Valid(raw) || !validStoredID(input.SearchID, 100) || len(input.Portals) != 1 || input.Portals[0] != jobsearch.Freehire ||
		input.More && (len(input.Previous) != 64 || input.Offset <= 0 || input.Offset > 10000-jobsearch.FirstPageLimit || input.Offset%jobsearch.FirstPageLimit != 0) ||
		!input.More && (input.Previous != "" || input.Offset != 0) {
		return input, fmt.Errorf("%w: portal input", ErrLegacyExecution)
	}
	return input, nil
}

// Never infer the profile from the shared posting library. Older jobs without
// a durable scope may be inspected but cannot authorize new network calls.
func (s *Store) portalAuthorized(ctx context.Context, tx *sql.Tx, job string, input portalJob, query jobsearch.Query) (bool, error) {
	var token, profile, operation string
	statement := `SELECT b."tokenId",b."profileId",b.operation FROM "GoPortalScope" b
		JOIN "MobileRequest" m ON m.key=b."receiptKey" AND m."resourceId"=b."jobId"
		AND m."tokenId"=b."tokenId" AND m.operation=b.operation
		WHERE b."jobId"=? AND b."searchId"=?`
	if s.dialect == DialectPostgres {
		statement += ` FOR SHARE`
	}
	err := tx.QueryRowContext(ctx, s.rebind(statement), job, input.SearchID).Scan(&token, &profile, &operation)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	digest, err := domain.CanonicalMobileJSONHash(query)
	if err != nil || operation != portalOperation(digest, input) || strings.HasPrefix(token, "web_") {
		return false, err
	}
	if err := s.requireProfileWriter(ctx, tx, token, profile, time.Now().UTC()); err != nil {
		if errors.Is(err, ErrUnauthorized) || errors.Is(err, ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	_, ready, err := s.portalPlanTx(ctx, tx, query)
	return ready, err
}

func (s *Store) portalJobTx(ctx context.Context, tx *sql.Tx, jobID, status string) (portalJob, error) {
	statement := `SELECT j.input,j.key FROM "Job" j JOIN "GoJobExecution" g ON g."jobId"=j.id
		WHERE j.id=? AND j.type='portal-search' AND j.status=?`
	if s.dialect == DialectPostgres {
		statement += ` FOR UPDATE`
	}
	var raw jsonColumn
	var key string
	if err := tx.QueryRowContext(ctx, s.rebind(statement), jobID, status).Scan(&raw, &key); err != nil {
		return portalJob{}, err
	}
	input, err := portalInput(raw.Raw)
	if err != nil || key != "search:"+input.SearchID {
		return portalJob{}, ErrLegacyExecution
	}
	return input, nil
}

// ClaimPortalSearch claims only newly registered work, just as the ordinary
// legacy executor's conditional QUEUED-to-RUNNING claim does.
func (s *Store) ClaimPortalSearch(ctx context.Context, jobID string) (PortalExecution, bool, error) {
	var execution PortalExecution
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		execution = PortalExecution{}
		input, err := s.portalJobTx(ctx, tx, jobID, "QUEUED")
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		reject := func() error {
			now := timestampArg(s.dialect, time.Now().UTC())
			return oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "Job" SET status='FAILED',error='Search authorization or input changed.',step=NULL,"finishedAt"=?,"updatedAt"=? WHERE id=? AND type='portal-search' AND status='QUEUED'`), now, now, jobID))
		}
		if errors.Is(err, ErrLegacyExecution) {
			return reject()
		}
		if err != nil {
			return err
		}
		query, states, err := readPortalSearch(ctx, tx, input.SearchID, s)
		if errors.Is(err, sql.ErrNoRows) || errors.Is(err, ErrLegacyExecution) {
			return reject()
		}
		if err != nil {
			return err
		}
		if len(states) != 1 || states[0].Status != "waiting" || !input.matchesCursor(states[0]) {
			return reject()
		}
		authorized, err := s.portalAuthorized(ctx, tx, jobID, input, query)
		if err != nil {
			return err
		}
		if !authorized {
			if err := reject(); err != nil {
				return err
			}
			var bound bool
			if err := tx.QueryRowContext(ctx, s.rebind(`SELECT EXISTS(SELECT 1 FROM "GoPortalScope" WHERE "jobId"=? AND "searchId"=?)`), jobID, input.SearchID).Scan(&bound); err != nil || !bound {
				return err
			}
			states[0].Status = "failed"
			return updatePortalState(ctx, tx, s, input.SearchID, states, time.Now().UTC())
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
			return ErrConflict
		}
		execution = PortalExecution{JobID: jobID, SearchID: input.SearchID, Query: query, Offset: input.Offset, StartedAt: now}
		return nil
	})
	return execution, execution.JobID != "" && err == nil, err
}

func (input portalJob) matchesCursor(state jobsearch.PortalState) bool {
	if state.Next == nil {
		return !input.More
	}
	offset, ok := jobsearch.FreehireOffset(*state.Next)
	return input.More && ok && offset == input.Offset
}

// readPortalSearch validates the exact portal scope.
func readPortalSearch(ctx context.Context, tx *sql.Tx, id string, s *Store) (jobsearch.Query, []jobsearch.PortalState, error) {
	var queryRaw, portalsRaw jsonColumn
	statement := `SELECT query,portals FROM "PostingSearch" WHERE id=?`
	if s.dialect == DialectPostgres {
		statement += " FOR UPDATE"
	}
	err := tx.QueryRowContext(ctx, s.rebind(statement), id).Scan(&queryRaw, &portalsRaw)
	if err != nil {
		return jobsearch.Query{}, nil, err
	}
	var query jobsearch.Query
	decoder := json.NewDecoder(bytes.NewReader(queryRaw.Raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&query); err != nil || !json.Valid(queryRaw.Raw) {
		return jobsearch.Query{}, nil, ErrLegacyExecution
	}
	validated, err := query.Validate(true)
	if err != nil {
		return jobsearch.Query{}, nil, ErrLegacyExecution
	}
	var states []jobsearch.PortalState
	if err := json.Unmarshal(portalsRaw.Raw, &states); err != nil || len(states) != 1 || states[0].ID != jobsearch.Freehire {
		return jobsearch.Query{}, nil, fmt.Errorf("%w: portal search state", ErrLegacyExecution)
	}
	return validated, states, nil
}
