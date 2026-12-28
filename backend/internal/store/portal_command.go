package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/jobsearch"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

func portalOperation(digest string, input portalJob) string {
	if !input.More {
		return "portal-search:" + digest
	}
	return "portal-search:page:" + input.Previous + ":" + strconv.Itoa(input.Offset) + ":" + digest
}

// Continue only the last completed page on this pairing. The prior receipt
// identifies the search; the stored result and current cursor must agree.
func (s *Store) continuePortal(ctx context.Context, tx *sql.Tx, c jobsearch.Command, previous string, now time.Time) (portalJob, string, error) {
	var jobID, searchID string
	var result jsonColumn
	err := tx.QueryRowContext(ctx, s.rebind(`SELECT b."jobId",b."searchId",j.result
		FROM "GoPortalScope" b JOIN "Job" j ON j.id=b."jobId"
		WHERE b."receiptKey"=? AND b."tokenId"=? AND b."profileId"=? AND j.status='DONE'`),
		previous, c.TokenID, c.ProfileID).Scan(&jobID, &searchID, &result)
	if err != nil {
		return portalJob{}, "", notFoundOrWrap("previous portal page", err)
	}
	parent, err := s.portalJobTx(ctx, tx, jobID, "DONE")
	if err != nil {
		return portalJob{}, "", err
	}
	query, states, err := readPortalSearch(ctx, tx, searchID, s)
	if err != nil {
		return portalJob{}, "", err
	}
	next, ok := jobResultInt(result.Raw, "nextOffset")
	state := &states[0]
	if !ok || parent.SearchID != searchID || state.Status != "done" || state.Next == nil || next != parent.Offset+jobsearch.FirstPageLimit {
		return portalJob{}, "", ErrConflict
	}
	offset, ok := jobsearch.FreehireOffset(*state.Next)
	if !ok || offset != next {
		return portalJob{}, "", ErrConflict
	}
	allowed, err := s.portalAuthorized(ctx, tx, jobID, parent, query)
	if err != nil {
		return portalJob{}, "", err
	}
	if !allowed {
		return portalJob{}, "", ErrConflict
	}
	digest, err := domain.CanonicalMobileJSONHash(query)
	if err != nil {
		return portalJob{}, "", err
	}
	state.Status = "waiting"
	if err := updatePortalState(ctx, tx, s, searchID, states, now); err != nil {
		return portalJob{}, "", err
	}
	input := portalJob{SearchID: searchID, Portals: parent.Portals, More: true, Previous: previous, Offset: offset}
	return input, portalOperation(digest, input), nil
}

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
	var previous string
	if c.PreviousRequestKey != "" {
		if c.Query != nil || !validMobileScoreKey(c.PreviousRequestKey) || c.PreviousRequestKey == c.RequestKey {
			return jobsearch.SearchResult{}, ErrValidation
		}
		var err error
		previous, err = domain.PortalSearchReceipt(c.TokenID, c.ProfileID, c.PreviousRequestKey)
		if err != nil {
			return jobsearch.SearchResult{}, err
		}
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
			var input portalJob
			if json.Unmarshal(inputJSON, &input) != nil || input.SearchID == "" {
				return ErrNotFound
			}
			if previous != "" && (!input.More || input.Previous != previous || !strings.HasPrefix(string(operationJSON), "portal-search:page:"+previous+":")) {
				return ErrConflict
			}
			found, _ := jobResultInt(jobResult, "found")
			result = jobsearch.SearchResult{Status: status, Found: found, More: portalHasMore(status, jobResult), Replayed: c.Query != nil || previous != ""}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return notFoundOrWrap("portal receipt", err)
		}
		var page portalJob
		if previous != "" {
			page, operation, err = s.continuePortal(ctx, tx, c, previous, now)
			if err != nil {
				return err
			}
		} else if c.Query == nil {
			return ErrNotFound
		} else {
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
			if _, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "PostingSearch" (id,query,portals,found,"createdAt","updatedAt") VALUES (?,?,?,0,?,?)`), searchID, string(queryJSON), string(portalsJSON), timestampArg(s.dialect, now), timestampArg(s.dialect, now)); err != nil {
				return err
			}
			page = portalJob{SearchID: searchID, Portals: []string{jobsearch.Freehire}}
		}
		searchID := page.SearchID
		jobID, err = randomid.New("portal_")
		if err != nil {
			return err
		}
		input, _ := json.Marshal(page)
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
