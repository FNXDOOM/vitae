//go:build integration

package storetest

import "time"

// JobFixture is the small Job surface needed by regeneration store and API
// tests. Input is raw JSON so malformed and legacy rows can be represented.
type JobFixture struct {
	ID            string
	Type          string
	Key           string
	ApplicationID string
	Status        string
	Input         string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// MobileRequestFixture is the durable binding between a token and a job.
type MobileRequestFixture struct {
	Key        string
	TokenID    string
	Operation  string
	ResourceID string
	CreatedAt  time.Time
}

// CreateMobileRequestTable adds the test-only table omitted by Prisma's base
// migrations. It is intentionally independent of the Go migration helper.
func (e *Env) CreateMobileRequestTable() {
	e.T.Helper()
	timestampType := "DATETIME"
	if e.postgres {
		timestampType = "TIMESTAMP(3)"
	}
	e.Exec(`CREATE TABLE IF NOT EXISTS "MobileRequest" (
		"key" TEXT PRIMARY KEY,
		"tokenId" TEXT NOT NULL,
		"operation" TEXT NOT NULL,
		"resourceId" TEXT NOT NULL,
		"createdAt" ` + timestampType + ` NOT NULL
	)`)
}

// SeedJob inserts one Job row, defaulting only its status and timestamps.
func (e *Env) SeedJob(fixture JobFixture) {
	e.T.Helper()
	status := fixture.Status
	if status == "" {
		status = "QUEUED"
	}
	createdAt := fixture.CreatedAt
	if createdAt.IsZero() {
		createdAt = e.Now
	}
	updatedAt := fixture.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = createdAt
	}
	e.Exec(`INSERT INTO "Job" (
		"id", "type", "key", "applicationId", "status", "input", "createdAt", "updatedAt"
	) VALUES (?, ?, ?, ?, ?, `+e.JSONPlaceholder()+`, ?, ?)`,
		fixture.ID,
		fixture.Type,
		fixture.Key,
		fixture.ApplicationID,
		status,
		fixture.Input,
		prismaTime(createdAt),
		prismaTime(updatedAt),
	)
}

// SeedMobileRequest creates the compatible table if needed and inserts one
// binding. Keys must be unique within the isolated test database.
func (e *Env) SeedMobileRequest(fixture MobileRequestFixture) {
	e.T.Helper()
	e.CreateMobileRequestTable()
	createdAt := fixture.CreatedAt
	if createdAt.IsZero() {
		createdAt = e.Now
	}
	e.Exec(`INSERT INTO "MobileRequest" (
		"key", "tokenId", "operation", "resourceId", "createdAt"
	) VALUES (?, ?, ?, ?, ?)`,
		fixture.Key,
		fixture.TokenID,
		fixture.Operation,
		fixture.ResourceID,
		prismaTime(createdAt),
	)
}
