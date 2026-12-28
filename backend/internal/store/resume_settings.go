package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strconv"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// The base résumé picker only offers the built-in document languages.
var resumeLanguages = []string{"English", "Dutch", "German", "French", "Spanish", "Italian",
	"Portuguese", "Polish", "Swedish", "Danish", "Norwegian", "Finnish", "Czech", "Greek", "Turkish",
	"Arabic", "Persian", "Hindi", "Chinese (Simplified)", "Japanese", "Korean"}

func resumeRevision(profile string, prefs profilePreferences) (string, error) {
	raw, err := json.Marshal([]any{profile, prefs.updated.Time.UTC(), prefs.settings})
	if err != nil {
		return "", err
	}
	return auth.HashToken("resume-settings:" + string(raw)), nil
}

func (s *Store) ResumeSettings(ctx context.Context, token, profile string, now time.Time) (domain.ResumeSettings, error) {
	var result domain.ResumeSettings
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		if err := s.requireActiveToken(ctx, tx, token, now, false); err != nil {
			return err
		}
		prefs, err := s.profilePreferences(ctx, tx, profile)
		if err != nil {
			return err
		}
		revision, err := resumeRevision(profile, prefs)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(prefs.settings)
		if err != nil {
			return err
		}
		settings := parseSnapshotProfileSettings(jsonColumn{Raw: raw, Valid: true})
		themes, err := resumeThemes(ctx, tx)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(themes, func(t domain.PDFChoice) bool { return t.ID == settings.BaseThemeID }) {
			settings.BaseThemeID = "editorial"
		}
		result = domain.ResumeSettings{ProfileID: profile, Revision: revision, ThemeID: settings.BaseThemeID,
			Language: settings.ResumeLanguage, Fit: settings.FitBaseResume,
			Projects: preferenceNumber(prefs.settings, "projectsOnResume", 3), Items: preferenceNumber(prefs.settings, "sectionItemsOnResume", 5),
			Themes: themes, Languages: slices.Clone(resumeLanguages)}
		return nil
	})
	return result, err
}

func (s *Store) checkResumeEdit(ctx context.Context, tx *sql.Tx, profile string) error {
	var pending bool
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT EXISTS(SELECT 1 FROM "GoProfileTranslation" WHERE "copyId"=? AND phase NOT IN ('SUCCEEDED','FAILED_PRE_PROVIDER'))`), profile).Scan(&pending); err != nil {
		return err
	}
	if pending {
		return ErrConflict
	}
	return nil
}

func (s *Store) ChangeResumeSettings(ctx context.Context, token, profile, key string, edit domain.ResumeSettingsEdit, now time.Time) (bool, error) {
	validLimit := func(n *int) bool { return n == nil || *n >= 0 && *n <= 20 }
	if !validLimit(edit.Projects) || !validLimit(edit.Items) ||
		edit.Language != nil && *edit.Language != "" && !slices.Contains(resumeLanguages, *edit.Language) ||
		edit.ThemeID != nil && !pdfResourceID.MatchString(*edit.ThemeID) ||
		edit.Projects == nil && edit.Items == nil && edit.Language == nil && edit.Fit == nil && edit.ThemeID == nil {
		return false, ErrValidation
	}
	return s.applicationWrite(ctx, token, profile, "", key, "resumeSettings", edit, time.Time{}, now, func(tx *sql.Tx, _ domain.Application) error {
		prefs, err := s.profilePreferences(ctx, tx, profile)
		if err != nil {
			return err
		}
		revision, err := resumeRevision(profile, prefs)
		if err != nil {
			return err
		}
		if revision != edit.Revision {
			return ErrConflict
		}
		if err := s.checkResumeEdit(ctx, tx, profile); err != nil {
			return err
		}
		set := func(k, v string) { prefs.settings[k], _ = json.Marshal(v) }
		if edit.ThemeID != nil {
			query := `SELECT id FROM "Theme" WHERE id=?`
			if s.dialect == DialectPostgres {
				query += ` FOR SHARE`
			}
			var id string
			if err := tx.QueryRowContext(ctx, s.rebind(query), *edit.ThemeID).Scan(&id); err == sql.ErrNoRows {
				return ErrConflict
			} else if err != nil {
				return err
			}
			set("baseThemeId", id)
		}
		if edit.Language != nil {
			if *edit.Language == "" {
				delete(prefs.settings, "resumeLanguage")
			} else {
				set("resumeLanguage", *edit.Language)
			}
		}
		if edit.Fit != nil {
			set("fitBaseResume", strconv.FormatBool(*edit.Fit))
		}
		if edit.Projects != nil {
			set("projectsOnResume", strconv.Itoa(*edit.Projects))
		}
		if edit.Items != nil {
			set("sectionItemsOnResume", strconv.Itoa(*edit.Items))
		}
		return s.savePreferences(ctx, tx, profile, prefs, now)
	})
}
