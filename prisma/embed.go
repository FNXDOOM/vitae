// Package schema supplies the reviewed SQL history to the Go binary at build time.
package schema

import "embed"

//go:embed migrations/*/migration.sql sqlite/migrations/*/migration.sql
var Files embed.FS
