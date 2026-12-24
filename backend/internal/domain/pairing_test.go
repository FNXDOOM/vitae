package domain_test

import (
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestParsePairingStatus(t *testing.T) {
	t.Parallel()
	if got, err := domain.ParsePairingStatus("APPROVED"); err != nil || got != domain.PairingApproved {
		t.Errorf("ParsePairingStatus(APPROVED) = %v, %v", got, err)
	}
	if _, err := domain.ParsePairingStatus("BOGUS"); err == nil {
		t.Error("ParsePairingStatus(BOGUS) accepted an invalid status")
	}
}
