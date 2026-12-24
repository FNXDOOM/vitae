package domain

import (
	"crypto/sha256"
	"encoding/hex"
)

// UnitRegenerationRequestKey derives the durable MobileRequest key used by the
// existing Next command. The operation name is fixed because the Go adapter
// never sends the optional operationName override.
func UnitRegenerationRequestKey(tokenID, idempotencyKey string) string {
	value := tokenID + "\n" + UnitRegenerationJobType + "\n" + idempotencyKey
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}
