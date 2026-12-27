package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/jobsearch"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

// StartPortalSearch preserves replay without provider I/O. The receipt,
// planned search, ownership marker and job commit in one transaction.
func (s *Store) StartPortalSearch(ctx context.Context, c jobsearch.Command, now time.Time) (jobsearch.SearchResult, error) {
	if !validStoredID(c.TokenID, 100) || !validStoredID(c.ProfileID, 100) || !validMobileScoreKey(c.RequestKey) {
		return jobsearch.SearchResult{}, ErrValidation
	}
	if c.Query != nil {
		query, err := c.Query.Validate(true)
		if err != nil {
			return jobsearch.SearchResult{}, ErrValidation
		}
		c.Query = &query
	}
	key, err := domain.PortalSearchReceipt(c.TokenID, c.ProfileID, c.RequestKey)
	if err != nil {
		return jobsearch.SearchResult{}, err
	}
	queryHash, err := scoreHash(c.Query)
	operation := "portal-search:" + queryHash
	if err != nil {
		return jobsearch.SearchResult{}, err
	}
	var result jobsearch.SearchResult
	err = s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		if err := s.requireProfileWriter(ctx, tx, c.TokenID, c.ProfileID, now); err != nil {
			return err
		}
		var jobID, status, inputJSON string
		var operationJSON, jobResult []byte
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT m.operation,m."resourceId",j.input,j.status,CAST(j.result AS TEXT) FROM "MobileRequest" m LEFT JOIN "Job" j ON j.id=m."resourceId" AND j.type='portal-search' WHERE m."key"=? AND m."tokenId"=?`), key, c.TokenID).Scan(&operationJSON, &jobID, &inputJSON, &status, &jobResult)
		if err == nil {
			if c.Query != nil && string(operationJSON) != operation {
				return ErrConflict
			}
			if jobID == "" {
				return ErrNotFound
			}
			switch status {
			case "QUEUED", "RUNNING", "DONE", "FAILED":
			default:
				return ErrConflict
			}
			var input struct {
				SearchID string `json:"searchId"`
			}
			if json.Unmarshal([]byte(inputJSON), &input) != nil || input.SearchID == "" {
				return ErrNotFound
			}
			found, _ := jobResultInt(jobResult, "found")
			result = jobsearch.SearchResult{Status: status, Found: found, Replayed: c.Query != nil}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return notFoundOrWrap("portal receipt", err)
		}
		if c.Query == nil {
			return ErrNotFound
		}
		query := *c.Query
		plan, ready, err := s.portalPlanTx(ctx, tx, query)
		if err != nil {
			return err
		}
		if !ready {
			return ErrConflict
		}
		queryJSON, _ := json.Marshal(query)
		portalsJSON, _ := json.Marshal(plan.Portals)
		searchID, err := randomid.New("search_")
		if err != nil {
			return err
		}
		jobID, err = randomid.New("portal_")
		if err != nil {
			return err
		}
		input, _ := json.Marshal(struct {
			SearchID string   `json:"searchId"`
			Portals  []string `json:"portals"`
			More     bool     `json:"more"`
		}{searchID, []string{jobsearch.Freehire}, false})
		if _, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "PostingSearch" (id,query,portals,found,"createdAt","updatedAt") VALUES (?,?,?,0,?,?)`), searchID, string(queryJSON), string(portalsJSON), timestampArg(s.dialect, now), timestampArg(s.dialect, now)); err != nil {
			return err
		}
		if err := checkProfileInsert(tx.ExecContext(ctx, s.rebind(`INSERT INTO "Job" (id,type,key,status,input,"createdAt","updatedAt") VALUES (?,'portal-search',?,'QUEUED',?,?,?)`), jobID, "search:"+searchID, string(input), timestampArg(s.dialect, now), timestampArg(s.dialect, now))); err != nil {
			return err
		}
		if err := checkProfileInsert(tx.ExecContext(ctx, s.rebind(`INSERT INTO "GoJobExecution" ("jobId","createdAt") VALUES (?,?)`), jobID, timestampArg(s.dialect, now))); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "MobileRequest" ("key","tokenId",operation,"resourceId","createdAt") VALUES (?,?,?,?,?)`), key, c.TokenID, operation, jobID, timestampArg(s.dialect, now)); err != nil {
			return err
		}
		result = jobsearch.SearchResult{Status: "QUEUED"}
		return nil
	})
	return result, err
}
