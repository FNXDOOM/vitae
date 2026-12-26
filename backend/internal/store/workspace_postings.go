package store

import (
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

func (w *workspace) loadPostings() error {
	var err error
	w.items, err = w.rows(`SELECT p.id,p.title,p.company,p.place,p.source,p."dismissReason" AS reason,p."applicationId" IS NULL AS bool_linkable,
 p."seenAt" IS NOT NULL AS bool_seen,p."savedAt" IS NOT NULL AS bool_saved,
 p."archivedAt" IS NOT NULL AS bool_archived,p."dismissedAt" IS NOT NULL AS bool_dismissed,
 p."postedAt",p."savedAt",p."dismissedAt",p.salary,COALESCE(p."salaryMin",p."salaryMax") AS pay,p."salaryCurrency" AS currency,
 p.url,p."updatedAt" AS _stamp
 FROM "Posting" p WHERE p."mergedIntoId" IS NULL AND p."removedAt" IS NULL
 ORDER BY p."lastFoundAt" DESC,p."postedAt" DESC NULLS LAST,p.id`)
	if err != nil {
		return err
	}
	if err = w.libraryDetails(); err != nil {
		return err
	}
	searches, err := w.rows(`SELECT id,query,"agentSearchName" IS NOT NULL AS bool_agent,"updatedAt" AS _stamp FROM "PostingSearch" ORDER BY "createdAt" DESC,id`)
	if err != nil {
		return err
	}
	for _, search := range searches {
		var q command
		if json.Unmarshal([]byte(search["query"].(string)), &q) != nil {
			return ErrConflict
		}
		search["keywords"] = q.str("keywords")
		delete(search, "query")
	}
	w.view["searches"] = searches
	return nil
}

var olderScore = regexp.MustCompile(`^(score-posting@[12]|score-posting-jev@1)\b`)

func postingLinkKey(u *url.URL) string {
	params := u.Query()
	for key := range params {
		if trackingParam.MatchString(key) {
			params.Del(key)
		}
	}
	key := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.") + strings.TrimRight(u.EscapedPath(), "/")
	if len(params) > 0 {
		key += "?" + params.Encode()
	}
	return key
}

// Return the selected profile's totals and an anonymous best fit. Keep
// requirements, application IDs, source URLs and preferences private.
func (w *workspace) libraryDetails() error {
	settings, err := w.rows(`SELECT value FROM "Setting" WHERE "key"='excludedEmployers'`)
	if err != nil {
		return err
	}
	var names []string
	if len(settings) > 0 {
		if json.Unmarshal([]byte(settings[0]["value"].(string)), &names) != nil {
			return ErrConflict
		}
		for i, name := range names {
			names[i] = foldedName(name, true)
		}
	}
	apps, err := w.rows(`SELECT "postingUrl" AS url FROM "Application" WHERE "profileId"=? AND NOT "awaitingReview" AND "postingUrl"<>''`, w.Profile)
	if err != nil {
		return err
	}
	applied := map[string]bool{}
	for _, app := range apps {
		if u, e := url.Parse(app["url"].(string)); e == nil && u.Hostname() != "" {
			applied[postingLinkKey(u)] = true
		}
	}
	byID := map[any]workspaceRow{}
	kept := w.items[:0]
	for _, item := range w.items {
		company := " " + foldedName(item["company"].(string), true) + " "
		if item["saved"] == false && item["dismissed"] == false && item["linkable"] == true && slices.ContainsFunc(names, func(n string) bool { return n != "" && strings.Contains(company, " "+n+" ") }) {
			continue
		}
		item["applied"] = item["linkable"] == false
		if u, e := url.Parse(item["url"].(string)); e == nil && u.Hostname() != "" && applied[postingLinkKey(u)] {
			item["applied"] = true
		}
		delete(item, "url")
		for _, k := range []string{"postedAt", "savedAt", "dismissedAt"} {
			if item[k] != nil {
				at, e := parseTimestamp(item[k])
				if e != nil {
					return e
				}
				item[k] = at.UTC()
			}
		}
		item["sources"] = []string{item["source"].(string)}
		item["merged"] = 1
		item["finds"] = []string{}
		item["findOrder"] = []int{}
		byID[item["id"]] = item
		kept = append(kept, item)
	}
	w.items = kept
	merged, err := w.rows(`SELECT "mergedIntoId" AS parent,source,id AS _child FROM "Posting" WHERE "mergedIntoId" IS NOT NULL ORDER BY id`)
	if err != nil {
		return err
	}
	for _, m := range merged {
		if item := byID[m["parent"]]; item != nil {
			item["sources"] = append(item["sources"].([]string), m["source"].(string))
			item["merged"] = item["merged"].(int) + 1
		}
	}
	finds, err := w.rows(`SELECT "postingId","searchId" FROM "PostingFind" ORDER BY "foundAt",id`)
	if err != nil {
		return err
	}
	for rank, f := range finds {
		if item := byID[f["postingId"]]; item != nil {
			item["finds"] = append(item["finds"].([]string), f["searchId"].(string))
			item["findOrder"] = append(item["findOrder"].([]int), rank)
		}
	}
	scores, err := w.tx.QueryContext(w.ctx, `SELECT p.id,s."profileId",s.score,s."scoredWith",s.breakdown
 FROM "PostingScore" s JOIN "Posting" p ON p.source=s.source AND p."externalId"=s."externalId"
 JOIN "Profile" r ON r.id=s."profileId"
 WHERE s.breakdown IS NOT NULL AND p."mergedIntoId" IS NULL AND p."removedAt" IS NULL
 ORDER BY r.sort,r."createdAt",r.id,p.id LIMIT 5001`)
	if err != nil {
		return err
	}
	defer scores.Close()
	for n := 0; scores.Next(); n++ {
		if n >= 5000 {
			return ErrConflict
		}
		var id, profile, model string
		var score int
		var raw []byte
		if err := scores.Scan(&id, &profile, &score, &model, &raw); err != nil {
			return err
		}
		item := byID[id]
		var breakdown struct {
			Requirements []struct{ Covered, MustHave bool }
			Factors      []json.RawMessage
		}
		if item == nil || json.Unmarshal(raw, &breakdown) != nil || breakdown.Requirements == nil || breakdown.Factors == nil {
			continue
		}
		hits, missing := 0, 0
		for _, r := range breakdown.Requirements {
			if r.Covered {
				hits++
			} else if r.MustHave {
				missing++
			}
		}
		fit := workspaceRow{"covered": hits, "total": len(breakdown.Requirements), "missing": missing}
		if !olderScore.MatchString(model) {
			fit["estimate"] = max(0, min(score, 100))
		}
		if profile == w.Profile {
			for k, v := range fit {
				item[k] = v
			}
		}
		// The first profile wins a tie, even if another has a higher estimate.
		best, _ := item["bestFit"].(workspaceRow)
		if best == nil || betterPostingFit(fit, best) {
			item["bestFit"] = fit
		}
	}
	return scores.Err()
}

func betterPostingFit(a, b workspaceRow) bool {
	share := func(f workspaceRow) float64 {
		total := f["total"].(int)
		if total == 0 {
			return -1
		}
		return float64(f["covered"].(int)) / float64(total)
	}
	x, y := share(a), share(b)
	return x > y || x == y && a["missing"].(int) < b["missing"].(int)
}

func (w *workspace) changePosting(c command) error {
	id := c.str("id")
	switch c["action"] {
	case "ADD", "PASTE":
		return w.addPosition(c)
	case "SEEN", "MOVE_BACK", "REMOVE":
		return w.bulkPostings(c)
	case "DELETE_SEARCH":
		if !c.exact("id", "confirm") || c["confirm"] != true {
			return ErrValidation
		}
		if findRow(w.view["searches"].([]workspaceRow), id) == nil {
			return ErrConflict
		}
		return w.one(`DELETE FROM "PostingSearch" WHERE id=?`, id)
	}
	item := findRow(w.items, id)
	if item == nil {
		return ErrConflict
	}
	const candidates = `(source,"externalId") IN (SELECT source,"externalId" FROM "Posting" WHERE id=?)`
	switch c["action"] {
	case "SAVE":
		if !c.exact("id") {
			return ErrValidation
		}
		return w.one(`UPDATE "Posting" SET "savedAt"=?,"seenAt"=?,"dismissedAt"=NULL,"dismissReason"='', "archivedAt"=NULL,"updatedAt"=? WHERE id=?`, w.stamp, w.stamp, w.stamp, id)
	case "DISMISS":
		if !c.exact("id") {
			return ErrValidation
		}
		if item["dismissed"] == true {
			return ErrConflict
		}
		if err := w.exec(`DELETE FROM "AgentCandidateSearch" WHERE "candidateId" IN (SELECT id FROM "AgentCandidate" WHERE status='SCORED' AND `+candidates+`)`, id); err != nil {
			return err
		}
		if err := w.exec(`UPDATE "AgentCandidate" SET status='DISMISSED',"updatedAt"=? WHERE status='SCORED' AND `+candidates, w.stamp, id); err != nil {
			return err
		}
		return w.one(`UPDATE "Posting" SET "savedAt"=NULL,"seenAt"=?,"dismissedAt"=?,"dismissReason"='',description='',complete=false,"archivedAt"=NULL,"updatedAt"=? WHERE id=?`, w.stamp, w.stamp, w.stamp, id)
	case "RESTORE":
		if !c.exact("id", "saved") || !c.boolean("saved") {
			return ErrValidation
		}
		if item["dismissed"] != true {
			return ErrConflict
		}
		if err := w.exec(`UPDATE "AgentCandidate" SET status='SCORED',"updatedAt"=? WHERE status='DISMISSED' AND description<>'' AND `+candidates, w.stamp, id); err != nil {
			return err
		}
		var saved any
		if c["saved"] == true {
			saved = w.stamp
		}
		return w.one(`UPDATE "Posting" SET "savedAt"=?,"dismissedAt"=NULL,"dismissReason"='', "updatedAt"=? WHERE id=?`, saved, w.stamp, id)
	case "REASON":
		if !c.exact("id", "reason") || !c.text("reason", 1000) {
			return ErrValidation
		}
		reason := strings.Join(strings.Fields(c.str("reason")), " ")
		if u := utf16.Encode([]rune(reason)); len(u) > 200 {
			reason = string(utf16.Decode(u[:200]))
		}
		return w.one(`UPDATE "Posting" SET "dismissReason"=?,"updatedAt"=? WHERE id=? AND "dismissedAt" IS NOT NULL`, reason, w.stamp, id)
	case "SPLIT":
		if !c.exact("id") {
			return ErrValidation
		}
		return w.splitPosting(id, item["source"].(string))
	}
	return ErrValidation
}

func (w *workspace) bulkPostings(c command) error {
	ids, _ := c["ids"].([]any)
	if len(ids) == 0 || len(ids) > 500 {
		return ErrValidation
	}
	if c["action"] == "REMOVE" {
		if !c.exact("ids", "confirm") || c["confirm"] != true {
			return ErrValidation
		}
	} else if !c.exact("ids") {
		return ErrValidation
	}
	seen := map[string]bool{}
	for _, value := range ids {
		id, _ := value.(string)
		if id == "" || seen[id] {
			return ErrValidation
		}
		seen[id] = true
		item := findRow(w.items, id)
		if item == nil {
			return ErrConflict
		}
		var err error
		switch c["action"] {
		case "SEEN":
			if item["seen"] == true {
				continue
			}
			err = w.one(`UPDATE "Posting" SET "seenAt"=?,"updatedAt"=? WHERE id=? AND "seenAt" IS NULL`, w.stamp, w.stamp, id)
		case "MOVE_BACK":
			err = w.one(`UPDATE "Posting" SET "archivedAt"=NULL,"seenAt"=?,"movedBackAt"=?,"updatedAt"=? WHERE id=? AND "archivedAt" IS NOT NULL`, w.stamp, w.stamp, w.stamp, id)
		case "REMOVE":
			err = w.one(`UPDATE "Posting" SET "removedAt"=?,description='',complete=false,"updatedAt"=? WHERE id=? AND "archivedAt" IS NOT NULL`, w.stamp, w.stamp, id)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (w *workspace) splitPosting(id, source string) error {
	merged, err := w.rows(`SELECT id,source FROM "Posting" WHERE "mergedIntoId"=? ORDER BY id`, id)
	if err != nil {
		return err
	}
	if len(merged) == 0 {
		return ErrConflict
	}
	for _, child := range merged {
		if err := w.one(`UPDATE "Posting" SET "mergedIntoId"=NULL,"seenAt"=NULL,"updatedAt"=? WHERE id=?`, w.stamp, child["id"]); err != nil {
			return err
		}
		finds, err := w.rows(`SELECT id FROM "PostingFind" WHERE "postingId"=? AND portal=?`, id, child["source"])
		if err != nil {
			return err
		}
		for _, find := range finds {
			fresh, err := randomid.New("find_")
			if err != nil {
				return err
			}
			if err = w.exec(`INSERT INTO "PostingFind" (id,"postingId","searchId",portal,"foundAt") SELECT ?,?,"searchId",portal,"foundAt" FROM "PostingFind" WHERE id=? ON CONFLICT ("postingId","searchId") DO NOTHING`, fresh, child["id"], find["id"]); err != nil {
				return err
			}
			if source != child["source"] {
				if err = w.one(`DELETE FROM "PostingFind" WHERE id=?`, find["id"]); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

var trackingParam = regexp.MustCompile(`(?i)^(utm_.*|trackingid|refid|ref|src|source|from|gh_src|lever-source|trk|trkinfo|sid|campaign|cmp|mc_cid|mc_eid|fbclid|gclid|msclkid|originalsubdomain)$`)
var remotePlace = regexp.MustCompile(`(?i)\bremote\b`)
var legalForms = strings.Fields("and gmbh ag se kg kgaa ug ohg ev mbh co cie inc incorporated llc llp lp ltd limited plc corp corporation company bv nv vof sa sas sarl srl spa sl sau oy oyj ab as asa aps pty pte kk group holding holdings")

func (w *workspace) addPosition(c command) error {
	pasted := c["action"] == "PASTE"
	fields := []string{"title", "company", "place", "salary", "url", "description"}
	if pasted {
		fields = append(fields, "mode")
		if !c.text("mode", 200) {
			return ErrValidation
		}
	}
	if !c.exact(fields...) {
		return ErrValidation
	}
	for k, limit := range map[string]int{"title": 500, "company": 300, "place": 300, "salary": 200, "url": 2000, "description": 100000} {
		if !c.text(k, limit) {
			return ErrValidation
		}
	}
	tidy := func(k string) string { return strings.Join(strings.Fields(c.str(k)), " ") }
	title, company, place := tidy("title"), tidy("company"), tidy("place")
	if !pasted && title == "" && company == "" {
		return ErrValidation
	}
	same := "named " + strings.ToLower(strings.Join([]string{title, company, place}, " | "))
	link := documentTrim(c.str("url"))
	if link != "" {
		if !strings.Contains(link, "://") {
			link = "https://" + link
		}
		u, err := url.Parse(link)
		if err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
			return ErrValidation
		}
		_, err = url.ParseQuery(u.RawQuery)
		if err != nil {
			return ErrValidation
		}
		same = "link " + postingLinkKey(u)
		link = u.String()
	}
	words := strings.Fields(foldedName(company, true))
	for len(words) > 1 && slices.Contains(legalForms, words[len(words)-1]) {
		words = words[:len(words)-1]
	}
	description := documentTrim(c.str("description"))
	source := "ADDED"
	var remote any
	if pasted {
		if description == "" {
			return ErrValidation
		}
		source = "PASTED"
		same = tidy("description")
		if regexp.MustCompile(`(?i)\b(remote|home ?office)\b`).MatchString(c.str("mode")) {
			remote = true
		}
	} else if remotePlace.MatchString(place) {
		remote = true
	}
	id, err := randomid.New("posting_")
	if err != nil {
		return err
	}
	pay := parsePostingPay(tidy("salary"))
	return w.one(`INSERT INTO "Posting" (id,source,"externalId",title,company,place,remote,salary,url,description,complete,"matchCompany","createdAt","updatedAt","savedAt","seenAt","lastFoundAt","salaryMin","salaryMax","salaryPeriod","salaryCurrency")
 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT (source,"externalId") DO UPDATE SET title=excluded.title,company=excluded.company,place=excluded.place,remote=excluded.remote,
  salary=excluded.salary,url=excluded.url,"matchCompany"=excluded."matchCompany",
  "salaryMin"=excluded."salaryMin","salaryMax"=excluded."salaryMax","salaryPeriod"=excluded."salaryPeriod","salaryCurrency"=excluded."salaryCurrency",
 description=CASE WHEN excluded.complete THEN excluded.description ELSE "Posting".description END,
 complete=("Posting".complete OR excluded.complete),"updatedAt"=excluded."updatedAt","savedAt"=excluded."savedAt","seenAt"=excluded."seenAt",
 "dismissedAt"=NULL,"dismissReason"='', "archivedAt"=NULL WHERE "Posting"."removedAt" IS NULL AND "Posting"."mergedIntoId" IS NULL`,
		id, source, auth.HashToken(same)[:32], title, company, place, remote, tidy("salary"), link, description, description != "", strings.Join(words, " "), w.stamp, w.stamp, w.stamp, w.stamp, w.stamp, pay.low, pay.high, pay.period, pay.currency)
}
