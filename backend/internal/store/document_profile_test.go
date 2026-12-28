package store

import (
	"encoding/json"
	"testing"
)

func TestTailoringPreferenceNumber(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		want        int
	}{
		{"legacy all", `"0"`, 0},
		{"legacy bounded", `"20"`, 20},
		{"numeric", `4`, 4},
		{"negative", `"-1"`, 3},
		{"too large", `"21"`, 3},
		{"fraction", `"2.5"`, 3},
		{"null", `null`, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := preferenceNumber(map[string]json.RawMessage{"projectsOnResume": json.RawMessage(tc.value)}, "projectsOnResume", 3)
			if got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
}
