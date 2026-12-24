package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestSafeErrorMessageRedactsSecrets(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://user:password@example.test/db")
	t.Setenv("DOSSIER_SECRET", "a-very-secret-value")
	t.Setenv("DOSSIER_PASSWORD", "a-password-hash")
	err := fmt.Errorf("failed postgres://user:password@example.test/db a-very-secret-value a-password-hash")
	message := safeErrorMessage(err)
	for _, secret := range []string{"postgres://user:password@example.test/db", "a-very-secret-value", "a-password-hash"} {
		if strings.Contains(message, secret) {
			t.Errorf("safeErrorMessage() leaked %q: %s", secret, message)
		}
	}
	if !strings.Contains(message, "[redacted]") {
		t.Errorf("safeErrorMessage() = %q", message)
	}
}
