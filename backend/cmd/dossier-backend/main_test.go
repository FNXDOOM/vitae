package main

import (
	"crypto/tls"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestStartupCertificateDates(t *testing.T) {
	fixture := httptest.NewTLSServer(nil)
	defer fixture.Close()
	leaf := fixture.Certificate()
	cert := fixture.TLS.Certificates[0]
	if err := checkCertificateDates(cert, leaf.NotBefore.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	for _, now := range []time.Time{leaf.NotBefore.Add(-time.Second), leaf.NotAfter.Add(time.Second)} {
		if checkCertificateDates(cert, now) == nil {
			t.Fatal("inactive TLS certificate allowed startup")
		}
	}
	for _, chain := range [][][]byte{nil, {cert.Certificate[0], {1, 2}}} {
		if checkCertificateDates(tls.Certificate{Certificate: chain}, leaf.NotBefore) == nil {
			t.Fatal("malformed TLS chain allowed startup")
		}
	}
}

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
