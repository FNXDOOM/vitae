package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/jobsearch"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

// StartPortalSearch preserves replay without provider I/O. The receipt,
// planned search, ownership marker and job commit in one transaction.
func (s *Store) StartPortalSearch(ctx context.Context, c jobsearch.Command, now time.Time) (jobsearch.SearchResult, error) {
	if strings.HasPrefix(c.TokenID, "web_") {
		return jobsearch.SearchResult{}, ErrUnauthorized
	}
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
	queryHash, err := domain.CanonicalMobileJSONHash(c.Query)
	operation := "portal-search:" + queryHash
	if err != nil {
		return jobsearch.SearchResult{}, err
	}
	var result jobsearch.SearchResult
	// Use read committed after the pairing lock, so simultaneous submissions
	// see the winner's receipt even if they started at the same time.
	err = s.inTransaction(ctx, func(tx *sql.Tx) error {
		if s.dialect == DialectPostgres {
			var token string
			err := tx.QueryRowContext(ctx, `SELECT id FROM "PersonalToken" WHERE id=$1 FOR UPDATE`, c.TokenID).Scan(&token)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrUnauthorized
			}
			if err != nil {
				return err
			}
		}
		if err := s.requireProfileWriter(ctx, tx, c.TokenID, c.ProfileID, now); err != nil {
			return err
		}
		var jobID, status string
		var inputJSON []byte
		var operationJSON, jobResult []byte
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT m.operation,m."resourceId",j.input,COALESCE(CAST(j.status AS TEXT),''),CAST(j.result AS TEXT) FROM "MobileRequest" m LEFT JOIN "Job" j ON j.id=m."resourceId" AND j.type='portal-search' WHERE m."key"=? AND m."tokenId"=?`), key, c.TokenID).Scan(&operationJSON, &jobID, &inputJSON, &status, &jobResult)
		if err == nil {
			if c.Query != nil && string(operationJSON) != operation {
				// The first Go release HTML-escaped the query. Preserve exact
				// replays for receipts issued by that release.
				oldHash, hashErr := scoreHash(c.Query)
				if hashErr != nil || string(operationJSON) != "portal-search:"+oldHash {
					return ErrConflict
				}
			}
			if jobID == "" || status == "" {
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
			if json.Unmarshal(inputJSON, &input) != nil || input.SearchID == "" {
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
		if _, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "GoPortalScope" ("jobId","searchId","profileId","tokenId","receiptKey",operation) VALUES (?,?,?,?,?,?)`), jobID, searchID, c.ProfileID, c.TokenID, key, operation); err != nil {
			return err
		}
		result = jobsearch.SearchResult{Status: "QUEUED"}
		return nil
	})
	return result, err
}
