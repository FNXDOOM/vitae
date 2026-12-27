package config

import (
	"strings"
	"testing"
)

func TestStandalonePortalWorkerIsExplicitOptIn(t *testing.T) {
	valid := func(t *testing.T, c Config, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	validation := func(name string, extra map[string]string) {
		env := map[string]string{"DATABASE_URL": "file:portal-config.db", "DOSSIER_SECRET": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "DOSSIER_PASSWORD": "synthetic-password-hash", "DOSSIER_JOBS_SOURCE": "freehire", "DOSSIER_GO_TRUST_PROXY": "true", "DOSSIER_GO_STANDALONE": "true", "DOSSIER_GO_REGENERATION_ENABLED": "true"}
		for key, value := range extra {
			env[key] = value
		}
		c, err := Parse(func(key string) string { return env[key] })
		if name == "defaults-off" {
			valid(t, c, err)
			if c.GoPortalWorker {
				t.Fatal("portal worker enabled by another AI flag")
			}
		}
		if name == "requires-standalone" {
			if err == nil || !strings.Contains(err.Error(), "DOSSIER_GO_PORTAL_WORKER requires standalone mode") {
				t.Fatalf("invalid mode accepted: %v", err)
			}
			if c.GoPortalWorker {
				t.Fatal("worker enabled in bridge mode")
			}
		}
		if name == "enabled-only-here" {
			valid(t, c, err)
			if !c.GoPortalWorker {
				t.Fatal("scored portal disabled")
			}
		}
	}
	validation("defaults-off", nil)
	validation("requires-standalone", map[string]string{"DOSSIER_GO_STANDALONE": "false", "DOSSIER_GO_PORTAL_WORKER": "true"})
	validation("enabled-only-here", map[string]string{"DOSSIER_GO_PORTAL_WORKER": "true"})
}
