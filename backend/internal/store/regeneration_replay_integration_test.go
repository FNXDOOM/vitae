//go:build integration

package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestUnitRegenerationReplayOperation(t *testing.T) {
	t.Parallel()
	environment := storetest.New(t)
	key := domain.UnitRegenerationRequestKey("token-1", "0123456789abcdef")
	const operation = "regenerate-unit:0123456789abcdef"
	environment.Exec(`INSERT INTO "MobileRequest" (
		"key", "tokenId", "operation", "resourceId", "createdAt"
	) VALUES (?, ?, ?, ?, ?)`,
		key,
		"token-1",
		operation,
		"job-1",
		environment.Now.UTC().Format(time.RFC3339Nano),
	)
	got, err := environment.Store.UnitRegenerationReplayOperation(t.Context(), key, "token-1")
	if err != nil {
		t.Fatal(err)
	}
	if got != operation {
		t.Fatalf("operation = %q, want %q", got, operation)
	}
	for _, test := range []struct {
		name    string
		key     string
		tokenID string
	}{
		{name: "missing key", key: "missing", tokenID: "token-1"},
		{name: "cross token", key: key, tokenID: "token-2"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := environment.Store.UnitRegenerationReplayOperation(t.Context(), test.key, test.tokenID)
			if !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("error = %v, want ErrNotFound", err)
			}
		})
	}
}
