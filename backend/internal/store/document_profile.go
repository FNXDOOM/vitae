package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
)

// DocumentProfile is the internal frozen/live prompt source. Its photo remains
// excluded. Only the declared response exits the backend.
type DocumentProfile struct {
	Raw            json.RawMessage
	Sections       snapshotSectionLayout
	OwnSections    bool
	ThemeID        string
	ProjectsLimit  int
	ItemsLimit     int
	KeepSkillOrder bool
	DocLanguage    string
	DateFormat     string
	SectionsJSON   json.RawMessage
	LinkMode       string
	Fingerprint    string
}

type tailoringPreferences struct {
	Sections    snapshotSectionLayout `json:"sections"`
	Theme       string                `json:"theme"`
	Projects    int                   `json:"projects"`
	Items       int                   `json:"items"`
	SkillOrder  string                `json:"skillOrder"`
	DateFormat  string                `json:"dateFormat"`
	DocLanguage string                `json:"docLanguage"`
}

func preferenceNumber(values map[string]json.RawMessage, key string, fallback int) int {
	value, ok := values[key]
	if !ok {
		return fallback
	}
	// Profile.settings stores caps as decimal strings. Also accept earlier
	// numeric values, but never interpret a missing/null cap as "keep all".
	var number json.Number
	if json.Unmarshal(value, &number) != nil {
		return fallback
	}
	into, err := number.Int64()
	if err != nil || into < 0 || into > 20 {
		return fallback
	}
	return int(into)
}

func (s *Store) loadDocumentRawProfile(ctx context.Context, tx *sql.Tx, execution DocumentExecution) (json.RawMessage, error) {
	own, _, _, settingsErr := s.loadSnapshotProfileSettingsTx(ctx, tx, execution.ProfileID)
	if existing, _, _, ok := readExistingSnapshot(jsonColumn{Raw: execution.Frozen, Valid: len(execution.Frozen) > 0}); ok && settingsErr == nil {
		encoded, err := json.Marshal(existing)
		return encoded, err
	}
	_, headline, summary, err := s.loadSnapshotProfileSettingsTx(ctx, tx, execution.ProfileID)
	if err != nil {
		return nil, err
	}
	profile, err := s.loadSnapshotProfileTx(ctx, tx, execution.ProfileID, headline, summary, own)
	if err != nil {
		return nil, err
	}
	return json.Marshal(profile)
}

func (s *Store) documentProfileTx(ctx context.Context, tx *sql.Tx, execution DocumentExecution) (DocumentProfile, error) {
	raw, err := s.loadDocumentRawProfile(ctx, tx, execution)
	if err != nil {
		return DocumentProfile{}, err
	}
	own, _, _, err := s.loadSnapshotProfileSettingsTx(ctx, tx, execution.ProfileID)
	if err != nil {
		return DocumentProfile{}, err
	}
	var appSections jsonColumn
	var frozen, extracted, match jsonColumn
	var language, tone, posting, company, location string
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT sections,language,tone,"postingText",frozen,extracted,match,company,location FROM "Application"
		WHERE id=? AND "profileId"=? AND "archivedAt" IS NULL AND "awaitingReview"=false`), execution.Scope.ApplicationID, execution.ProfileID).
		Scan(&appSections, &language, &tone, &posting, &frozen, &extracted, &match, &company, &location); err != nil {
		return DocumentProfile{}, err
	}
	// The prompt uses values captured at claim. Never certify those values
	// with a fingerprint taken from a newer application snapshot.
	if language != execution.Language || tone != execution.Tone || posting != execution.PostingText || company != execution.Company || location != execution.Location ||
		!bytes.Equal(frozen.Raw, execution.Frozen) || !bytes.Equal(extracted.Raw, execution.Extracted) || !bytes.Equal(match.Raw, execution.Match) {
		return DocumentProfile{}, ErrConflict
	}
	sections, ownSections := validSnapshotSectionLayoutJSON(appSections.Raw)
	if !ownSections {
		sections = own.ResumeSections
	}
	settings, err := s.loadSnapshotSettingsTx(ctx, tx)
	if err != nil {
		return DocumentProfile{}, err
	}
	result := DocumentProfile{
		Raw: raw, Sections: sections, OwnSections: ownSections, ThemeID: own.BaseThemeID,
		ProjectsLimit: 3, ItemsLimit: 5,
		DateFormat:  settingEnum(settings, "dateFormat", []string{"DAY_MONTH_YEAR", "MONTH_DAY_YEAR", "NUMERIC"}, "DAY_MONTH_YEAR"),
		DocLanguage: settingEnum(settings, "docLanguage", []string{"English", "Deutsch", "Nederlands", "Français", "Español"}, "English"),
	}
	var rawSettings jsonColumn
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT settings FROM "Profile" WHERE id=?`), execution.ProfileID).Scan(&rawSettings); err != nil {
		return DocumentProfile{}, err
	}
	var values map[string]json.RawMessage
	if rawSettings.Valid && json.Unmarshal(rawSettings.Raw, &values) == nil {
		result.ProjectsLimit = preferenceNumber(values, "projectsOnResume", 3)
		result.ItemsLimit = preferenceNumber(values, "sectionItemsOnResume", 5)
		var order string
		if json.Unmarshal(values["skillOrder"], &order) == nil {
			result.KeepSkillOrder = order == "manual"
		}
	}
	skillOrder := "relevance"
	if result.KeepSkillOrder {
		skillOrder = "manual"
	}
	preparingFacts, err := s.currentDocumentFacts(ctx, tx, execution.Scope.ApplicationID)
	if err != nil {
		return DocumentProfile{}, err
	}
	if !slices.Equal(preparingFacts, execution.Facts) {
		return DocumentProfile{}, ErrConflict
	}
	result.SectionsJSON, err = json.Marshal(sections)
	if err != nil {
		return DocumentProfile{}, err
	}
	result.LinkMode = sections.Links
	preferences := tailoringPreferences{Sections: sections, Theme: own.BaseThemeID, Projects: result.ProjectsLimit, Items: result.ItemsLimit, SkillOrder: skillOrder, DateFormat: result.DateFormat, DocLanguage: result.DocLanguage}
	fingerprint := struct {
		Profile     json.RawMessage      `json:"profile"`
		Facts       []string             `json:"facts"`
		Preferences tailoringPreferences `json:"preferences"`
		Language    string               `json:"language"`
		Tone        string               `json:"tone"`
	}{raw, preparingFacts, preferences, execution.Language, execution.Tone}
	digest, err := json.Marshal(fingerprint)
	if err != nil {
		return DocumentProfile{}, err
	}
	hash := sha256.Sum256(digest)
	result.Fingerprint = hex.EncodeToString(hash[:])
	return result, nil
}

// DocumentProfileSnapshot resolves the same effective profile used in the
// before-provider and final source comparisons, including presentation settings.
func (s *Store) DocumentProfileSnapshot(ctx context.Context, execution DocumentExecution) (DocumentProfile, error) {
	var result DocumentProfile
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		var err error
		result, err = s.documentProfileTx(ctx, tx, execution)
		return err
	})
	if err != nil {
		return DocumentProfile{}, fmt.Errorf("load document source: %w", err)
	}
	if len(result.Raw) == 0 {
		return DocumentProfile{}, fmt.Errorf("%w: invalid effective profile", ErrValidation)
	}
	return result, nil
}
