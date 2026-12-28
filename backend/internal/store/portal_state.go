package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/jobsearch"
)

// portalChange applies the same per-portal merge as runPortals. Findings from
// another portal are retained, and the prolonged state always has one owner.
func portalChange(states []jobsearch.PortalState, id string, change map[string]any) ([]jobsearch.PortalState, error) {
	result := append([]jobsearch.PortalState{}, states...)
	for i := range result {
		if result[i].ID != id {
			continue
		}
		if status, ok := change["status"].(string); ok {
			result[i].Status = status
		}
		if found, ok := change["found"].(int); ok {
			result[i].Found = found
		}
		if next, present := change["next"]; present {
			if next == nil {
				result[i].Next = nil
			} else if value, ok := next.(*string); ok {
				result[i].Next = value
			} else {
				return nil, ErrValidation
			}
		}
		if message, present := change["message"]; present {
			if message == nil {
				result[i].Message = nil
			} else if value, ok := message.(*string); ok {
				result[i].Message = value
			} else {
				return nil, ErrValidation
			}
		}
		if problem, ok := change["problem"].(string); ok {
			result[i].Problem = problem
		} else if _, present := change["problem"]; !present {
			result[i].Problem = ""
		}
		if employers, present := change["employers"].(int); present {
			result[i].Employers = employers
		}
		return result, nil
	}
	return nil, ErrConflict
}
func portalProgress(states []jobsearch.PortalState) string {
	done, failed, waiting := 0, 0, 0
	for _, p := range states {
		if p.Status == "done" {
			done++
		}
		if p.Status == "failed" {
			failed++
		}
		if p.Status == "waiting" || p.Status == "searching" {
			waiting++
		}
	}
	label := "portals"
	if len(states) == 1 {
		label = "portal"
	}
	message := fmt.Sprintf("%d of %d %s answered", done, len(states), label)
	if failed > 0 {
		message += fmt.Sprintf(" · %d failed", failed)
	}
	if waiting > 0 {
		message += fmt.Sprintf(" · %d still searching", waiting)
	}
	return message
}
func updatePortalState(ctx context.Context, tx *sql.Tx, s *Store, id string, states []jobsearch.PortalState, at time.Time) error {
	raw, err := json.Marshal(states)
	if err != nil {
		return err
	}
	found := 0
	for _, p := range states {
		found += p.Found
	}
	_, err = tx.ExecContext(ctx, s.rebind(`UPDATE "PostingSearch" SET portals=?,found=?,"updatedAt"=? WHERE id=?`), string(raw), found, timestampArg(s.dialect, at), id)
	return err
}

// FailPortalSearch records only an ordinary retry-eligible portal failure,
// with safe user-facing copy; no endpoint, query or response body is persisted.
func (s *Store) FailPortalSearch(ctx context.Context, execution PortalExecution, cause error) error {
	message := "Vitae stopped before it answered. Try again."
	problem, status := "", "failed"
	var provider *jobsearch.ProviderError
	if errors.As(cause, &provider) {
		message = provider.Message
		problem = provider.Problem
		if problem == "quota" {
			status = "skipped"
		}
	}
	return s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		input, err := s.portalJobTx(ctx, tx, execution.JobID, "RUNNING")
		if errors.Is(err, sql.ErrNoRows) || err == nil && input.SearchID != execution.SearchID {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		_, states, err := readPortalSearch(ctx, tx, execution.SearchID, s)
		if err != nil {
			return err
		}
		states, err = portalChange(states, jobsearch.Freehire, map[string]any{"status": status, "message": &message, "problem": problem})
		if err != nil {
			return err
		}
		updated := time.Now().UTC()
		if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "Job" SET status='FAILED',error='Search outcome could not be recorded.',step=NULL,"finishedAt"=?,"updatedAt"=? WHERE id=? AND type='portal-search' AND status='RUNNING' AND "startedAt"=?`), timestampArg(s.dialect, updated), timestampArg(s.dialect, updated), execution.JobID, timestampArg(s.dialect, execution.StartedAt))); err != nil {
			return err
		}
		return updatePortalState(ctx, tx, s, execution.SearchID, states, updated)
	})
}

func (s *Store) RecoverPortalJobs(ctx context.Context) error {
	return s.RecoverPortalQueue(ctx, true)
}

func (s *Store) RecoverPortalQueue(ctx context.Context, pages bool) error {
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT j.id,j.input,j."startedAt" FROM "GoJobExecution" g JOIN "Job" j ON j.id=g."jobId"
		WHERE j.type='portal-search' AND j.status='RUNNING' AND (? OR NOT EXISTS
		(SELECT 1 FROM "GoPortalScope" b WHERE b."jobId"=j.id AND b.operation LIKE 'portal-search:page:%'))`), pages)
	if err != nil {
		return err
	}
	var actions []struct {
		id, search string
		at         time.Time
	}
	for rows.Next() {
		var id string
		var input struct {
			SearchID string `json:"searchId"`
		}
		var rawInput []byte
		var rawStarted any
		if err := rows.Scan(&id, &rawInput, &rawStarted); err != nil {
			rows.Close()
			return err
		}
		if json.Unmarshal(rawInput, &input) != nil {
			rows.Close()
			return ErrConflict
		}
		started, err := parseTimestamp(rawStarted)
		if err != nil {
			rows.Close()
			return err
		}
		actions = append(actions, struct {
			id, search string
			at         time.Time
		}{id, input.SearchID, started.UTC()})
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, action := range actions {
		if action.at.IsZero() {
			return ErrConflict
		}
		if err := s.FailPortalSearch(ctx, PortalExecution{JobID: action.id, SearchID: action.search, StartedAt: action.at}, nil); err != nil {
			return err
		}
	}
	return nil
}
