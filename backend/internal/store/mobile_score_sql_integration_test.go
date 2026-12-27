//go:build integration

package store_test

import (
	"os"
	"strings"
)

func scoreBinder(query string) string {
	if os.Getenv("DOSSIER_TEST_POSTGRES_URL") != "" {
		return strings.Replace(query, "?", "$1", 1)
	}
	return query
}
