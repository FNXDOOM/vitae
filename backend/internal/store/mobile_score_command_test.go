package store

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestScoreOperationMatchesLegacyCanonicalCommand(t *testing.T) {
	command := MobileScoreCommand{TokenID: "mobile-score-token", ProfileID: "profile-1", PositionID: "score-post", Revision: "2026-01-02T12:00:00+02:00", RequestKey: "mobile-score-request-key"}
	operation, err := scoreOperation(command)
	if err != nil {
		t.Fatal(err)
	}
	payload := `{"positionId":"score-post","profileId":"profile-1","operation":"score","revision":"2026-01-02T10:00:00Z","idempotencyKey":"mobile-score-request-key"}`
	digest := sha256.Sum256([]byte(payload))
	if operation != "position-score:"+hex.EncodeToString(digest[:]) {
		t.Fatalf("operation = %q", operation)
	}
	key, err := scoreRequestKey(command.TokenID, command.RequestKey)
	if err != nil {
		t.Fatal(err)
	}
	payload = `["score-request","mobile-score-token","mobile-score-request-key"]`
	digest = sha256.Sum256([]byte(payload))
	if key != hex.EncodeToString(digest[:]) {
		t.Fatalf("request key = %q", key)
	}
}
