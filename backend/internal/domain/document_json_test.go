package domain_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestParseDocumentUnits(t *testing.T) {
	t.Parallel()
	units := domain.ParseDocumentUnits([]byte(`[{"id":"summary","label":"Summary","text":"Hello","unverified":[],"serves":[{"line":"Hello","requirements":[]}]}]`))
	if len(units) != 1 || units[0].Unverified == nil || units[0].Serves == nil {
		t.Fatalf("units = %+v", units)
	}
	if len(*units[0].Unverified) != 0 || len(*units[0].Serves) != 1 || len((*units[0].Serves)[0].Requirements) != 0 {
		t.Errorf("optional arrays = %+v", units[0])
	}
	raw, err := json.Marshal(units)
	if err != nil {
		t.Fatal(err)
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	want := []any{map[string]any{
		"id": "summary", "label": "Summary", "text": "Hello", "unverified": []any{},
		"serves": []any{map[string]any{"line": "Hello", "requirements": []any{}}},
	}}
	if !reflect.DeepEqual(decoded, want) {
		t.Errorf("unit JSON = %s", raw)
	}
	if empty := domain.ParseDocumentUnits([]byte(`[]`)); empty == nil || len(empty) != 0 {
		t.Errorf("valid empty units = %#v", empty)
	}
}

func TestParseDocumentUnitsRejectsInvalidContent(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		raw  string
	}{
		{name: "null", raw: `null`},
		{name: "object", raw: `{}`},
		{name: "duplicate ids", raw: `[{"id":"same","label":"A","text":"A"},{"id":"same","label":"B","text":"B"}]`},
		{name: "missing label", raw: `[{"id":"unit","text":"Text"}]`},
		{name: "null text", raw: `[{"id":"unit","label":"Unit","text":null}]`},
		{name: "null unverified", raw: `[{"id":"unit","label":"Unit","text":"Text","unverified":null}]`},
		{name: "missing requirements", raw: `[{"id":"unit","label":"Unit","text":"Text","serves":[{"line":"Text"}]}]`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if units := domain.ParseDocumentUnits([]byte(test.raw)); units != nil {
				t.Errorf("units = %+v", units)
			}
		})
	}
}

func TestParseTrimmedEntries(t *testing.T) {
	t.Parallel()
	entries := domain.ParseTrimmedEntries([]byte(`[
		{"kind":"unit","unit":{"id":"summary","label":"Summary","text":"Hello"},"index":0,"byHand":true,"lessRelevant":true},
		{"kind":"bullets","unitId":"experience:1","label":"Role","lines":["Led a team"]}
	]`))
	if len(entries) != 2 || entries[0].Unit == nil || entries[0].Index == nil || *entries[0].Index != 0 || entries[0].ByHand == nil || entries[0].LessRelevant == nil || entries[1].Lines == nil {
		t.Fatalf("trimmed entries = %+v", entries)
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	want := []any{
		map[string]any{
			"kind": "unit", "unit": map[string]any{"id": "summary", "label": "Summary", "text": "Hello"},
			"index": float64(0), "byHand": true, "lessRelevant": true,
		},
		map[string]any{"kind": "bullets", "unitId": "experience:1", "label": "Role", "lines": []any{"Led a team"}},
	}
	if !reflect.DeepEqual(decoded, want) {
		t.Errorf("trimmed JSON = %s", raw)
	}
	for _, raw := range []string{`null`, `[]`, `{}`} {
		if entries := domain.ParseTrimmedEntries([]byte(raw)); entries != nil {
			t.Errorf("ParseTrimmedEntries(%s) = %+v", raw, entries)
		}
	}
}

func TestParseTrimmedEntriesValidation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		raw  string
	}{
		{name: "unknown kind", raw: `[{"kind":"other"}]`},
		{name: "fractional index", raw: `[{"kind":"unit","unit":{"id":"u","label":"U","text":"T"},"index":1.5}]`},
		{name: "negative index", raw: `[{"kind":"unit","unit":{"id":"u","label":"U","text":"T"},"index":-1}]`},
		{name: "false byHand", raw: `[{"kind":"unit","unit":{"id":"u","label":"U","text":"T"},"index":0,"byHand":false}]`},
		{name: "empty bullets", raw: `[{"kind":"bullets","unitId":"u","label":"U","lines":[]}]`},
		{name: "null lines", raw: `[{"kind":"bullets","unitId":"u","label":"U","lines":null}]`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if entries := domain.ParseTrimmedEntries([]byte(test.raw)); entries != nil {
				t.Errorf("entries = %+v", entries)
			}
		})
	}
	entries := domain.ParseTrimmedEntries([]byte(`[{"kind":"unit","unit":{"id":"u","label":"U","text":"T"},"index":1.0}]`))
	if len(entries) != 1 || entries[0].Index == nil || *entries[0].Index != 1 {
		t.Errorf("integral floating index = %+v", entries)
	}
}
