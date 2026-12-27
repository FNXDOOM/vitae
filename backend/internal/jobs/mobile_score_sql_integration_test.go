//go:build integration

package jobs_test

import (
	"os"
	"strings"
)

func scoreSQLBinder(query string) string {
	if os.Getenv("DOSSIER_TEST_POSTGRES_URL") != "" {
		return strings.Replace(query, "?", "$1", 1)
	}
	return query
}
