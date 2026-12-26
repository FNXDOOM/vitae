package store

import (
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

func jumpFold(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsMark(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, norm.NFD.String(text))
}

// Rank matches in Go for identical ordering on both database engines.
func (w *workspace) loadJump() error {
	words := strings.Fields(jumpFold(w.Query))
	add := func(group string, items []workspaceRow) {
		var buckets [3][]workspaceRow
		for _, item := range items {
			label := jumpFold(item["label"].(string))
			if slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(label, word) }) {
				continue
			}
			rank := 0
			if len(words) > 0 {
				if strings.HasPrefix(label, strings.Join(words, " ")) {
					rank = 2
				} else if slices.ContainsFunc(strings.FieldsFunc(label, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(",·/()-", r) }), func(part string) bool { return strings.HasPrefix(part, words[0]) }) {
					rank = 1
				}
			}
			item["group"] = group
			buckets[rank] = append(buckets[rank], item)
		}
		remaining := 6
		for rank := 2; rank >= 0; rank-- {
			n := min(len(buckets[rank]), remaining)
			w.items = append(w.items, buckets[rank][:n]...)
			remaining -= n
		}
	}
	apps, err := w.rows(`SELECT id,role,title,company,status,"archivedAt" IS NOT NULL AS bool_archived FROM "Application" WHERE "profileId"=? AND NOT "awaitingReview" ORDER BY "updatedAt" DESC,id`, w.Profile)
	if err != nil {
		return err
	}
	recent := []workspaceRow{}
	for _, a := range apps {
		label := strings.Trim(strings.Join([]string{a["role"].(string), a["company"].(string)}, " · "), " ·")
		if label == "" {
			label = a["title"].(string)
		}
		if label == "" {
			label = "Untitled application"
		}
		a["label"] = label
		if a["archived"] == false && len(recent) < 5 {
			recent = append(recent, a)
		}
	}
	if len(words) == 0 {
		add("Recent applications", recent)
		return nil
	}
	add("Applications", apps)
	jobs, err := w.rows(`SELECT id,title,company,source,"externalId","savedAt" IS NOT NULL AS bool_saved FROM "Posting" WHERE "removedAt" IS NULL AND "mergedIntoId" IS NULL AND "archivedAt" IS NULL AND "dismissedAt" IS NULL AND ("savedAt" IS NOT NULL OR "seenAt" IS NULL) ORDER BY "createdAt" DESC,id`)
	if err != nil {
		return err
	}
	for _, j := range jobs {
		j["label"] = strings.Trim(j["title"].(string)+" · "+j["company"].(string), " ·")
	}
	add("Positions", jobs)
	profiles, err := w.rows(`SELECT id,name AS label FROM "Profile" ORDER BY sort,"createdAt",id`)
	if err != nil {
		return err
	}
	add("Profiles", profiles)
	return nil
}
