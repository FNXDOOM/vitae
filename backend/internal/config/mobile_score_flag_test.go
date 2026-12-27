package config_test

import (
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/config"
)

func TestParsePositionScoreWorkerGate(t *testing.T) {
	base := map[string]string{
		"DATABASE_URL": "file:position-score-config.db", "DOSSIER_SECRET": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"DOSSIER_PASSWORD": "synthetic-password-hash", "DOSSIER_GO_TRUST_PROXY": "true",
	}
	for _, test := range []struct {
		name  string
		env   map[string]string
		want  bool
		valid bool
	}{
		{name: "default disabled", env: map[string]string{"DOSSIER_GO_STANDALONE": "true"}, valid: true},
		{name: "requires global provider flag", env: map[string]string{"DOSSIER_GO_STANDALONE": "true", "DOSSIER_GO_POSITION_SCORE_WORKER": "true"}},
		{name: "global flag alone is not executor", env: map[string]string{"DOSSIER_GO_STANDALONE": "true", "DOSSIER_GO_REGENERATION_ENABLED": "true"}, valid: true},
		{name: "selected worker enabled", env: map[string]string{"DOSSIER_GO_STANDALONE": "true", "DOSSIER_GO_REGENERATION_ENABLED": "true", "DOSSIER_GO_POSITION_SCORE_WORKER": "true"}, want: true, valid: true},
		{name: "requires standalone", env: map[string]string{"DOSSIER_GO_STANDALONE": "false", "DOSSIER_GO_REGENERATION_ENABLED": "true", "DOSSIER_GO_POSITION_SCORE_WORKER": "true", "DOSSIER_NEXT_INTERNAL_URL": "http://127.0.0.1:3000"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			values := map[string]string{}
			for key, value := range base {
				values[key] = value
			}
			for key, value := range test.env {
				values[key] = value
			}
			cfg, err := config.Parse(func(key string) string { return values[key] })
			if (err == nil) != test.valid || cfg.GoScoreWorker != test.want {
				t.Fatalf("cfg scorer=%v err=%v", cfg.GoScoreWorker, err)
			}
		})
	}
}
