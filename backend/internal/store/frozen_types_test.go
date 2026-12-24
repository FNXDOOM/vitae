package store

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestExtractedAsksForReferencesRequiresValidSchema(t *testing.T) {
	t.Parallel()
	valid := map[string]any{
		"title": nil, "company": "Acme", "role": "Designer", "location": nil,
		"mode": nil, "salary": nil, "deadline": nil, "requirements": []any{},
		"asksForReferences": true, "language": "English",
	}
	column := func(value any) jsonColumn {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return jsonColumn{Raw: raw, Valid: true}
	}
	if !extractedAsksForReferences(column(valid)) {
		t.Fatal("valid extracted posting did not ask for references")
	}
	missing := map[string]any{}
	for key, value := range valid {
		missing[key] = value
	}
	delete(missing, "requirements")
	if extractedAsksForReferences(column(missing)) {
		t.Error("incomplete extracted posting was accepted")
	}
	invalidRequirement := map[string]any{}
	for key, value := range valid {
		invalidRequirement[key] = value
	}
	invalidRequirement["requirements"] = []any{map[string]any{"text": "Go", "kind": "skill"}}
	if extractedAsksForReferences(column(invalidRequirement)) {
		t.Error("incomplete requirement was accepted")
	}
	notAsked := map[string]any{}
	for key, value := range valid {
		notAsked[key] = value
	}
	notAsked["asksForReferences"] = false
	if extractedAsksForReferences(column(notAsked)) {
		t.Error("posting that did not ask for references returned true")
	}
}

func TestSnapshotLinkLabelIgnoresCase(t *testing.T) {
	t.Parallel()
	if got := snapshotLinkLabel("HTTPS://WWW.GITHUB.COM/ada"); got != "GitHub" {
		t.Errorf("snapshotLinkLabel() = %q", got)
	}
}

func TestSnapshotEntryJSONIncludesDateSpan(t *testing.T) {
	t.Parallel()
	year := 2024.0
	raw, err := json.Marshal(snapshotExperience{
		ID: "entry",
		snapshotDateSpan: snapshotDateSpan{
			StartYear: &year,
			Current:   true,
		},
		SkillIDs: []string{},
		Sort:     99,
	})
	if err != nil {
		t.Fatal(err)
	}
	var object map[string]any
	if err := json.Unmarshal(raw, &object); err != nil {
		t.Fatal(err)
	}
	if object["startYear"] != float64(2024) || object["current"] != true {
		t.Errorf("date span JSON = %s", raw)
	}
	if _, exists := object["Sort"]; exists {
		t.Errorf("internal sort leaked into JSON: %s", raw)
	}
}

func TestReadExistingSnapshotAppliesCopyDefaults(t *testing.T) {
	t.Parallel()
	raw := []byte("{\"profile\":{\"basics\":{\"name\":\"Ada\",\"website\":\"https://example.com\"},\"certifications\":[{\"id\":\"cert\"}],\"customSections\":[{\"id\":\"section\",\"format\":\"LINES\",\"items\":[{\"id\":\"item\"}]}]}}")
	profile, edited, added, ok := readExistingSnapshot(jsonColumn{Raw: raw, Valid: true})
	if !ok {
		t.Fatal("valid older copy was rejected")
	}
	if len(edited) != 0 || len(added) != 0 || profile.Skills == nil || profile.Experience == nil {
		t.Errorf("copy defaults = edited %v, added %v, profile %+v", edited, added, profile)
	}
	if len(profile.Basics.Links) != 1 || profile.Basics.Links[0].Label != "Website" {
		t.Errorf("legacy links = %+v", profile.Basics.Links)
	}
	if len(profile.Certifications) != 1 || !profile.Certifications[0].OnResumes {
		t.Errorf("certification defaults = %+v", profile.Certifications)
	}
	if len(profile.CustomSections) != 1 || profile.CustomSections[0].CountsAs != "EXTRA_ACTIVITIES" || len(profile.CustomSections[0].Items) != 1 || !profile.CustomSections[0].Items[0].OnResumes {
		t.Errorf("custom section defaults = %+v", profile.CustomSections)
	}
}

func TestReadExistingSnapshotValidatesWholeCopy(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		change func(root, profile map[string]any)
		want   bool
	}{
		{name: "valid minimal copy", want: true},
		{name: "unknown root field is ignored", change: func(root, profile map[string]any) { root["future"] = true }, want: true},
		{name: "invalid paper rejects copy", change: func(root, profile map[string]any) { root["paper"] = "BAD" }, want: false},
		{name: "null themes reject copy", change: func(root, profile map[string]any) { root["themes"] = nil }, want: false},
		{name: "missing theme keys are caught", change: func(root, profile map[string]any) { root["themes"] = map[string]any{"RESUME": nil} }, want: true},
		{name: "invalid theme values fall back individually", change: func(root, profile map[string]any) {
			root["themes"] = map[string]any{"RESUME": "old", "COVER_LETTER": 42}
		}, want: true},
		{name: "null basics reject copy", change: func(root, profile map[string]any) { profile["basics"] = nil }, want: false},
		{name: "null skills reject copy", change: func(root, profile map[string]any) { profile["skills"] = nil }, want: false},
		{name: "null skill text rejects copy", change: func(root, profile map[string]any) { profile["skills"].([]any)[0].(map[string]any)["name"] = nil }, want: false},
		{name: "missing language level rejects copy", change: func(root, profile map[string]any) { delete(profile["languages"].([]any)[0].(map[string]any), "level") }, want: false},
		{name: "missing custom format rejects copy", change: func(root, profile map[string]any) {
			delete(profile["customSections"].([]any)[0].(map[string]any), "format")
		}, want: false},
		{name: "invalid countsAs is caught", change: func(root, profile map[string]any) {
			profile["customSections"].([]any)[0].(map[string]any)["countsAs"] = "BAD"
		}, want: true},
		{name: "numeric countsAs is caught", change: func(root, profile map[string]any) {
			profile["customSections"].([]any)[0].(map[string]any)["countsAs"] = 42
		}, want: true},
		{name: "object countsAs is caught", change: func(root, profile map[string]any) {
			profile["customSections"].([]any)[0].(map[string]any)["countsAs"] = map[string]any{"bad": true}
		}, want: true},
		{name: "fractional year is a number", change: func(root, profile map[string]any) {
			profile["experience"].([]any)[0].(map[string]any)["startYear"] = 2024.5
		}, want: true},
		{name: "null marks reject copy", change: func(root, profile map[string]any) { root["edited"] = nil }, want: false},
		{name: "mark limit uses Unicode code points", change: func(root, profile map[string]any) { root["edited"] = []any{strings.Repeat("😀", 201)} }, want: false},
		{name: "mark at code point limit is valid", change: func(root, profile map[string]any) { root["edited"] = []any{strings.Repeat("😀", 200)} }, want: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			root, profile := validSnapshotCopyFixture()
			if test.change != nil {
				test.change(root, profile)
			}
			raw, err := json.Marshal(root)
			if err != nil {
				t.Fatal(err)
			}
			_, _, _, ok := readExistingSnapshot(jsonColumn{Raw: raw, Valid: true})
			if ok != test.want {
				t.Errorf("readExistingSnapshot() ok = %v, want %v; JSON %s", ok, test.want, raw)
			}
		})
	}
}

func TestReadExistingSnapshotNormalizesCaughtFieldsAndNumbers(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name  string
		value any
	}{
		{name: "string countsAs", value: "BAD"},
		{name: "numeric countsAs", value: 42},
		{name: "object countsAs", value: map[string]any{"bad": true}},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, profile := validSnapshotCopyFixture()
			profile["customSections"].([]any)[0].(map[string]any)["countsAs"] = test.value
			raw, err := json.Marshal(root)
			if err != nil {
				t.Fatal(err)
			}
			copied, edited, _, ok := readExistingSnapshot(jsonColumn{Raw: raw, Valid: true})
			if !ok || len(copied.CustomSections) != 1 || copied.CustomSections[0].CountsAs != "EXTRA_ACTIVITIES" || len(edited) != 1 {
				t.Errorf("normalized copy = %+v, edited %v, ok %v", copied, edited, ok)
			}
		})
	}
	for _, test := range []struct {
		name    string
		value   any
		literal string
		want    float64
	}{
		{name: "fractional", value: 2024.5, want: 2024.5},
		{name: "integral floating literal", value: 2024, literal: `"startYear":2024.0`, want: 2024},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, profile := validSnapshotCopyFixture()
			profile["experience"].([]any)[0].(map[string]any)["startYear"] = test.value
			raw, err := json.Marshal(root)
			if err != nil {
				t.Fatal(err)
			}
			if test.literal != "" {
				raw = []byte(strings.Replace(string(raw), `"startYear":2024`, test.literal, 1))
			}
			copied, _, _, ok := readExistingSnapshot(jsonColumn{Raw: raw, Valid: true})
			if !ok {
				t.Fatalf("numeric copy was rejected: %s", raw)
			}
			encoded, err := json.Marshal(copied)
			if err != nil {
				t.Fatal(err)
			}
			var decoded struct {
				Experience []struct {
					StartYear float64 `json:"startYear"`
				} `json:"experience"`
			}
			if err := json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatal(err)
			}
			if len(decoded.Experience) != 1 || decoded.Experience[0].StartYear != test.want {
				t.Errorf("startYear JSON = %s", encoded)
			}
		})
	}
}

func TestParseSnapshotSectionLayoutValidatesSchema(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		raw  string
		want bool
	}{
		{name: "absent off defaults", raw: `{"order":["summary"]}`, want: true},
		{name: "null off rejects", raw: `{"order":["summary"],"off":null}`, want: false},
		{name: "address links", raw: `{"order":[],"links":"ADDRESS"}`, want: true},
		{name: "empty links rejects", raw: `{"order":[],"links":""}`, want: false},
		{name: "null titles rejects", raw: `{"order":[],"titles":null}`, want: false},
		{name: "null skillsOf rejects", raw: `{"order":[],"skillsOf":null}`, want: false},
		{name: "null withReferences rejects", raw: `{"order":[],"withReferences":null}`, want: false},
		{name: "overlong order rejects", raw: `{"order":[` + strings.Repeat(`"x",`, 200) + `"x"]}`, want: false},
		{name: "overlong section key rejects", raw: `{"order":["` + strings.Repeat("x", 101) + `"]}`, want: false},
		{name: "overlong title key rejects", raw: `{"order":[],"titles":{"` + strings.Repeat("x", 101) + `":"Title"}}`, want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			layout, err := parseSnapshotSectionLayout([]byte(test.raw))
			if (err == nil) != test.want {
				t.Fatalf("parseSnapshotSectionLayout() error = %v, want valid %v", err, test.want)
			}
			if err == nil && test.name == "absent off defaults" && layout.Off == nil {
				t.Error("absent off did not default to an empty array")
			}
		})
	}
}

func TestParseSnapshotSectionLayoutPreservesEmptyMaps(t *testing.T) {
	t.Parallel()
	layout, err := parseSnapshotSectionLayout([]byte(`{"order":[],"titles":{},"skillsOf":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(layout)
	if err != nil {
		t.Fatal(err)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"titles", "skillsOf"} {
		value, ok := object[key]
		if !ok || string(value) != "{}" {
			t.Errorf("empty %s was not preserved: %s", key, raw)
		}
	}
}

func TestSnapshotTruncateUsesUTF16CodeUnits(t *testing.T) {
	t.Parallel()
	value := strings.Repeat("😀", 20) + "abcdefghij"
	want := strings.Repeat("😀", 20)
	got, _ := snapshotTruncateJSONUnits(utf16.Encode([]rune(value)), 40)
	if got != want {
		t.Errorf("snapshotTruncateJSONUnits() = %q, want %q", got, want)
	}
}

func TestSnapshotLinkJSONPreservesSplitSurrogate(t *testing.T) {
	t.Parallel()
	input, err := json.Marshal(map[string]any{
		"links": []any{map[string]any{
			"label": "a" + strings.Repeat("😀", 20),
			"url":   "https://example.com",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var basics snapshotBasics
	if err := json.Unmarshal(input, &basics); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(basics.Links[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `\ud83d"`) {
		t.Errorf("split surrogate was replaced instead of preserved: %s", raw)
	}
}

func TestSnapshotLinkJSONRoundTripPreservesExistingLoneSurrogates(t *testing.T) {
	t.Parallel()
	const links = `[{"label":"a\ud83d","url":"https://example.com/\ude00"}]`
	t.Run("existing copy", func(t *testing.T) {
		raw := []byte(`{"profile":{"basics":{"links":` + links + `}},"edited":[],"added":[]}`)
		profile, _, _, ok := readExistingSnapshot(jsonColumn{Raw: raw, Valid: true})
		if !ok {
			t.Fatal("copy with lone surrogates was rejected")
		}
		encoded, err := json.Marshal(profile.Basics.Links[0])
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(encoded), `\ud83d`) || !strings.Contains(string(encoded), `\ude00`) {
			t.Errorf("existing surrogates changed during round trip: %s", encoded)
		}
	})
	t.Run("live profile fields", func(t *testing.T) {
		basics := snapshotBasicsFromFields(map[string]string{"links": links}, "", "")
		encoded, err := json.Marshal(basics.Links[0])
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(encoded), `\ud83d`) || !strings.Contains(string(encoded), `\ude00`) {
			t.Errorf("live-field surrogates changed during round trip: %s", encoded)
		}
	})
}

func validSnapshotCopyFixture() (map[string]any, map[string]any) {
	profile := map[string]any{
		"basics":         map[string]any{"name": "Ada", "website": "https://example.com", "showAge": true},
		"skills":         []any{map[string]any{"id": "skill", "name": "Go", "group": "Languages"}},
		"languages":      []any{map[string]any{"id": "language", "name": "English", "level": "C1"}},
		"experience":     []any{map[string]any{"id": "entry", "startYear": 2024}},
		"projects":       []any{map[string]any{"id": "project", "startMonth": 2}},
		"education":      []any{map[string]any{"id": "education", "current": true}},
		"certifications": []any{map[string]any{"id": "certification", "year": 2024}},
		"publications":   []any{map[string]any{"id": "publication"}},
		"references":     []any{map[string]any{"id": "reference"}},
		"customSections": []any{map[string]any{"id": "section", "format": "LINES", "items": []any{map[string]any{"id": "item"}}}},
		"facts":          []any{map[string]any{"id": "fact"}},
	}
	root := map[string]any{
		"profile": profile,
		"edited":  []any{"header"},
		"added":   []any{},
	}
	return root, profile
}
