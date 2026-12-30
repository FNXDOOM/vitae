package config_test

import (
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/config"
)

func TestParseIndependentGenerationGates(t *testing.T) {
	base := map[string]string{
		"DATABASE_URL":           "file:config-document-generators.db",
		"DOSSIER_SECRET":         "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"DOSSIER_PASSWORD":       "synthetic-password-hash",
		"DOSSIER_GO_TRUST_PROXY": "true",
		"DOSSIER_GO_STANDALONE":  "true",
	}
	tests := []struct {
		name                          string
		environment                   map[string]string
		units, documents, translation bool
	}{
		{name: "default off"},
		{
			name:        "global provider flag alone is not a task executor",
			environment: map[string]string{"DOSSIER_GO_REGENERATION_ENABLED": "true"},
		},
		{
			name: "documents independent after alias",
			environment: map[string]string{
				"DOSSIER_GO_REGENERATION_ENABLED": "true",
				"DOSSIER_GO_DOCUMENT_AI":          "true",
			},
			documents: true,
		},
		{
			name: "translation independent after alias",
			environment: map[string]string{
				"DOSSIER_GO_REGENERATION_ENABLED": "true",
				"DOSSIER_GO_PROFILE_TRANSLATION":  "true",
			},
			translation: true,
		},
		{
			name: "unit opt in does not implicitly enable another task",
			environment: map[string]string{
				"DOSSIER_GO_REGENERATION_ENABLED":  "true",
				"DOSSIER_GO_DOCUMENT_REGENERATION": "true",
			},
			units: true,
		},
		{
			name: "translation never uses nonstandalone bridge",
			environment: map[string]string{
				"DOSSIER_GO_STANDALONE":           "false",
				"DOSSIER_GO_REGENERATION_ENABLED": "true",
				"DOSSIER_GO_PROFILE_TRANSLATION":  "true",
				"DOSSIER_NEXT_INTERNAL_URL":       "http://127.0.0.1:3000",
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			values := make(map[string]string, len(base)+len(test.environment))
			for key, value := range base {
				values[key] = value
			}
			for key, value := range test.environment {
				values[key] = value
			}
			configuration, err := config.Parse(func(key string) string { return values[key] })
			if err != nil {
				t.Fatal(err)
			}
			if configuration.DocumentRegeneration != test.units ||
				configuration.IndependentDocumentAI != test.documents ||
				configuration.IndependentProfileTranslation != test.translation {
				t.Fatalf("units=%v documents=%v translation=%v", configuration.DocumentRegeneration, configuration.IndependentDocumentAI, configuration.IndependentProfileTranslation)
			}
		})
	}
}

func TestInterviewDateGate(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "file:interviews.db", "DOSSIER_SECRET": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "DOSSIER_PASSWORD": "synthetic-password-hash", "DOSSIER_GO_TRUST_PROXY": "true", "DOSSIER_GO_STANDALONE": "true"}
	parse := func() (config.Config, error) { return config.Parse(func(k string) string { return env[k] }) }
	if cfg, err := parse(); err != nil || cfg.InterviewDate {
		t.Fatal("default", err)
	}
	env["DOSSIER_GO_INTERVIEW_DATE"] = "true"
	if cfg, err := parse(); err != nil || !cfg.InterviewDate || cfg.CalendarRead {
		t.Fatal("local interview", err)
	}
	delete(env, "DOSSIER_GO_STANDALONE")
	if _, err := parse(); err == nil {
		t.Fatal("interview date outside standalone mode")
	}
}

func TestMessageDraftGate(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "file:messages.db", "DOSSIER_SECRET": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "DOSSIER_PASSWORD": "synthetic-password-hash", "DOSSIER_GO_TRUST_PROXY": "true", "DOSSIER_GO_STANDALONE": "true"}
	parse := func() (config.Config, error) { return config.Parse(func(k string) string { return env[k] }) }
	if cfg, err := parse(); err != nil || cfg.MessageDrafts {
		t.Fatal("default", err)
	}
	env["DOSSIER_GO_MESSAGE_DRAFTS"] = "true"
	if cfg, err := parse(); err != nil || !cfg.MessageDrafts || cfg.GmailRead || cfg.IndependentDocumentAI {
		t.Fatal("local message editing", err)
	}
	delete(env, "DOSSIER_GO_STANDALONE")
	if _, err := parse(); err == nil {
		t.Fatal("message editing outside standalone mode")
	}
}

func TestWebDocumentAIGate(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "file:browser-ai.db", "DOSSIER_SECRET": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "DOSSIER_PASSWORD": "synthetic-password-hash", "DOSSIER_GO_TRUST_PROXY": "true", "DOSSIER_GO_STANDALONE": "true", "DOSSIER_GO_DOCUMENT_AI_STATUS": "true"}
	parse := func() (config.Config, error) { return config.Parse(func(k string) string { return env[k] }) }
	if cfg, err := parse(); err != nil || cfg.WebDocumentAI {
		t.Fatal("default", err)
	}
	env["DOSSIER_GO_WEB_DOCUMENT_AI"] = "true"
	env["DOSSIER_GO_DOCUMENT_AI_LOOKUP"] = "true"
	env["DOSSIER_GO_FLUTTER_DIR"] = "web"
	if cfg, err := parse(); err != nil || !cfg.WebDocumentAI || cfg.IndependentDocumentAI {
		t.Fatal("recovery only", err)
	}
	for _, flag := range []string{"DOSSIER_GO_STANDALONE", "DOSSIER_GO_DOCUMENT_AI_STATUS", "DOSSIER_GO_DOCUMENT_AI_LOOKUP", "DOSSIER_GO_FLUTTER_DIR"} {
		saved := env[flag]
		delete(env, flag)
		if _, err := parse(); err == nil {
			t.Fatal("accepted without", flag)
		}
		env[flag] = saved
	}
}

func TestDocumentQuestionGates(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "file:composer.db", "DOSSIER_SECRET": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "DOSSIER_PASSWORD": "synthetic-password-hash", "DOSSIER_GO_TRUST_PROXY": "true", "DOSSIER_GO_STANDALONE": "true", "DOSSIER_GO_DOCUMENT_CHAT": "true"}
	parse := func() (config.Config, error) { return config.Parse(func(k string) string { return env[k] }) }
	if cfg, err := parse(); err != nil || cfg.DocumentQuestions || cfg.PostingReply {
		t.Fatal("default", err)
	}
	env["DOSSIER_GO_POSTING_REPLY"] = "true"
	if cfg, err := parse(); err != nil || !cfg.PostingReply || cfg.IndependentDocumentAI {
		t.Fatal("no-provider reply", err)
	}
	delete(env, "DOSSIER_GO_DOCUMENT_CHAT")
	if _, err := parse(); err == nil {
		t.Fatal("posting without chat")
	}
	delete(env, "DOSSIER_GO_POSTING_REPLY")
	env["DOSSIER_GO_DOCUMENT_QUESTIONS"] = "true"
	flags := []string{"DOSSIER_GO_DOCUMENT_CHAT", "DOSSIER_GO_DOCUMENT_AI_LOOKUP", "DOSSIER_GO_DOCUMENT_AI", "DOSSIER_GO_REGENERATION_ENABLED", "DOSSIER_GO_STANDALONE"}
	for _, flag := range flags {
		env[flag] = "true"
	}
	if cfg, err := parse(); err != nil || !cfg.DocumentQuestions || cfg.PostingReply {
		t.Fatal("questions", err)
	}
	for _, flag := range flags {
		delete(env, flag)
		if _, err := parse(); err == nil {
			t.Fatal("questions without", flag)
		}
		env[flag] = "true"
	}
}

func TestDocumentLookupGates(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "file:lookup.db", "DOSSIER_SECRET": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "DOSSIER_PASSWORD": "synthetic-password-hash", "DOSSIER_GO_TRUST_PROXY": "true", "DOSSIER_GO_STANDALONE": "true"}
	parse := func() (config.Config, error) { return config.Parse(func(k string) string { return env[k] }) }
	if cfg, err := parse(); err != nil || cfg.DocumentAILookup {
		t.Fatal("default", err)
	}
	env["DOSSIER_GO_DOCUMENT_AI_LOOKUP"] = "true"
	if _, err := parse(); err == nil {
		t.Fatal("lookup without status")
	}
	env["DOSSIER_GO_DOCUMENT_AI_STATUS"] = "true"
	if cfg, err := parse(); err != nil || !cfg.DocumentAILookup || cfg.IndependentDocumentAI {
		t.Fatal("recovery without dispatch", err)
	}
	delete(env, "DOSSIER_GO_STANDALONE")
	if _, err := parse(); err == nil {
		t.Fatal("lookup in bridge mode")
	}
}

func TestTargetedRefinementRequiresChatAndWorker(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "file:synthetic.db", "DOSSIER_SECRET": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "DOSSIER_PASSWORD": "synthetic-password-hash", "DOSSIER_GO_TRUST_PROXY": "true", "DOSSIER_GO_STANDALONE": "true", "DOSSIER_GO_DOCUMENT_CHAT": "true", "DOSSIER_GO_DOCUMENT_AI": "true", "DOSSIER_GO_REGENERATION_ENABLED": "true"}
	parse := func() (config.Config, error) { return config.Parse(func(k string) string { return env[k] }) }
	if cfg, err := parse(); err != nil || cfg.TargetedRefinement {
		t.Fatal("default", err)
	}
	env["DOSSIER_GO_TARGETED_REFINEMENT"] = "true"
	if cfg, err := parse(); err != nil || !cfg.TargetedRefinement {
		t.Fatal("enabled", err)
	}
	for _, flag := range []string{"DOSSIER_GO_DOCUMENT_CHAT", "DOSSIER_GO_DOCUMENT_AI", "DOSSIER_GO_REGENERATION_ENABLED", "DOSSIER_GO_STANDALONE"} {
		delete(env, flag)
		if _, err := parse(); err == nil {
			t.Fatal("enabled without", flag)
		}
		env[flag] = "true"
	}
}

func TestRequirementsGate(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "file:synthetic.db", "DOSSIER_SECRET": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "DOSSIER_PASSWORD": "synthetic-password-hash", "DOSSIER_GO_TRUST_PROXY": "true", "DOSSIER_GO_STANDALONE": "true", "DOSSIER_GO_ACTIVITY": "true", "DOSSIER_GO_DOCUMENT_AI_STATUS": "true", "DOSSIER_GO_DOCUMENT_AI_LOOKUP": "true"}
	parse := func() (config.Config, error) { return config.Parse(func(k string) string { return env[k] }) }
	if cfg, err := parse(); err != nil || cfg.Requirements {
		t.Fatal("default", err)
	}
	env["DOSSIER_GO_REQUIREMENTS"] = "true"
	if cfg, err := parse(); err != nil || !cfg.Requirements || cfg.IndependentDocumentAI {
		t.Fatal("recovery only", err)
	}
	for _, flag := range []string{"DOSSIER_GO_STANDALONE", "DOSSIER_GO_ACTIVITY", "DOSSIER_GO_DOCUMENT_AI_LOOKUP", "DOSSIER_GO_DOCUMENT_AI_STATUS"} {
		delete(env, flag)
		if _, err := parse(); err == nil {
			t.Fatal("enabled without", flag)
		}
		env[flag] = "true"
	}
}

func TestMessageWritingGate(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "file:synthetic.db", "DOSSIER_SECRET": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "DOSSIER_PASSWORD": "synthetic-password-hash", "DOSSIER_GO_TRUST_PROXY": "true", "DOSSIER_GO_STANDALONE": "true", "DOSSIER_GO_MESSAGE_DRAFTS": "true", "DOSSIER_GO_DOCUMENT_AI_STATUS": "true", "DOSSIER_GO_DOCUMENT_AI_LOOKUP": "true"}
	parse := func() (config.Config, error) { return config.Parse(func(k string) string { return env[k] }) }
	if cfg, err := parse(); err != nil || cfg.MessageWriting {
		t.Fatal("default", err)
	}
	env["DOSSIER_GO_MESSAGE_WRITING"] = "true"
	if cfg, err := parse(); err != nil || !cfg.MessageWriting {
		t.Fatal("status", err)
	}
	for _, flag := range []string{"DOSSIER_GO_STANDALONE", "DOSSIER_GO_MESSAGE_DRAFTS", "DOSSIER_GO_DOCUMENT_AI_LOOKUP", "DOSSIER_GO_DOCUMENT_AI_STATUS"} {
		delete(env, flag)
		if _, err := parse(); err == nil {
			t.Fatal("enabled without", flag)
		}
		env[flag] = "true"
	}
}

func TestInterviewPreparationGate(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "file:synthetic.db", "DOSSIER_SECRET": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "DOSSIER_PASSWORD": "synthetic-password-hash", "DOSSIER_GO_TRUST_PROXY": "true", "DOSSIER_GO_STANDALONE": "true", "DOSSIER_GO_ACTIVITY": "true", "DOSSIER_GO_INTERVIEW_PREP": "true", "DOSSIER_GO_DOCUMENT_AI_STATUS": "true", "DOSSIER_GO_DOCUMENT_AI_LOOKUP": "true"}
	parse := func() (config.Config, error) { return config.Parse(func(k string) string { return env[k] }) }
	if cfg, err := parse(); err != nil || cfg.InterviewPreparation {
		t.Fatal("default", err)
	}
	env["DOSSIER_GO_INTERVIEW_PREPARATION"] = "true"
	if cfg, err := parse(); err != nil || !cfg.InterviewPreparation {
		t.Fatal("recovery", err)
	}
	for _, flag := range []string{"DOSSIER_GO_STANDALONE", "DOSSIER_GO_ACTIVITY", "DOSSIER_GO_INTERVIEW_PREP", "DOSSIER_GO_DOCUMENT_AI_LOOKUP", "DOSSIER_GO_DOCUMENT_AI_STATUS"} {
		delete(env, flag)
		if _, err := parse(); err == nil {
			t.Fatal("enabled without", flag)
		}
		env[flag] = "true"
	}
}

func TestEmailRefinementGate(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "file:synthetic.db", "DOSSIER_SECRET": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "DOSSIER_PASSWORD": "synthetic-password-hash", "DOSSIER_GO_TRUST_PROXY": "true", "DOSSIER_GO_STANDALONE": "true", "DOSSIER_GO_DOCUMENT_CHAT": "true", "DOSSIER_GO_DOCUMENT_AI_STATUS": "true", "DOSSIER_GO_DOCUMENT_AI_LOOKUP": "true"}
	parse := func() (config.Config, error) { return config.Parse(func(k string) string { return env[k] }) }
	if cfg, err := parse(); err != nil || cfg.EmailRefinement {
		t.Fatal("default", err)
	}
	env["DOSSIER_GO_EMAIL_REFINEMENT"] = "true"
	if cfg, err := parse(); err != nil || !cfg.EmailRefinement {
		t.Fatal("recovery", err)
	}
	env["DOSSIER_GO_DOCUMENT_SET_REFINEMENT"] = "true"
	if _, err := parse(); err == nil {
		t.Fatal("set without document writes")
	}
	env["DOSSIER_GO_DOCUMENT_WRITES"] = "true"
	if cfg, err := parse(); err != nil || !cfg.DocumentSetRefinement {
		t.Fatal("set recovery", err)
	}
	delete(env, "DOSSIER_GO_EMAIL_REFINEMENT")
	if _, err := parse(); err == nil {
		t.Fatal("set without email refinement")
	}
	env["DOSSIER_GO_EMAIL_REFINEMENT"] = "true"
	delete(env, "DOSSIER_GO_DOCUMENT_SET_REFINEMENT")
	for _, flag := range []string{"DOSSIER_GO_DOCUMENT_CHAT", "DOSSIER_GO_STANDALONE", "DOSSIER_GO_DOCUMENT_AI_LOOKUP", "DOSSIER_GO_DOCUMENT_AI_STATUS"} {
		delete(env, flag)
		if _, err := parse(); err == nil {
			t.Fatal("enabled without", flag)
		}
		env[flag] = "true"
	}
}

func TestEmailWritingGate(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "file:synthetic.db", "DOSSIER_SECRET": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "DOSSIER_PASSWORD": "synthetic-password-hash", "DOSSIER_GO_TRUST_PROXY": "true", "DOSSIER_GO_STANDALONE": "true", "DOSSIER_GO_DOCUMENT_AI_STATUS": "true", "DOSSIER_GO_DOCUMENT_AI_LOOKUP": "true"}
	parse := func() (config.Config, error) { return config.Parse(func(k string) string { return env[k] }) }
	if cfg, err := parse(); err != nil || cfg.EmailWriting {
		t.Fatal("default", err)
	}
	env["DOSSIER_GO_EMAIL_WRITING"] = "true"
	if cfg, err := parse(); err != nil || !cfg.EmailWriting || cfg.EmailRefinement {
		t.Fatal("writing only", err)
	}
	env["DOSSIER_GO_UNDO_EMAIL_REWRITE"] = "true"
	if _, err := parse(); err == nil {
		t.Fatal("undo without document writes")
	}
	env["DOSSIER_GO_DOCUMENT_WRITES"] = "true"
	if cfg, err := parse(); err != nil || !cfg.UndoEmailRewrite {
		t.Fatal("recovery and undo", err)
	}
	delete(env, "DOSSIER_GO_EMAIL_WRITING")
	if _, err := parse(); err == nil {
		t.Fatal("undo without scoped email jobs")
	}
	env["DOSSIER_GO_EMAIL_WRITING"] = "true"
	delete(env, "DOSSIER_GO_UNDO_EMAIL_REWRITE")
	delete(env, "DOSSIER_GO_DOCUMENT_AI_LOOKUP")
	if _, err := parse(); err == nil {
		t.Fatal("enabled without recovery")
	}
}
