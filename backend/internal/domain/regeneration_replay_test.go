package domain_test

import (
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestUnitRegenerationRequestKeyKnownAnswer(t *testing.T) {
	t.Parallel()
	const want = "7ef0fac2e3814db5a1ec33a8c59346562182aae451839c8c7ebb20e36baa30f1"
	got := domain.UnitRegenerationRequestKey("token-1", "0123456789abcdef")
	if got != want {
		t.Fatalf("UnitRegenerationRequestKey() = %q, want independently computed %q", got, want)
	}
}
