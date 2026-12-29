package store

import (
	"encoding/json"
	"reflect"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

type rewriteCandidate struct {
	job, version  string
	before, after domain.DocumentUnit
}

// Reconstruct undo only from the original pairing's completed jobs. The client
// never supplies previous text or verification notes. An older result without
// a version ID cannot identify the document that received the rewrite.
func (w *documentWrite) availableRewrites(token string) (map[string]rewriteCandidate, error) {
	r := w.request
	if token == "" || strings.HasPrefix(token, "web_") || r.Kind == domain.DocumentKindEmail {
		return nil, ErrUnauthorized
	}
	// Aliases of the same job must agree on its operation. Check the
	// receipt in this query so the viewer needs no per-unit lookups.
	rows, err := w.tx.QueryContext(w.ctx, w.s.rebind(`SELECT a."unitId",j.id,j.input,j.result,m.operation
		FROM "MobileRegenerationAttempt" a JOIN "Job" j ON j.id=a."jobId" AND j."applicationId"=a."applicationId"
		JOIN (SELECT "resourceId",MIN(operation) AS operation FROM "MobileRequest"
			WHERE "tokenId"=? AND operation LIKE 'regenerate-unit:%'
			GROUP BY "resourceId" HAVING MIN(operation)=MAX(operation)) m ON m."resourceId"=j.id
		WHERE a."applicationId"=? AND a.kind=? AND a."supersededAt" IS NULL AND a.phase='SUCCEEDED'
		AND a."providerStarted"=TRUE AND a."attemptRevision">0 AND j.type='regenerate-unit'
		AND j."key"=? AND j.status='DONE' AND j.error IS NULL
		ORDER BY j."finishedAt" DESC, j.id DESC LIMIT 50`),
		token, r.ApplicationID, string(r.Kind), domain.UnitRegenerationJobKey(r.ApplicationID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	pending := map[string]rewriteCandidate{}
	for rows.Next() {
		var id, job, receipt string
		var input, result jsonColumn
		if err := rows.Scan(&id, &job, &input, &result, &receipt); err != nil {
			return nil, err
		}
		if r.Change.JobID != "" && (job != r.Change.JobID || id != r.Change.UnitID) {
			continue
		}
		scope := domain.UnitRegenerationScope{ApplicationID: r.ApplicationID, ProfileID: r.ProfileID, Kind: r.Kind, TokenID: token, UnitID: id, JobID: job}
		stored, ok := parseUnitRegenerationInput(input)
		if !validUnitRegenerationScope(scope) || !ok || !stored.matches(scope) {
			continue
		}
		operation, err := stored.operation()
		if err != nil {
			return nil, err
		}
		if receipt != operation {
			continue
		}
		c, ok := parseRewrite(job, result.Raw)
		if !ok || c.before.Text != stored.from || c.after.ID != id {
			continue
		}
		unit, found := findUnit(w.units, id)
		if found && reflect.DeepEqual(unit, c.after) {
			pending[id] = c
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(pending) == 0 {
		return nil, nil
	}
	// Walk newest first. Any intervening change or removal invalidates
	// the candidate even if a later edit happened to put the same text back.
	versions, err := w.tx.QueryContext(w.ctx, w.s.rebind(`SELECT id,cause,units,"createdAt" FROM "DocumentVersion"
		WHERE "documentId"=? ORDER BY "createdAt" DESC,id DESC LIMIT 51`), r.DocumentID)
	if err != nil {
		return nil, err
	}
	defer versions.Close()
	eligible := map[string]rewriteCandidate{}
	var newer time.Time
	// Read one row beyond the oldest candidate to catch ties on either
	// side of its timestamp. Only the first 50 versions can authorize undo.
	for n := 0; versions.Next(); n++ {
		var id, cause string
		var units jsonColumn
		var stamp timestamp
		if err := versions.Scan(&id, &cause, &units, &stamp); err != nil {
			return nil, err
		}
		if stamp.Time.Equal(newer) {
			return nil, nil
		}
		if len(pending) == 0 || n == 50 {
			break
		}
		newer = stamp.Time
		saved := rewriteUnits(units.Raw)
		for unitID, c := range pending {
			unit, found := findUnit(saved, unitID)
			if !found || !reflect.DeepEqual(unit, c.after) {
				delete(pending, unitID)
			} else if id == c.version {
				delete(pending, unitID)
				if cause == string(domain.VersionCauseRegenerated) {
					eligible[unitID] = c
				}
			}
		}
	}
	if err := versions.Err(); err != nil {
		return nil, err
	}
	return eligible, nil
}

func parseRewrite(job string, raw []byte) (rewriteCandidate, bool) {
	var fields domain.JSONObject
	var c rewriteCandidate
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 4 {
		return c, false
	}
	outcome, _ := regenerationStringField(fields, "outcome")
	c.version, _ = regenerationStringField(fields, "versionId")
	c.job = job
	if outcome != "rewritten" || c.version == "" {
		return c, false
	}
	for name, dest := range map[string]*domain.DocumentUnit{"previous": &c.before, "unit": &c.after} {
		array := append(append([]byte{'['}, fields[name]...), ']')
		units := rewriteUnits(array)
		if len(units) != 1 {
			return c, false
		}
		*dest = units[0]
	}
	return c, c.before.ID == c.after.ID && c.before.Label == c.after.Label &&
		reflect.DeepEqual(c.before.Serves, c.after.Serves) && validBasicText(c.before.Text, 10000) && !reflect.DeepEqual(c.before, c.after)
}

func (w *documentWrite) undoRewrite(token string) error {
	change := w.request.Change
	candidates, err := w.availableRewrites(token)
	if err != nil {
		return err
	}
	c, ok := candidates[change.UnitID]
	if !ok || c.job != change.JobID {
		return ErrConflict
	}
	if err := w.beginDraftParts(); err != nil {
		return err
	}
	for i, u := range w.units {
		if u.ID == change.UnitID {
			w.units[i] = c.before
			return w.finish(domain.VersionCauseUndone, "Undid the rewrite of the "+unitName(u), w.state(), true, false)
		}
	}
	return ErrConflict
}
