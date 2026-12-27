package store

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/FNXDOOM/vitae/backend/internal/randomid"
	"golang.org/x/text/unicode/norm"
)

//go:embed search_countries.json
var searchCountryData []byte

var searchCountries = func() map[string]string {
	var names map[string]string
	if err := json.Unmarshal(searchCountryData, &names); err != nil {
		panic(err)
	}
	return names
}()

func foldedName(name string, employer bool) string {
	if employer {
		name = strings.ReplaceAll(norm.NFKD.String(name), "&", " and ")
	} else {
		name = norm.NFD.String(name)
	}
	name = strings.Map(func(r rune) rune {
		if unicode.IsMark(r) {
			return -1
		}
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return unicode.ToLower(r)
		}
		return ' '
	}, name)
	return strings.Join(strings.Fields(name), " ")
}
func (w *workspace) setting(k, v string) error {
	return w.one(`INSERT INTO "Setting" ("key",value,"updatedAt") VALUES (?,?,?) ON CONFLICT ("key") DO UPDATE SET value=excluded.value,"updatedAt"=excluded."updatedAt"`, k, v, w.stamp)
}
func (w *workspace) loadPreferences() error {
	keys := `'dashboardPeriod','quietDays','dailyNote','browserTimeZone','excludedEmployers','arbeitsagenturAcceptedAt','portals'`
	if w.Area == "agent" {
		keys = `'agentEnabled','agentHour','agentCovers','agentMinScore','agentMaxScores','agentMaxDrafts','agentAutoDraft'`
	}
	rows, err := w.rows(`SELECT "key",value,"updatedAt" AS _stamp FROM "Setting" WHERE "key" IN (` + keys + `) ORDER BY "key"`)
	if err != nil {
		return err
	}
	settings := map[string]string{}
	for _, row := range rows {
		settings[row["key"].(string)] = row["value"].(string)
	}
	w.private = append(w.private, settings)
	number := func(k string, min, max, fallback int) int {
		v, err := strconv.Atoi(settings[k])
		if err != nil || v < min || v > max {
			return fallback
		}
		return v
	}
	if w.Area == "agent" {
		covers := "any"
		switch score := number("agentMinScore", 0, 100, 70); {
		case score >= 90:
			covers = "all"
		case score >= 70:
			covers = "two-thirds"
		case score >= 50:
			covers = "half"
		}
		w.view["settings"] = workspaceRow{"enabled": settings["agentEnabled"] == "true", "hour": number("agentHour", 0, 23, 7), "covers": settingEnum(settings, "agentCovers", []string{"any", "half", "two-thirds", "all"}, covers), "maxScores": number("agentMaxScores", 1, 30, 15), "maxDrafts": number("agentMaxDrafts", 0, 10, 3), "autoDraft": settings["agentAutoDraft"] == "true"}
		w.view["profiles"], err = w.searchProfiles()
		if err != nil {
			return err
		}
		w.items, err = w.rows(`SELECT id,name,"profileId","allProfiles" AS "bool_allProfiles",enabled AS bool_enabled,query,sort,"updatedAt" AS _stamp FROM "AgentSearch" ORDER BY sort,"createdAt",id`)
		if err != nil {
			return err
		}
		for _, item := range w.items {
			var query command
			if json.Unmarshal([]byte(item["query"].(string)), &query) != nil || query == nil {
				return ErrConflict
			}
			item["query"] = query
		}
		return nil
	}
	w.view["period"] = settingEnum(settings, "dashboardPeriod", []string{"all", "30d", "90d"}, "all")
	w.view["days"] = number("quietDays", 1, 60, 7)
	accepted := settings["arbeitsagenturAcceptedAt"]
	if raw, ok := settings["portals"]; ok {
		// Current settings supersede the legacy acknowledgement. Preserve other
		// fields and sources verbatim and never project the configuration to mobile.
		if json.Unmarshal([]byte(raw), &w.portals) != nil || w.portals == nil {
			return ErrConflict
		}
		accepted = ""
		_ = json.Unmarshal(w.portals["ARBEITSAGENTUR"]["acceptedAt"], &accepted)
	} else {
		// Keep legacy imports on the legacy path until Next migrates their keys.
		var legacy int
		if err := w.row(`SELECT COUNT(*) FROM "Setting" WHERE "key" IN ('jobSource','jsearchKeyEnc','adzunaKeyEnc','adzunaAppId','arbeitsagenturAcceptedAt')`).Scan(&legacy); err != nil {
			return err
		}
		w.private = append(w.private, legacy, w.JobSource)
		if legacy == 0 {
			w.portals = map[string]map[string]json.RawMessage{}
			switch w.JobSource {
			case "ADZUNA", "JSEARCH", "FREEHIRE", "ARBEITSAGENTUR":
				w.portals[w.JobSource] = map[string]json.RawMessage{"on": json.RawMessage("true"), "fields": json.RawMessage("{}"), "acceptedAt": json.RawMessage("null")}
			}
		}
	}
	_, parseErr := time.Parse(time.RFC3339, accepted)
	w.view["offered"] = !w.DisableArbeitsagentur
	w.view["accepted"] = parseErr == nil
	var employers []string
	if json.Unmarshal([]byte(settings["excludedEmployers"]), &employers) != nil || employers == nil {
		employers = []string{}
	}
	w.view["employers"] = employers
	zone := time.Local
	if z := settings["browserTimeZone"]; z != "" {
		if loc, e := time.LoadLocation(z); e == nil {
			zone = loc
		}
	}
	day := w.now.In(zone).Format("2006-01-02")
	var note command
	if json.Unmarshal([]byte(settings["dailyNote"]), &note) != nil || note["day"] != day {
		note = command{"day": day, "text": "", "rewrites": 0}
	}
	w.view["note"], w.view["hidden"] = note.str("text"), note["hidden"] == true
	w.private = append(w.private, note)
	return nil
}

// Reuse the profile validators. Never project workplace answers unrelated to
// the search, such as relocation choices or the list of remote countries.
func (w *workspace) searchProfiles() ([]workspaceRow, error) {
	if !w.SearchDefaults {
		return w.rows(`SELECT id,name FROM "Profile" ORDER BY sort,"createdAt",id`)
	}
	fields, err := w.rows(`SELECT "key",value FROM "ProfileField" WHERE "key" IN ('city','country')`)
	if err != nil {
		return nil, err
	}
	location := map[string]string{}
	for _, f := range fields {
		location[f["key"].(string)] = documentTrim(f["value"].(string))
	}
	location["country"] = searchCountries[foldedName(location["country"], false)]
	profiles, err := w.rows(`SELECT id,name,"levelFrom","levelTo",workplace FROM "Profile" ORDER BY sort,"createdAt",id`)
	if err != nil {
		return nil, err
	}
	for i, p := range profiles {
		row := command(p)
		work := storedWorkplace([]byte(row.str("workplace")))
		defaults := workspaceRow{"experience": "any", "place": location["city"], "country": location["country"], "radiusKm": work.RadiusKM, "remoteOnly": false}
		if len(work.Modes) == 1 && work.Modes[0] == "REMOTE" {
			defaults["place"], defaults["radiusKm"], defaults["remoteOnly"] = "", nil, true
		}
		if levels := profileLevels(row.str("levelFrom"), row.str("levelTo")); levels != nil {
			defaults["experience"] = levels.From
			if levels.From != levels.To {
				defaults["experienceTo"] = levels.To
			}
		}
		profiles[i] = workspaceRow{"id": p["id"], "name": p["name"], "defaults": defaults}
	}
	return profiles, nil
}

func (w *workspace) changePreferences(c command) error {
	switch c["action"] {
	case "PERIOD":
		if c.exact("period") && c.one("period", "all", "30d", "90d") {
			return w.setting("dashboardPeriod", c.str("period"))
		}
	case "DAYS":
		if c.exact("days") && c.integer("days", 1, 60) {
			return w.setting("quietDays", fmt.Sprint(c["days"]))
		}
	case "ACCEPT":
		if c.exact("confirm") && c["confirm"] == true && !w.DisableArbeitsagentur {
			stamp := w.now.UTC().Format("2006-01-02T15:04:05.000Z")
			if w.portals == nil {
				return w.setting("arbeitsagenturAcceptedAt", stamp)
			}
			ba := w.portals["ARBEITSAGENTUR"]
			if ba == nil {
				ba = map[string]json.RawMessage{"on": json.RawMessage("false"), "fields": json.RawMessage("{}")}
				w.portals["ARBEITSAGENTUR"] = ba
			}
			ba["acceptedAt"], _ = json.Marshal(stamp)
			raw, err := json.Marshal(w.portals)
			if err != nil {
				return err
			}
			return w.setting("portals", string(raw))
		}
	case "HIDE":
		if !c.exact() {
			return ErrValidation
		}
		note := w.private[len(w.private)-1].(command)
		note["hidden"] = true
		raw, err := json.Marshal(note)
		if err != nil {
			return err
		}
		return w.setting("dailyNote", string(raw))
	case "EMPLOYERS":
		if !c.exact("text") || !c.text("text", 20000) {
			return ErrValidation
		}
		seen := map[string]bool{}
		names := []string{}
		for _, line := range strings.Split(c.str("text"), "\n") {
			name := strings.Join(strings.Fields(line), " ")
			if units := utf16.Encode([]rune(name)); len(units) > 100 {
				name = string(utf16.Decode(units[:100]))
			}
			key := foldedName(name, true)
			if key != "" && !seen[key] {
				seen[key] = true
				names = append(names, name)
			}
			if len(names) == 100 {
				break
			}
		}
		raw, err := json.Marshal(names)
		if err != nil {
			return err
		}
		return w.setting("excludedEmployers", string(raw))
	}
	return ErrValidation
}

var countryCode = regexp.MustCompile(`^[a-z]{2}$`)

func validSearch(q command, enabled bool) bool {
	if !q.text("keywords", 200) || documentTrim(q.str("keywords")) == "" || !q.text("place", 200) || !q.text("country", 2) || !q.boolean("remoteOnly") || !q.one("postedWithin", "any", "day", "3days", "week", "month") {
		return false
	}
	if (enabled || q.str("country") != "") && !countryCode.MatchString(q.str("country")) {
		return false
	}
	if _, ok := q["radiusKm"]; !ok {
		return false
	}
	switch q["radiusKm"] {
	case nil, float64(10), float64(25), float64(50), float64(100), float64(200):
	default:
		return false
	}
	for key := range q {
		switch key {
		case "keywords", "country", "place", "radiusKm", "remoteOnly", "postedWithin":
		case "experience", "experienceTo":
			if !q.one(key, "any", "intern", "junior", "mid", "senior", "lead") {
				return false
			}
		case "payMin":
			if !q.integer(key, 1, 100000000) {
				return false
			}
		case "payReach", "payNeedsSalary", "payNeedsCurrency":
			if q[key] != true {
				return false
			}
		default:
			return false
		}
	}
	return true
}
func (w *workspace) changeAgent(c command) error {
	id := c.str("id")
	item := findRow(w.items, id)
	switch c["action"] {
	case "SETTINGS":
		changes, _ := c["changes"].(map[string]any)
		values := command(changes)
		if !c.exact("changes") || len(values) == 0 {
			return ErrValidation
		}
		for key, v := range values {
			valid := false
			switch key {
			case "enabled", "autoDraft":
				valid = values.boolean(key)
			case "hour":
				valid = values.integer(key, 0, 23)
			case "maxScores":
				valid = values.integer(key, 1, 30)
			case "maxDrafts":
				valid = values.integer(key, 0, 10)
			case "covers":
				valid = values.one(key, "any", "half", "two-thirds", "all")
			}
			if !valid {
				return ErrValidation
			}
			if key == "enabled" && v == true {
				anyEnabled := false
				for _, search := range w.items {
					if search["enabled"] == true {
						anyEnabled = true
						if !validSearch(search["query"].(command), true) {
							return ErrValidation
						}
					}
				}
				if !anyEnabled {
					return ErrValidation
				}
			}
			if err := w.setting("agent"+strings.ToUpper(key[:1])+key[1:], fmt.Sprint(v)); err != nil {
				return err
			}
		}
		return nil
	case "SAVE":
		fields := []string{"name", "query", "enabled", "profileId"}
		if _, ok := c["id"]; ok {
			if id == "" || item == nil {
				return ErrConflict
			}
			fields = append(fields, "id")
		}
		all := item["allProfiles"] == true
		if _, ok := c["allProfiles"]; ok {
			if !c.boolean("allProfiles") {
				return ErrValidation
			}
			all = c["allProfiles"] == true
			fields = append(fields, "allProfiles")
		}
		name := documentTrim(c.str("name"))
		if !c.exact(fields...) || name == "" || !validBasicText(name, 100) || !c.boolean("enabled") {
			return ErrValidation
		}
		if c["profileId"] != nil && findRow(w.view["profiles"].([]workspaceRow), c.str("profileId")) == nil {
			return ErrConflict
		}
		q, _ := c["query"].(map[string]any)
		if !validSearch(q, c["enabled"] == true) {
			return ErrValidation
		}
		raw, err := json.Marshal(q)
		if err != nil {
			return err
		}
		if id != "" {
			return w.one(`UPDATE "AgentSearch" SET name=?,query=`+w.jsonPlaceholder()+`,enabled=?,"profileId"=?,"allProfiles"=?,"updatedAt"=? WHERE id=?`, name, string(raw), c["enabled"], c["profileId"], all, w.stamp, id)
		}
		if len(w.items) >= 3 {
			return ErrConflict
		}
		id, err = randomid.New("search_")
		if err != nil {
			return err
		}
		return w.one(`INSERT INTO "AgentSearch" (id,name,query,enabled,"profileId","allProfiles",sort,"createdAt","updatedAt") VALUES (?,?,`+w.jsonPlaceholder()+`,?,?,?,(SELECT COALESCE(MAX(sort),-1)+1 FROM "AgentSearch"),?,?)`, id, name, string(raw), c["enabled"], c["profileId"], all, w.stamp, w.stamp)
	case "ENABLE":
		if !c.exact("id", "enabled") || !c.boolean("enabled") {
			return ErrValidation
		}
		if item == nil {
			return ErrConflict
		}
		if c["enabled"] == true && !validSearch(item["query"].(command), true) {
			return ErrValidation
		}
		return w.one(`UPDATE "AgentSearch" SET enabled=?,"updatedAt"=? WHERE id=?`, c["enabled"], w.stamp, id)
	case "DELETE":
		if !c.exact("id", "confirm") || c["confirm"] != true {
			return ErrValidation
		}
		if item == nil {
			return ErrConflict
		}
		return w.one(`DELETE FROM "AgentSearch" WHERE id=?`, id)
	case "MOVE":
		if !c.exact("id", "direction") || !c.one("direction", "up", "down") {
			return ErrValidation
		}
		if item == nil {
			return ErrConflict
		}
		for i, row := range w.items {
			if row["id"] != id {
				continue
			}
			target := i + 1
			if c["direction"] == "up" {
				target = i - 1
			}
			if target < 0 || target >= len(w.items) {
				return nil
			}
			w.items[i], w.items[target] = w.items[target], w.items[i]
			break
		}
		for i, row := range w.items {
			if err := w.one(`UPDATE "AgentSearch" SET sort=?,"updatedAt"=? WHERE id=?`, i, w.stamp, row["id"]); err != nil {
				return err
			}
		}
		return nil
	}
	return ErrValidation
}
