package domain

import (
	"fmt"
	"time"
)

// PairingStatus is the server-side state of a short-lived device pairing.
type PairingStatus int

const (
	PairingUnknown PairingStatus = iota
	PairingPending
	PairingApproved
	PairingConsumed
)

var pairingNames = [...]string{"UNKNOWN", "PENDING", "APPROVED", "CONSUMED"}

func (s PairingStatus) String() string {
	if s <= PairingUnknown || int(s) >= len(pairingNames) {
		return pairingNames[0]
	}
	return pairingNames[s]
}

func ParsePairingStatus(value string) (PairingStatus, error) {
	for index := 1; index < len(pairingNames); index++ {
		if value == pairingNames[index] {
			return PairingStatus(index), nil
		}
	}
	return PairingUnknown, fmt.Errorf("unknown pairing status %q", value)
}

// Pairing contains hashes only; raw codes and secrets never reach the store.
type Pairing struct {
	ID         string
	CodeHash   string
	SecretHash string
	DeviceName string
	Status     PairingStatus
	ExpiresAt  time.Time
	CreatedAt  time.Time
	ApprovedAt *time.Time
	ConsumedAt *time.Time
}

// PersonalToken is the existing Vitae credential reused by a paired device.
type PersonalToken struct {
	ID                  string
	Name                string
	Hash                string
	ReadOnly            bool
	PasswordFingerprint string
	ExpiresAt           time.Time
	LastUsedAt          *time.Time
	CreatedAt           time.Time
}

// Identity is the authenticated device making a request.
type Identity struct {
	ID        string
	Name      string
	ReadOnly  bool
	ExpiresAt *time.Time
}
