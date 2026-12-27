package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/jobsearch"
)

var portalIDPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,39}$`)
var errUnsupportedPortal = errors.New("the reviewed first-page portal is unavailable")

// portalPlanTx reads existing settings/catalog snapshots only. It does not
// download a catalog, inspect provider credentials or make a provider request.
func (s *Store) portalPlanTx(ctx context.Context, tx *sql.Tx, query jobsearch.Query) (jobsearch.Plan, bool, error) {
	var installed int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM "InstalledPortal"`).Scan(&installed); err != nil {
		return jobsearch.Plan{}, false, err
	}
	if installed != 0 {
		return jobsearch.Plan{}, false, nil
	}
	values := map[string]string{}
	rows, err := tx.QueryContext(ctx, s.rebind(`SELECT "key",value FROM "Setting" WHERE "key" IN ('portals','portalKeysEnc','jobSource','excludedEmployers','portalWithdrawalsKept')`))
	if err != nil {
		return jobsearch.Plan{}, false, err
	}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			rows.Close()
			return jobsearch.Plan{}, false, err
		}
		values[key] = value
	}
	if err := rows.Close(); err != nil {
		return jobsearch.Plan{}, false, err
	}
	chosen, _, err := enabledSavedPortals(values)
	if err != nil {
		return jobsearch.Plan{}, false, err
	}
	selected := ""
	if chosen != nil {
		// Never stop planning after the first on provider (the actual source order
		// is fixed by the built-in list). The first milestone supports one on FREEHIRE only.
		for _, id := range []string{"JSEARCH", "ADZUNA", "FREEHIRE", "ARBEITSAGENTUR"} {
			if !chosen[id] {
				continue
			}
			if id != jobsearch.Freehire {
				return jobsearch.Plan{}, false, nil
			}
			selected = id
		}
	} else if s.searchEnvironment != nil && strings.EqualFold(s.searchEnvironment("DOSSIER_JOBS_SOURCE"), "freehire") {
		selected = jobsearch.Freehire
	}
	if selected != "" {
		paused, err := firstPageSettingsPaused(values["portalWithdrawalsKept"], func(query string) ([]byte, error) {
			var raw jsonColumn
			err := tx.QueryRowContext(ctx, query).Scan(&raw)
			return raw.Raw, err
		})
		if err != nil {
			return jobsearch.Plan{}, false, err
		}
		if paused {
			return jobsearch.Plan{}, false, nil
		}
		return jobsearch.Plan{Query: query, Portals: []jobsearch.PortalState{{ID: selected, Status: "waiting", Found: 0, Next: nil, Message: nil}}}, true, nil
	}
	return jobsearch.Plan{}, false, nil
}

func enabledSavedPortals(values map[string]string) (map[string]bool, bool, error) {
	chosen := map[string]bool{}
	if raw, present := values["portals"]; present {
		var saved map[string]struct {
			On bool `json:"on"`
		}
		if err := json.Unmarshal([]byte(raw), &saved); err != nil {
			return nil, true, err
		}
		for id, entry := range saved {
			if !portalIDPattern.MatchString(id) {
				return nil, true, errUnsupportedPortal
			}
			chosen[id] = entry.On
		}
		return chosen, true, nil
	}
	if values["jobSource"] != "" || values["portalKeysEnc"] != "" {
		chosen[strings.ToUpper(values["jobSource"])] = true
		return chosen, true, nil
	}
	return nil, false, nil
}

func firstPageSettingsPaused(keptRaw string, catalog func(string) ([]byte, error)) (bool, error) {
	raw, err := catalog(`SELECT withdrawn FROM "PortalCatalog" WHERE id=1`)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var entries []struct {
		ID string `json:"id"`
		At string `json:"withdrawnAt"`
	}
	if err := json.Unmarshal(raw, &entries); err != nil {
		return false, err
	}
	var kept map[string]string
	if keptRaw != "" && json.Unmarshal([]byte(keptRaw), &kept) != nil {
		return false, errors.New("invalid catalog retention")
	}
	for _, entry := range entries {
		if entry.ID == jobsearch.Freehire && kept[entry.ID] != entry.At {
			return true, nil
		}
	}
	return false, nil
}

func (s *Store) ConfigureJobSearch(getenv func(string) string) { s.searchEnvironment = getenv }
