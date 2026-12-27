//go:build integration

package api

import "encoding/json"

func profileTranslationFixtureJSON(value any) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}
