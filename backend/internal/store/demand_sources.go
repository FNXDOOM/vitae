package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

func demandText(v any) bool         { _, ok := v.(string); return ok }
func demandNullableText(v any) bool { return v == nil || demandText(v) }
func demandNumber(v any) bool       { _, ok := v.(float64); return ok }

// A malformed score must not suppress the application it came from. Validate
// the entire stored breakdown just as breakdownOf does in src/lib/fit.ts.
func scoreAsks(raw []byte) ([]demandAsk, bool) {
	var data map[string]any
	if json.Unmarshal(raw, &data) != nil {
		return nil, false
	}
	factors, ok := data["factors"].([]any)
	if !ok {
		return nil, false
	}
	validFactor := snapshotSchemaEnum("requirements", "work", "seniority", "location", "education", "extra")
	for _, value := range factors {
		row, _ := value.(map[string]any)
		if !validFactor(row["factor"]) || !demandNumber(row["points"]) || !demandNumber(row["max"]) || !demandText(row["reason"]) {
			return nil, false
		}
	}
	capValue, present := data["cap"]
	if !present {
		return nil, false
	}
	if capValue != nil {
		row, _ := capValue.(map[string]any)
		if !demandNumber(row["at"]) || !demandText(row["reason"]) {
			return nil, false
		}
	}
	reqs, ok := data["requirements"].([]any)
	if !ok {
		return nil, false
	}
	var asks []demandAsk
	for _, value := range reqs {
		row, _ := value.(map[string]any)
		if !demandText(row["text"]) || !snapshotSchemaBoolean(row["mustHave"]) || !snapshotSchemaBoolean(row["covered"]) ||
			!snapshotSchemaRequired(row, "evidence", demandNullableText) || !demandNullableText(row["skill"]) {
			return nil, false
		}
		if name, _ := row["skill"].(string); name != "" {
			vote := gapVote
			if row["covered"] == true {
				vote = coveredVote
			}
			asks = append(asks, demandAsk{name, vote})
		}
	}
	return asks, true
}

// A known gap still hides a suggestion when the posting supplied the votes.
// Collect these keys only after validating the whole match.
func matchAsks(raw []byte, legacy []string, known map[string]bool) ([]demandAsk, []string) {
	var data map[string]any
	if json.Unmarshal(raw, &data) != nil {
		return nil, nil
	}
	items, _ := data["items"].([]any)
	var asks []demandAsk
	var hidden []string
	for i, value := range items {
		row, _ := value.(map[string]any)
		if !demandText(row["requirement"]) || !snapshotSchemaEnum("covered", "partial", "gap")(row["result"]) ||
			!snapshotSchemaRequired(row, "skill", demandNullableText) || !snapshotSchemaRequired(row, "note", demandNullableText) ||
			!snapshotSchemaStringList(row["experienceIds"]) || !snapshotSchemaOptional(row, "mustHave", snapshotSchemaBoolean) || !demandNullableText(row["addable"]) {
			return nil, nil
		}
		name, hasName := row["skill"].(string)
		if !hasName {
			addable, present := row["addable"]
			name, _ = addable.(string)
			if !present && i < len(legacy) {
				name = legacy[i]
			}
		}
		if name == "" {
			continue
		}
		vote := coveredVote
		if row["result"] == "gap" {
			vote = gapVote
		}
		asks = append(asks, demandAsk{name, vote})
		if known[row["requirement"].(string)] {
			hidden = append(hidden, skillKey(name))
		}
	}
	return asks, hidden
}

// SQLite can contain either Unix milliseconds or ISO timestamps from Prisma.
func (s *Store) demandSince(column string, since time.Time) (string, any) {
	if s.dialect == DialectPostgres {
		return column + `>=?`, timestampArg(s.dialect, since)
	}
	// Driver-written time.Time strings can include a zone name, which
	// unixepoch cannot parse. Let the timestamp scanner decide those rows.
	return `COALESCE(CASE WHEN typeof(` + column + `) IN ('integer','real') THEN ` + column + ` ELSE round(unixepoch(` + column + `,'subsec')*1000) END >= ?,true)`, since.UnixMilli()
}

func (s *Store) demandSources(ctx context.Context, tx *sql.Tx, profile string, now time.Time, hidden map[string]bool) ([]demandSource, error) {
	since := now.Truncate(time.Millisecond).Add(-90 * 24 * time.Hour)
	filter, arg := s.demandSince(`sc."updatedAt"`, since)
	counted := map[string]bool{}
	scores, err := querySnapshotRows(ctx, s, tx, `SELECT p.company,p."applicationId",sc."updatedAt",sc.breakdown
		FROM "PostingScore" sc JOIN "Posting" p ON p.source=sc.source AND p."externalId"=sc."externalId"
		WHERE sc."profileId"=? AND (p."savedAt" IS NOT NULL OR p."applicationId" IS NOT NULL) AND `+filter+` ORDER BY p.id`,
		[]any{profile, arg}, func(row rowScanner) (demandSource, error) {
			var src demandSource
			var app sql.NullString
			var at timestamp
			var raw jsonColumn
			if err := row.Scan(&src.company, &app, &at, &raw); err != nil {
				return src, err
			}
			if at.Time.Before(since) {
				return src, nil
			}
			src.at = at.Time
			asks, valid := scoreAsks(raw.Raw)
			if valid && app.Valid {
				counted[app.String] = true
			}
			src.asks = asks
			return src, nil
		})
	if err != nil {
		return nil, err
	}
	filter, arg = s.demandSince(`a."createdAt"`, since)
	where := ` WHERE NOT a."awaitingReview" AND (a."profileId"=? OR (a."profileId" IS NULL AND
		(SELECT id FROM "Profile" ORDER BY sort,"createdAt" LIMIT 1)=?)) AND ` + filter
	args := []any{profile, profile, arg}
	known := map[string]map[string]bool{}
	_, err = querySnapshotRows(ctx, s, tx, `SELECT a.id,g.requirement FROM "Application" a JOIN "KnownGap" g ON g."applicationId"=a.id`+where, args,
		func(row rowScanner) (struct{}, error) {
			var id, requirement string
			if err := row.Scan(&id, &requirement); err != nil {
				return struct{}{}, err
			}
			if known[id] == nil {
				known[id] = map[string]bool{}
			}
			known[id][requirement] = true
			return struct{}{}, nil
		})
	if err != nil {
		return nil, err
	}
	apps, err := querySnapshotRows(ctx, s, tx, `SELECT a.id,a.company,a."createdAt",a."match",a.extracted FROM "Application" a`+where+` ORDER BY a.id`, args,
		func(row rowScanner) (demandSource, error) {
			var src demandSource
			var id string
			var at timestamp
			var match, extracted jsonColumn
			if err := row.Scan(&id, &src.company, &at, &match, &extracted); err != nil {
				return src, err
			}
			if at.Time.Before(since) {
				return src, nil
			}
			src.at = at.Time
			if counted[id] && len(known[id]) == 0 {
				return src, nil
			}
			legacy := extractedSkillNames(string(extracted.Raw), 0)
			asks, keys := matchAsks(match.Raw, legacy, known[id])
			for _, key := range keys {
				hidden[key] = true
			}
			if !counted[id] {
				src.asks = asks
				for _, name := range legacy {
					if name != "" {
						src.asks = append(src.asks, demandAsk{name, unknownVote})
					}
				}
			}
			return src, nil
		})
	if err != nil {
		return nil, err
	}
	return append(scores, apps...), nil
}
