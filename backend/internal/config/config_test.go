package config_test

import (
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/config"
)

func TestStandaloneRequiresSecureTransport(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "file:/test.db", "DOSSIER_SECRET": "test", "DOSSIER_PASSWORD": "test", "DOSSIER_GO_STANDALONE": "true"}
	parse := func() (config.Config, error) { return config.Parse(func(k string) string { return env[k] }) }
	if _, err := parse(); err == nil {
		t.Fatal("plaintext mode accepted")
	}
	env["DOSSIER_GO_TLS_CERT"] = "example.crt"
	if _, err := parse(); err == nil {
		t.Fatal("incomplete certificate pair accepted")
	}
	env["DOSSIER_GO_TLS_KEY"] = "example.key"
	if c, err := parse(); err != nil || !c.RequireTLS || !c.Standalone {
		t.Fatalf("direct TLS: %v", err)
	}
	delete(env, "DOSSIER_GO_TLS_CERT")
	delete(env, "DOSSIER_GO_TLS_KEY")
	env["DOSSIER_GO_TRUST_PROXY"] = "true"
	if c, err := parse(); err != nil || !c.RequireTLS {
		t.Fatalf("proxy TLS: %v", err)
	}
	env["DOSSIER_NEXT_INTERNAL_URL"] = "http://127.0.0.1:3000"
	if _, err := parse(); err == nil {
		t.Fatal("Next integration accepted in standalone mode")
	}
}

func TestStandaloneMailStatusConfig(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "file:/test.db", "DOSSIER_SECRET": "test", "DOSSIER_PASSWORD": "test", "DOSSIER_GO_TRUST_PROXY": "true", "DOSSIER_GO_GMAIL_STATUS": "true"}
	parse := func() error { _, err := config.Parse(func(k string) string { return env[k] }); return err }
	if parse() == nil {
		t.Fatal("standalone status setting allowed in bridge mode")
	}
	env["DOSSIER_GO_STANDALONE"] = "true"
	if parse() == nil {
		t.Fatal("status enabled without Gmail read")
	}
	env["DOSSIER_GO_GMAIL_READ"] = "true"
	if err := parse(); err != nil {
		t.Fatal(err)
	}
}

func TestStandaloneRegenerationStatusConfig(t *testing.T) {
	t.Parallel()
	env := map[string]string{"DATABASE_URL": "file:/test.db", "DOSSIER_SECRET": "test", "DOSSIER_PASSWORD": "test", "DOSSIER_GO_TRUST_PROXY": "true", "DOSSIER_GO_REGENERATION_STATUS": "true"}
	parse := func() (config.Config, error) { return config.Parse(func(k string) string { return env[k] }) }
	if _, err := parse(); err == nil {
		t.Fatal("rewrite status allowed in bridge mode")
	}
	delete(env, "DOSSIER_GO_REGENERATION_STATUS")
	env["DOSSIER_GO_DOCUMENT_AI_STATUS"] = "true"
	if _, err := parse(); err == nil {
		t.Fatal("document status allowed in bridge mode")
	}
	env["DOSSIER_GO_STANDALONE"] = "true"
	if cfg, err := parse(); err != nil || !cfg.DocumentAIStatus || cfg.GoDocumentAI || cfg.RegenerationStatus {
		t.Fatal("unexpected document configuration", err)
	}
	delete(env, "DOSSIER_GO_DOCUMENT_AI_STATUS")
	env["DOSSIER_GO_REGENERATION_STATUS"] = "true"
	if cfg, err := parse(); err != nil || !cfg.RegenerationStatus || cfg.GoRegenerationEnabled {
		t.Fatal("unexpected rewrite configuration", err)
	}
}

func TestStandalonePDFStylesConfig(t *testing.T) {
	t.Parallel()
	env := map[string]string{"DATABASE_URL": "file:/test.db", "DOSSIER_SECRET": "test", "DOSSIER_PASSWORD": "test", "DOSSIER_GO_TRUST_PROXY": "true", "DOSSIER_GO_PDF_STYLES": "true"}
	parse := func() (config.Config, error) { return config.Parse(func(k string) string { return env[k] }) }
	if _, err := parse(); err == nil {
		t.Fatal("standalone style setting allowed in bridge mode")
	}
	env["DOSSIER_GO_STANDALONE"] = "true"
	if cfg, err := parse(); err != nil || !cfg.PDFStyles || cfg.PDFRead {
		t.Fatal("unexpected style configuration", err)
	}
}

func TestStandalonePositionStatusConfig(t *testing.T) {
	t.Parallel()
	env := map[string]string{"DATABASE_URL": "file:/test.db", "DOSSIER_SECRET": "test", "DOSSIER_PASSWORD": "test", "DOSSIER_GO_TRUST_PROXY": "true", "DOSSIER_GO_POSITION_STATUS": "true"}
	parse := func() (config.Config, error) { return config.Parse(func(k string) string { return env[k] }) }
	if _, err := parse(); err == nil {
		t.Fatal("status setting allowed in bridge mode")
	}
	env["DOSSIER_GO_STANDALONE"] = "true"
	if _, err := parse(); err == nil {
		t.Fatal("status enabled without positions")
	}
	env["DOSSIER_GO_POSITIONS"] = "true"
	if cfg, err := parse(); err != nil || !cfg.PositionStatus || cfg.PositionSearch || cfg.PositionScore {
		t.Fatal("incorrect status configuration", err)
	}
}

func TestParseDefaults(t *testing.T) {
	t.Parallel()
	environment := map[string]string{
		"DATABASE_URL":     "file:/tmp/dossier-test.db",
		"DOSSIER_SECRET":   "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"DOSSIER_PASSWORD": "argon2id:m=19456,t=2,p=1:AAAAAAAAAAAAAAAAAAAAAA:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
	}
	configuration, err := config.Parse(func(key string) string { return environment[key] })
	if err != nil {
		t.Fatal(err)
	}
	if configuration.Addr != "127.0.0.1:8081" {
		t.Errorf("Addr = %q", configuration.Addr)
	}
	if configuration.Version != "0.8.0" {
		t.Errorf("Version = %q", configuration.Version)
	}
	if configuration.PairingTTL != 5*time.Minute {
		t.Errorf("PairingTTL = %s", configuration.PairingTTL)
	}
	if configuration.DeviceTokenTTL != 30*24*time.Hour {
		t.Errorf("DeviceTokenTTL = %s", configuration.DeviceTokenTTL)
	}
	if configuration.RequireTLS || configuration.TrustProxy {
		t.Error("secure transport defaults changed")
	}
	if configuration.GoRegenerationEnabled || configuration.GoDocumentWrites || configuration.NextInternalURL != "" {
		t.Error("public regeneration must be disabled by default")
	}
}

func TestRetentionOptIn(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "file:/test.db", "DOSSIER_SECRET": "test", "DOSSIER_PASSWORD": "test", "DOSSIER_GO_RETENTION": "true"}
	parse := func() (config.Config, error) { return config.Parse(func(k string) string { return env[k] }) }
	if _, err := parse(); err == nil {
		t.Fatal("bridge started retention")
	}
	env["DOSSIER_GO_STANDALONE"] = "true"
	env["DOSSIER_GO_TRUST_PROXY"] = "true"
	if c, err := parse(); err != nil || !c.Retention || c.RetentionDataDir != "" {
		t.Fatalf("database-only retention: %v", err)
	}
	env["DOSSIER_GO_RETENTION_DATA_DIR"] = "."
	if _, err := parse(); err == nil {
		t.Fatal("accepted relative data directory")
	}
	env["DOSSIER_GO_RETENTION_DATA_DIR"] = t.TempDir()
	if _, err := parse(); err != nil {
		t.Fatal(err)
	}
	delete(env, "DOSSIER_GO_RETENTION")
	if _, err := parse(); err == nil {
		t.Fatal("download cleanup without retention")
	}
	delete(env, "DOSSIER_GO_RETENTION_DATA_DIR")
	if c, err := parse(); err != nil || c.Retention {
		t.Fatal("cleanup enabled by default")
	}
}

func TestAgentDecisionOptIn(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "file:/test.db", "DOSSIER_SECRET": "test", "DOSSIER_PASSWORD": "test", "DOSSIER_GO_TRUST_PROXY": "true", "DOSSIER_GO_AGENT_DECISIONS": "true"}
	parse := func() (config.Config, error) { return config.Parse(func(k string) string { return env[k] }) }
	for _, name := range []string{"DOSSIER_GO_AGENT_REVIEW", "DOSSIER_GO_AGENT_DOCUMENTS", "DOSSIER_GO_STANDALONE"} {
		if _, err := parse(); err == nil {
			t.Fatalf("accepted decisions without %s", name)
		}
		env[name] = "true"
	}
	if c, err := parse(); err != nil || !c.AgentDecisions {
		t.Fatalf("opt-in failed: %v", err)
	}
}

func TestParseRegenerationConfiguration(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		enabled     string
		internalURL string
		wantURL     string
		wantEnabled bool
		wantError   bool
	}{
		{name: "disabled without URL", wantEnabled: false},
		{name: "enabled without URL remains unconfigured", enabled: "true", wantEnabled: true},
		{
			name:        "HTTPS remote root",
			enabled:     "true",
			internalURL: "https://next.example.com/",
			wantURL:     "https://next.example.com/",
			wantEnabled: true,
		},
		{
			name:        "HTTP localhost",
			internalURL: "http://localhost:3000",
			wantURL:     "http://localhost:3000",
		},
		{
			name:        "HTTP IPv4 loopback",
			internalURL: "http://127.0.0.1:3000/",
			wantURL:     "http://127.0.0.1:3000/",
		},
		{
			name:        "HTTP IPv6 loopback",
			internalURL: "http://[::1]:3000",
			wantURL:     "http://[::1]:3000",
		},
		{
			name:        "HTTP localhost case insensitive",
			internalURL: "http://LOCALHOST:3000",
			wantURL:     "http://LOCALHOST:3000",
		},
		{
			name:        "scheme case is normalized",
			internalURL: "HTTPS://NEXT.EXAMPLE.COM",
			wantURL:     "https://NEXT.EXAMPLE.COM",
		},
		{name: "remote HTTP", internalURL: "http://next.example.com", wantError: true},
		{name: "localhost lookalike", internalURL: "http://localhost.next.example.com", wantError: true},
		{name: "IPv4 lookalike", internalURL: "http://127.0.0.1.next.example.com", wantError: true},
		{name: "non-loopback IPv6", internalURL: "http://[::2]", wantError: true},
		{name: "non HTTP scheme", internalURL: "ftp://localhost", wantError: true},
		{name: "relative URL", internalURL: "/next", wantError: true},
		{name: "missing host", internalURL: "https:///next", wantError: true},
		{name: "userinfo", internalURL: "https://user:secret@next.example.com", wantError: true},
		{name: "query", internalURL: "https://next.example.com/?x=1", wantError: true},
		{name: "empty query", internalURL: "https://next.example.com?", wantError: true},
		{name: "fragment", internalURL: "https://next.example.com/#fragment", wantError: true},
		{name: "empty fragment", internalURL: "https://next.example.com#", wantError: true},
		{name: "path", internalURL: "https://next.example.com/api", wantError: true},
		{name: "double root path", internalURL: "https://next.example.com//", wantError: true},
		{name: "encoded path", internalURL: "https://next.example.com/%2F", wantError: true},
		{name: "invalid port", internalURL: "https://next.example.com:bad", wantError: true},
		{name: "invalid enabled boolean", enabled: "perhaps", wantError: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			environment := map[string]string{
				"DATABASE_URL":                    "file:/tmp/dossier-test.db",
				"DOSSIER_SECRET":                  "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				"DOSSIER_PASSWORD":                "hash",
				"DOSSIER_GO_REGENERATION_ENABLED": test.enabled,
				"DOSSIER_NEXT_INTERNAL_URL":       test.internalURL,
			}
			configuration, err := config.Parse(func(key string) string { return environment[key] })
			if test.wantError {
				if err == nil {
					t.Fatal("Parse() accepted invalid regeneration configuration")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if configuration.GoRegenerationEnabled != test.wantEnabled {
				t.Errorf("GoRegenerationEnabled = %v, want %v", configuration.GoRegenerationEnabled, test.wantEnabled)
			}
			if configuration.NextInternalURL != test.wantURL {
				t.Errorf("NextInternalURL = %q, want %q", configuration.NextInternalURL, test.wantURL)
			}
		})
	}
}

func TestParseRejectsInvalidEnvironment(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		environment map[string]string
	}{
		{name: "missing requirements", environment: map[string]string{}},
		{
			name: "invalid boolean",
			environment: map[string]string{
				"DATABASE_URL":           "file:/tmp/dossier-test.db",
				"DOSSIER_SECRET":         "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				"DOSSIER_PASSWORD":       "hash",
				"DOSSIER_GO_REQUIRE_TLS": "perhaps",
			},
		},
		{
			name: "short pairing lifetime",
			environment: map[string]string{
				"DATABASE_URL":           "file:/tmp/dossier-test.db",
				"DOSSIER_SECRET":         "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				"DOSSIER_PASSWORD":       "hash",
				"DOSSIER_GO_PAIRING_TTL": "1s",
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			_, err := config.Parse(func(key string) string { return test.environment[key] })
			if err == nil {
				t.Error("Parse() accepted invalid environment")
			}
		})
	}
}
