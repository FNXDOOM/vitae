package store

import (
	"strings"
	"testing"
)

func TestProjectMatchBounds(t *testing.T) {
	const item = `{"requirement":"Design","result":"covered","skill":null,"note":null,"experienceIds":[]}`
	list := func(n int) string {
		return `{"items":[` + strings.Repeat(item+",", n-1) + item + `]}`
	}
	if len(projectMatch(list(100))) != 100 {
		t.Fatal("valid match at limit missing")
	}
	if len(projectMatch(strings.Replace(list(1), "Design", strings.Repeat("📚", 1000), 1))) != 1 {
		t.Fatal("valid 2000 UTF-16 unit requirement missing")
	}
	for name, raw := range map[string]string{
		"too many":             list(101),
		"oversize requirement": strings.Replace(list(2), "Design", strings.Repeat("📚", 1001), 1),
		"unknown result":       strings.Replace(list(2), "covered", "unknown", 1),
		"invalid references":   strings.Replace(list(2), "[]", "[null]", 1),
		"invalid importance":   strings.Replace(list(2), `"skill":null`, `"skill":null,"mustHave":null`, 1),
		"truncated":            strings.TrimSuffix(list(2), "}"),
	} {
		if len(projectMatch(raw)) != 0 {
			t.Errorf("%s: displayed a partial score", name)
		}
	}
}
