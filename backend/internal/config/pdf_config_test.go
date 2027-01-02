package config_test

import (
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/config"
)

func TestNotificationDeliveryConfiguration(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "file:/test.db", "DOSSIER_SECRET": "test", "DOSSIER_PASSWORD": "test", "DOSSIER_GO_TRUST_PROXY": "true", "DOSSIER_GO_STANDALONE": "true"}
	parse := func() (config.Config, error) { return config.Parse(func(k string) string { return env[k] }) }
	if cfg, err := parse(); err != nil || cfg.NotificationDelivery || cfg.NotificationRetention || cfg.NotificationReminders {
		t.Fatal("default", err)
	}
	env["DOSSIER_GO_NOTIFICATION_REMINDERS"] = "true"
	if cfg, err := parse(); err != nil || !cfg.NotificationReminders || cfg.NotificationDelivery || cfg.NotificationRetention {
		t.Fatal("independent reminders", err)
	}
	delete(env, "DOSSIER_GO_STANDALONE")
	if _, err := parse(); err == nil {
		t.Fatal("bridge reminders")
	}
	env["DOSSIER_GO_STANDALONE"] = "true"
	delete(env, "DOSSIER_GO_NOTIFICATION_REMINDERS")
	env["DOSSIER_GO_NOTIFICATION_RETENTION"] = "true"
	if cfg, err := parse(); err != nil || !cfg.NotificationRetention || cfg.NotificationDelivery || cfg.Retention {
		t.Fatal("independent retention", err)
	}
	delete(env, "DOSSIER_GO_NOTIFICATION_RETENTION")
	env["DOSSIER_GO_NOTIFICATION_DELIVERY"] = "true"
	if _, err := parse(); err == nil {
		t.Fatal("missing targets")
	}
	env["DOSSIER_GO_NOTIFICATION_TARGETS"] = "NTFY=https://notify.invalid"
	if cfg, err := parse(); err != nil || !cfg.NotificationDelivery || cfg.NotificationTests || cfg.NotificationChannels || !cfg.NotificationTargets["NTFY=https://notify.invalid"] {
		t.Fatal("independent activation", err)
	}
	delete(env, "DOSSIER_GO_STANDALONE")
	env["DOSSIER_NEXT_INTERNAL_URL"] = "http://127.0.0.1:3000"
	if _, err := parse(); err == nil {
		t.Fatal("bridge worker")
	}
}

func TestNotificationTestTargets(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "file:/test.db", "DOSSIER_SECRET": "test", "DOSSIER_PASSWORD": "test", "DOSSIER_GO_TRUST_PROXY": "true", "DOSSIER_GO_STANDALONE": "true", "DOSSIER_GO_FLUTTER_DIR": "web"}
	parse := func() (config.Config, error) { return config.Parse(func(k string) string { return env[k] }) }
	if cfg, err := parse(); err != nil || cfg.NotificationTests {
		t.Fatal("default", err)
	}
	env["DOSSIER_GO_NOTIFICATION_TESTS"] = "true"
	env["DOSSIER_GO_NOTIFICATION_TARGETS"] = "WEBHOOK=https://hooks.invalid"
	if _, err := parse(); err == nil {
		t.Fatal("requires channel management")
	}
	env["DOSSIER_GO_NOTIFICATION_CHANNELS"] = "true"
	for _, bad := range []string{"", "WEBHOOK=http://hooks.invalid", "WEBHOOK=https://*.invalid", "NTFY=https://user@example.invalid", "EMAIL=smtp://example.invalid", "EMAIL=smtp://example.invalid:65536", "WEBHOOK=https://example.invalid/x", "NTFY=https://example.invalid?token=fixture", "EMAIL=https://example.invalid:465"} {
		env["DOSSIER_GO_NOTIFICATION_TARGETS"] = bad
		if _, err := parse(); err == nil {
			t.Fatal("accepted invalid target", bad)
		}
	}
	env["DOSSIER_GO_NOTIFICATION_TARGETS"] = "WEBHOOK=https://hooks.invalid, NTFY=https://ntfy.invalid:8443, EMAIL=smtp://smtp.invalid:587"
	cfg, err := parse()
	if err != nil || !cfg.NotificationTests || len(cfg.NotificationTargets) != 3 || !cfg.NotificationTargets["EMAIL=smtp://smtp.invalid:587"] {
		t.Fatal("valid targets", err)
	}
}

func TestNotificationAccessConfiguration(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "file:/test.db", "DOSSIER_SECRET": "test", "DOSSIER_PASSWORD": "test", "DOSSIER_GO_TRUST_PROXY": "true", "DOSSIER_GO_STANDALONE": "true"}
	parse := func() (config.Config, error) { return config.Parse(func(k string) string { return env[k] }) }
	if cfg, err := parse(); err != nil || cfg.WebhookKeys || cfg.NotificationLog || cfg.NotificationChannels {
		t.Fatal("enabled by default", err)
	}
	env["DOSSIER_GO_NOTIFICATION_CHANNELS"] = "true"
	if _, err := parse(); err == nil {
		t.Fatal("channels without web")
	}
	env["DOSSIER_GO_FLUTTER_DIR"] = "web"
	if cfg, err := parse(); err != nil || !cfg.NotificationChannels || cfg.NotificationPreferences || cfg.NotificationLog || cfg.WebhookKeys {
		t.Fatal("independent channels", err)
	}
	delete(env, "DOSSIER_GO_NOTIFICATION_CHANNELS")
	delete(env, "DOSSIER_GO_FLUTTER_DIR")
	env["DOSSIER_GO_NOTIFICATION_LOG"] = "true"
	if _, err := parse(); err == nil {
		t.Fatal("log without web")
	}
	env["DOSSIER_GO_FLUTTER_DIR"] = "web"
	if cfg, err := parse(); err != nil || !cfg.NotificationLog || cfg.WebhookKeys || cfg.NotificationPreferences {
		t.Fatal("independent log", err)
	}
	env["DOSSIER_GO_WEBHOOK_KEYS"] = "true"
	if _, err := parse(); err == nil {
		t.Fatal("keys without preferences")
	}
	env["DOSSIER_GO_NOTIFICATION_PREFERENCES"] = "true"
	delete(env, "DOSSIER_GO_NOTIFICATION_LOG")
	if cfg, err := parse(); err != nil || !cfg.WebhookKeys || cfg.NotificationLog {
		t.Fatal("keys require only preferences", err)
	}
}

func TestWritingSettingsConfiguration(t *testing.T) {
	env := map[string]string{"DATABASE_URL": "file:/test.db", "DOSSIER_SECRET": "test", "DOSSIER_PASSWORD": "test", "DOSSIER_GO_TRUST_PROXY": "true", "DOSSIER_GO_STANDALONE": "true"}
	parse := func() (config.Config, error) { return config.Parse(func(key string) string { return env[key] }) }
	if cfg, err := parse(); err != nil || cfg.WritingSettings || cfg.WritingGuidance || cfg.NotificationPreferences {
		t.Fatal("writing settings must default off", err)
	}
	env["DOSSIER_GO_NOTIFICATION_PREFERENCES"] = "true"
	if _, err := parse(); err == nil {
		t.Fatal("notification preferences without Web")
	}
	env["DOSSIER_GO_FLUTTER_DIR"] = "web"
	if cfg, err := parse(); err != nil || cfg.WritingSettings || cfg.WritingGuidance || !cfg.NotificationPreferences {
		t.Fatal("independent notification preferences", err)
	}
	delete(env, "DOSSIER_GO_NOTIFICATION_PREFERENCES")
	delete(env, "DOSSIER_GO_FLUTTER_DIR")
	env["DOSSIER_GO_WRITING_GUIDANCE"] = "true"
	if _, err := parse(); err == nil {
		t.Fatal("guidance without Web")
	}
	env["DOSSIER_GO_FLUTTER_DIR"] = "web"
	if cfg, err := parse(); err != nil || cfg.WritingSettings || !cfg.WritingGuidance {
		t.Fatal("independent guidance", err)
	}
	delete(env, "DOSSIER_GO_WRITING_GUIDANCE")
	delete(env, "DOSSIER_GO_FLUTTER_DIR")
	env["DOSSIER_GO_WRITING_SETTINGS"] = "true"
	if _, err := parse(); err == nil {
		t.Fatal("writing settings without Web")
	}
	env["DOSSIER_GO_FLUTTER_DIR"] = "web"
	if cfg, err := parse(); err != nil || !cfg.WritingSettings {
		t.Fatal("writing settings opt-in", err)
	}
	delete(env, "DOSSIER_GO_STANDALONE")
	if _, err := parse(); err == nil {
		t.Fatal("writing settings outside standalone mode")
	}
}

func TestStandaloneResumeSettingsConfiguration(t *testing.T) {
	t.Parallel()
	env := map[string]string{"DATABASE_URL": "file:/test.db", "DOSSIER_SECRET": "test", "DOSSIER_PASSWORD": "test", "DOSSIER_GO_TRUST_PROXY": "true", "DOSSIER_GO_RESUME_SETTINGS": "true"}
	parse := func() (config.Config, error) { return config.Parse(func(key string) string { return env[key] }) }
	if _, err := parse(); err == nil {
		t.Fatal("settings accepted outside standalone mode")
	}
	env["DOSSIER_GO_STANDALONE"] = "true"
	if cfg, err := parse(); err != nil || !cfg.ResumeSettings || cfg.PDFRead || cfg.PDFStyles {
		t.Fatal("settings should be independent of export", err)
	}
	delete(env, "DOSSIER_GO_RESUME_SETTINGS")
	env["DOSSIER_GO_RESUME_SECTIONS"] = "true"
	if cfg, err := parse(); err != nil || !cfg.ResumeSections || cfg.ResumeSettings || cfg.PDFRead {
		t.Fatal("section opt-in", err)
	}
	delete(env, "DOSSIER_GO_STANDALONE")
	if _, err := parse(); err == nil {
		t.Fatal("section edits outside standalone mode")
	}
	delete(env, "DOSSIER_GO_RESUME_SECTIONS")
	env["DOSSIER_GO_THEME_LIBRARY"] = "true"
	if _, err := parse(); err == nil {
		t.Fatal("theme library outside standalone mode")
	}
	env["DOSSIER_GO_STANDALONE"] = "true"
	if cfg, err := parse(); err != nil || !cfg.ThemeLibrary || cfg.ResumeSettings || cfg.PDFRead {
		t.Fatal("theme library opt-in", err)
	}
	delete(env, "DOSSIER_GO_THEME_LIBRARY")
	env["DOSSIER_GO_DRAFT_SECTIONS"] = "true"
	if cfg, err := parse(); err != nil || !cfg.DraftSections || cfg.DraftAppearance || cfg.ResumeSections || cfg.DraftSectionAdditions {
		t.Fatal("independent draft sections flag", err)
	}
	env["DOSSIER_GO_DRAFT_SECTION_ADDITIONS"] = "true"
	if _, err := parse(); err == nil {
		t.Fatal("additions without document writes")
	}
	env["DOSSIER_GO_DOCUMENT_WRITES"] = "true"
	if cfg, err := parse(); err != nil || !cfg.DraftSectionAdditions {
		t.Fatal("section additions", err)
	}
	delete(env, "DOSSIER_GO_DRAFT_SECTIONS")
	if _, err := parse(); err == nil {
		t.Fatal("additions without draft sections")
	}
	env["DOSSIER_GO_DRAFT_SECTIONS"] = "true"
	delete(env, "DOSSIER_GO_DOCUMENT_WRITES")
	delete(env, "DOSSIER_GO_DRAFT_SECTION_ADDITIONS")
	env["DOSSIER_GO_DRAFT_CUSTOM_SECTIONS"] = "true"
	if _, err := parse(); err == nil {
		t.Fatal("draft-only sections without document writes")
	}
	env["DOSSIER_GO_DOCUMENT_WRITES"] = "true"
	if cfg, err := parse(); err != nil || !cfg.DraftCustomSections || cfg.DraftSectionAdditions {
		t.Fatal("independent draft-only sections", err)
	}
	delete(env, "DOSSIER_GO_DRAFT_CUSTOM_SECTIONS")
	env["DOSSIER_GO_DRAFT_CUSTOM_ITEMS"] = "true"
	if cfg, err := parse(); err != nil || !cfg.DraftCustomItems || cfg.DraftCustomSections {
		t.Fatal("independent draft item switch", err)
	}
	delete(env, "DOSSIER_GO_DOCUMENT_WRITES")
	if _, err := parse(); err == nil {
		t.Fatal("draft items without document writes")
	}
	delete(env, "DOSSIER_GO_DRAFT_CUSTOM_ITEMS")
	delete(env, "DOSSIER_GO_DRAFT_SECTIONS")
	env["DOSSIER_GO_SENT_COPY_EDITS"] = "true"
	if _, err := parse(); err == nil {
		t.Fatal("sent edits without document writes")
	}
	env["DOSSIER_GO_DOCUMENT_WRITES"] = "true"
	if cfg, err := parse(); err != nil || !cfg.SentCopyEdits || cfg.DraftSections {
		t.Fatal("independent sent edits", err)
	}
	delete(env, "DOSSIER_GO_SENT_COPY_EDITS")
	for _, flag := range []string{"DOSSIER_GO_SENT_ENTRIES", "DOSSIER_GO_SENT_PROFILE_PULL", "DOSSIER_GO_SENT_PROFILE_PUSH", "DOSSIER_GO_SENT_PROFILE_SYNC", "DOSSIER_GO_SENT_CUSTOM_SECTIONS", "DOSSIER_GO_SENT_CUSTOM_ITEMS", "DOSSIER_GO_SENT_ENTRY_SKILLS", "DOSSIER_GO_SENT_SECTIONS"} {
		env[flag] = "true"
		if _, err := parse(); err == nil {
			t.Fatal(flag, "without sent editing")
		}
		env["DOSSIER_GO_SENT_COPY_EDITS"] = "true"
		cfg, err := parse()
		if err != nil || cfg.SentEntries != (flag == "DOSSIER_GO_SENT_ENTRIES") ||
			cfg.SentProfilePull != (flag == "DOSSIER_GO_SENT_PROFILE_PULL") ||
			cfg.SentProfilePush != (flag == "DOSSIER_GO_SENT_PROFILE_PUSH") ||
			cfg.SentProfileSync != (flag == "DOSSIER_GO_SENT_PROFILE_SYNC") ||
			cfg.SentCustomSections != (flag == "DOSSIER_GO_SENT_CUSTOM_SECTIONS") ||
			cfg.SentCustomItems != (flag == "DOSSIER_GO_SENT_CUSTOM_ITEMS") ||
			cfg.SentEntrySkills != (flag == "DOSSIER_GO_SENT_ENTRY_SKILLS") ||
			cfg.SentSections != (flag == "DOSSIER_GO_SENT_SECTIONS") {
			t.Fatal(flag, err)
		}
		delete(env, flag)
		delete(env, "DOSSIER_GO_SENT_COPY_EDITS")
	}
	delete(env, "DOSSIER_GO_DOCUMENT_WRITES")
	env["DOSSIER_GO_DRAFT_SECTIONS"] = "true"
	for _, flag := range []string{"DOSSIER_GO_DRAFT_ENTRY_SKILLS", "DOSSIER_GO_DRAFT_PROFILE_SYNC", "DOSSIER_GO_DRAFT_ENTRY_DETAILS", "DOSSIER_GO_DRAFT_HEADER", "DOSSIER_GO_DRAFT_ENTRIES", "DOSSIER_GO_DRAFT_PROFILE_PUSH", "DOSSIER_GO_DRAFT_PROFILE_PULL"} {
		env[flag] = "true"
		if _, err := parse(); err == nil {
			t.Fatal(flag, "without document writes")
		}
		env["DOSSIER_GO_DOCUMENT_WRITES"] = "true"
		cfg, err := parse()
		if err != nil || cfg.DraftEntrySkills != (flag == "DOSSIER_GO_DRAFT_ENTRY_SKILLS") || cfg.DraftProfileSync != (flag == "DOSSIER_GO_DRAFT_PROFILE_SYNC") || cfg.DraftEntryDetails != (flag == "DOSSIER_GO_DRAFT_ENTRY_DETAILS") || cfg.DraftHeader != (flag == "DOSSIER_GO_DRAFT_HEADER") || cfg.DraftEntries != (flag == "DOSSIER_GO_DRAFT_ENTRIES") || cfg.DraftProfilePush != (flag == "DOSSIER_GO_DRAFT_PROFILE_PUSH") || cfg.DraftProfilePull != (flag == "DOSSIER_GO_DRAFT_PROFILE_PULL") {
			t.Fatal(flag, err)
		}
		delete(env, flag)
		delete(env, "DOSSIER_GO_DOCUMENT_WRITES")
	}
	delete(env, "DOSSIER_GO_STANDALONE")
	if _, err := parse(); err == nil {
		t.Fatal("draft sections outside standalone mode")
	}
	delete(env, "DOSSIER_GO_DRAFT_SECTIONS")
	env["DOSSIER_GO_DRAFT_APPEARANCE"] = "true"
	if _, err := parse(); err == nil {
		t.Fatal("draft styles outside standalone mode")
	}
	env["DOSSIER_GO_STANDALONE"] = "true"
	if cfg, err := parse(); err != nil || !cfg.DraftAppearance || cfg.PDFStyles || cfg.PDFRead {
		t.Fatal("independent draft appearance flag", err)
	}
	delete(env, "DOSSIER_GO_DRAFT_APPEARANCE")
	env["DOSSIER_GO_DRAFT_PARTS"] = "true"
	if _, err := parse(); err == nil {
		t.Fatal("draft parts without document writes")
	}
	env["DOSSIER_GO_DOCUMENT_WRITES"] = "true"
	if cfg, err := parse(); err != nil || !cfg.DraftParts || cfg.DraftSections {
		t.Fatal("draft parts opt-in", err)
	}
	delete(env, "DOSSIER_GO_STANDALONE")
	if _, err := parse(); err == nil {
		t.Fatal("draft parts in bridge mode")
	}
	env["DOSSIER_GO_STANDALONE"] = "true"
	delete(env, "DOSSIER_GO_DOCUMENT_WRITES")
	delete(env, "DOSSIER_GO_DRAFT_PARTS")
	env["DOSSIER_GO_UNDO_REWRITE"] = "true"
	if _, err := parse(); err == nil {
		t.Fatal("undo without document writes")
	}
	env["DOSSIER_GO_DOCUMENT_WRITES"] = "true"
	if cfg, err := parse(); err != nil || !cfg.UndoRewrite || cfg.DraftParts || cfg.DocumentRegeneration {
		t.Fatal("independent undo opt-in", err)
	}
	delete(env, "DOSSIER_GO_STANDALONE")
	if _, err := parse(); err == nil {
		t.Fatal("undo in bridge mode")
	}
	env["DOSSIER_GO_STANDALONE"] = "true"
	delete(env, "DOSSIER_GO_UNDO_REWRITE")
	env["DOSSIER_GO_DOCUMENT_RESTORE"] = "true"
	if cfg, err := parse(); err != nil || !cfg.DocumentRestore || cfg.UndoRewrite {
		t.Fatal("independent document restore", err)
	}
	delete(env, "DOSSIER_GO_STANDALONE")
	if _, err := parse(); err == nil {
		t.Fatal("group restore in bridge mode")
	}
	env["DOSSIER_GO_STANDALONE"] = "true"
	delete(env, "DOSSIER_GO_DOCUMENT_WRITES")
	if _, err := parse(); err == nil {
		t.Fatal("group restore without writes")
	}
	delete(env, "DOSSIER_GO_DOCUMENT_RESTORE")
	env["DOSSIER_GO_DOCUMENT_CHAT"] = "true"
	if cfg, err := parse(); err != nil || !cfg.DocumentChat || cfg.GoDocumentWrites || cfg.IndependentDocumentAI {
		t.Fatal("chat history must work without writes or a provider", err)
	}
	delete(env, "DOSSIER_GO_STANDALONE")
	if _, err := parse(); err == nil {
		t.Fatal("chat in bridge mode")
	}
	env["DOSSIER_GO_STANDALONE"] = "true"
	delete(env, "DOSSIER_GO_DOCUMENT_CHAT")
	env["DOSSIER_GO_CUSTOM_SECTION_FORMAT"] = "true"
	if _, err := parse(); err == nil {
		t.Fatal("format without custom section access")
	}
	env["DOSSIER_GO_PROFILE_CUSTOM_SECTIONS"] = "true"
	if cfg, err := parse(); err != nil || !cfg.CustomSectionFormat {
		t.Fatal("custom format opt-in", err)
	}
	delete(env, "DOSSIER_GO_STANDALONE")
	if _, err := parse(); err == nil {
		t.Fatal("format outside standalone mode")
	}
}

func TestPDFChromiumConfiguration(t *testing.T) {
	t.Parallel()
	env := map[string]string{"DATABASE_URL": "file:/test.db", "DOSSIER_SECRET": "test", "DOSSIER_PASSWORD": "test", "DOSSIER_GO_TRUST_PROXY": "true", "DOSSIER_GO_PDF_CHROMIUM": "C:/Program Files/Chrome/chrome.exe"}
	parse := func() (config.Config, error) { return config.Parse(func(key string) string { return env[key] }) }
	if _, err := parse(); err == nil {
		t.Fatal("Chromium path accepted in bridge mode")
	}
	env["DOSSIER_GO_STANDALONE"] = "true"
	if _, err := parse(); err == nil {
		t.Fatal("Chromium path accepted without PDF export")
	}
	env["DOSSIER_GO_PDF_READ"] = "true"
	configuration, err := parse()
	if err != nil || configuration.PDFChromium == "" || configuration.PDFStyles || configuration.BasePDF {
		t.Fatalf("PDF configuration: %+v, %v", configuration, err)
	}
	env["DOSSIER_GO_BASE_PDF"] = "true"
	if enabled, err := parse(); err != nil || !enabled.BasePDF {
		t.Fatal("base PDF opt-in unavailable", err)
	}
	delete(env, "DOSSIER_GO_PDF_CHROMIUM")
	if _, err := parse(); err == nil {
		t.Fatal("base PDF accepted without Chromium")
	}
	delete(env, "DOSSIER_GO_BASE_PDF")
	env["DOSSIER_GO_PDF_ARCHIVE"] = "true"
	if _, err := parse(); err == nil {
		t.Fatal("archive accepted without Chromium")
	}
	env["DOSSIER_GO_PDF_CHROMIUM"] = "C:/Program Files/Chrome/chrome.exe"
	if enabled, err := parse(); err != nil || !enabled.PDFArchive || enabled.BasePDF {
		t.Fatal("archive must be independent of base PDF export", err)
	}
}
