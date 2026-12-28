package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/jobsearch"
)

var portalIDPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,39}$`)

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
	// A legacy key or consent record suppresses environment defaults even
	// when no source is selected. Only request the presence of those values.
	rows, err := tx.QueryContext(ctx, `SELECT "key",
		CASE WHEN "key" IN ('portals','jobSource','portalWithdrawalsKept') THEN value
			WHEN value <> '' THEN 'present' ELSE '' END
		FROM "Setting" WHERE "key" IN ('portals','portalKeysEnc','jobSource','portalWithdrawalsKept',
			'jsearchKeyEnc','adzunaKeyEnc','adzunaAppId','arbeitsagenturAcceptedAt')`)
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
	if err := rows.Err(); err != nil {
		return jobsearch.Plan{}, false, err
	}
	if !freehireEnabled(values, s.searchEnvironment) {
		return jobsearch.Plan{}, false, nil
	}
	var raw jsonColumn
	err = tx.QueryRowContext(ctx, `SELECT withdrawn FROM "PortalCatalog" WHERE id=1`).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return jobsearch.Plan{}, false, err
	}
	if err == nil && !freehireAllowed(raw.Raw, values["portalWithdrawalsKept"]) {
		return jobsearch.Plan{}, false, nil
	}
	return jobsearch.Plan{Query: query, Portals: []jobsearch.PortalState{{ID: jobsearch.Freehire, Status: "waiting"}}}, true, nil
}

// Invalid configuration is a permanent refusal. Returning a transient error
// here would leave the same job at the head of the queue indefinitely.
func freehireEnabled(values map[string]string, getenv func(string) string) bool {
	if raw, present := values["portals"]; present {
		var saved domain.JSONObject
		if json.Unmarshal([]byte(raw), &saved) != nil {
			return false
		}
		for id, value := range saved {
			var entry domain.JSONObject
			if !portalIDPattern.MatchString(id) || json.Unmarshal(value, &entry) != nil {
				return false
			}
			want := "false"
			if id == jobsearch.Freehire {
				want = "true"
			}
			if string(entry["on"]) != want {
				return false
			}
		}
		return saved[jobsearch.Freehire] != nil
	}
	if source, present := values["jobSource"]; present {
		return source == jobsearch.Freehire
	}
	for _, key := range []string{"portalKeysEnc", "jsearchKeyEnc", "adzunaKeyEnc", "adzunaAppId", "arbeitsagenturAcceptedAt"} {
		if values[key] != "" {
			return false
		}
	}
	return getenv != nil && getenv("DOSSIER_JOBS_SOURCE") == "freehire"
}

func freehireAllowed(raw []byte, keptRaw string) bool {
	var entries []domain.JSONObject
	if json.Unmarshal(raw, &entries) != nil || entries == nil {
		return false
	}
	var kept domain.JSONObject
	if keptRaw != "" && json.Unmarshal([]byte(keptRaw), &kept) != nil {
		return false
	}
	for _, entry := range entries {
		var id, at, accepted string
		if json.Unmarshal(entry["id"], &id) != nil || !portalIDPattern.MatchString(id) {
			return false
		}
		if id == jobsearch.Freehire {
			if json.Unmarshal(entry["withdrawnAt"], &at) != nil || json.Unmarshal(kept[id], &accepted) != nil || at != accepted {
				return false
			}
			if _, err := time.Parse(time.RFC3339Nano, at); err != nil {
				return false
			}
		}
	}
	return true
}

func (s *Store) ConfigureJobSearch(getenv func(string) string) { s.searchEnvironment = getenv }
