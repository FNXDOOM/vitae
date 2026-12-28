package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

func (s *Store) guardTranslation(ctx context.Context, tx *sql.Tx, execution TranslationExecution, final bool) error {
	if strings.HasPrefix(execution.TokenID, "web_") || execution.SourceID == execution.CopyID {
		return ErrUnauthorized
	}
	if err := s.requireWritableToken(ctx, tx, execution.TokenID, time.Now().UTC()); err != nil {
		return err
	}
	var bound int
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT 1 FROM "GoProfileTranslation" t
		JOIN "MobileRequest" m ON m.key=t."requestKey" AND m."tokenId"=t."tokenId" AND m.operation=t.operation AND m."resourceId"=t."copyId"
		WHERE t.id=? AND t."tokenId"=? AND t."sourceId"=? AND t."copyId"=? AND t.language=? AND t.source=?`),
		execution.ID, execution.TokenID, execution.SourceID, execution.CopyID, execution.Language, string(execution.Source)).Scan(&bound); err != nil {
		return notFoundOrWrap("translation receipt", err)
	}
	if s.dialect == DialectPostgres {
		lock := `LOCK TABLE "Profile","Skill","Experience","ExperienceSkill","Project","ProjectSkill","Education","Certification","Publication","Reference","CustomSection","CustomItem","ProfileField","Language","Fact" IN SHARE MODE`
		if final {
			lock += " NOWAIT"
		}
		if _, err := tx.ExecContext(ctx, lock); err != nil {
			return err
		}
	}
	sourceState, err := s.managementStateExcluding(ctx, tx, execution.SourceID, execution.CopyID)
	if err != nil {
		return ErrConflict
	}
	if sourceState.Revision != execution.SourceRevision {
		return ErrConflict
	}
	copyState, err := s.managementState(ctx, tx, execution.CopyID)
	if err != nil {
		return ErrConflict
	}
	if copyState.Revision != execution.CopyRevision {
		return ErrConflict
	}
	sharedRevision, err := s.translationSharedRevision(ctx, tx)
	if err != nil || sharedRevision != execution.SharedRevision {
		return ErrConflict
	}
	return nil
}

// ReserveProfileTranslation is both the final preparation/source guard and
// the durable boundary before constructing any provider transport.
func (s *Store) ReserveProfileTranslation(ctx context.Context, execution TranslationExecution) error {
	if execution.ProviderStarted {
		return ErrConflict
	}
	return s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		if err := s.guardTranslation(ctx, tx, execution, false); err != nil {
			return err
		}
		return oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "GoProfileTranslation"
			SET phase='PROVIDER_STARTED',"providerStarted"=TRUE,"updatedAt"=?
			WHERE id=? AND "copyId"=? AND "sourceId"=? AND "tokenId"=? AND phase='PREPARING' AND "providerStarted"=FALSE`),
			timestampArg(s.dialect, time.Now().UTC()), execution.ID, execution.CopyID, execution.SourceID, execution.TokenID))
	})
}

func (s *Store) CompleteProfileTranslation(ctx context.Context, execution TranslationExecution, answer TranslatableProfile) error {
	if !execution.ProviderStarted {
		return ErrConflict
	}
	source, _, err := DecodeProfileTranslationSource(execution.Source)
	if err != nil || !sameTranslationIDs(source, answer) {
		return ErrValidation
	}
	return s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		var phase string
		if err := s.queryState(ctx, tx, execution).Scan(&phase); err != nil {
			return err
		}
		if phase != "PROVIDER_STARTED" {
			return ErrConflict
		}
		if err := s.guardTranslation(ctx, tx, execution, true); err != nil {
			return err
		}
		if err := s.writeProfileTranslation(ctx, tx, execution.CopyID, execution.SourceID, answer); err != nil {
			return err
		}
		if canonical := CanonicalProfileLanguage(execution.Language); canonical != "" {
			preferences, err := s.profilePreferences(ctx, tx, execution.CopyID)
			if err != nil {
				return err
			}
			languageJSON, err := json.Marshal(canonical)
			if err != nil {
				return err
			}
			preferences.settings["resumeLanguage"] = languageJSON
			if err := s.savePreferences(ctx, tx, execution.CopyID, preferences, time.Now().UTC()); err != nil {
				return err
			}
		}
		if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "GoProfileTranslation" SET phase='COMMITTED',"updatedAt"=?
			WHERE id=? AND "copyId"=? AND phase='PROVIDER_STARTED'`), timestampArg(s.dialect, time.Now().UTC()), execution.ID, execution.CopyID)); err != nil {
			return err
		}
		return oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "GoProfileTranslation" SET phase='SUCCEEDED',source='{}',"finishedAt"=?,"updatedAt"=?
			WHERE id=? AND "copyId"=? AND phase='COMMITTED'`), timestampArg(s.dialect, time.Now().UTC()), timestampArg(s.dialect, time.Now().UTC()), execution.ID, execution.CopyID))
	})
}

// A translation may change text only. Reject a missing, duplicated, moved or
// foreign ID before applying any fields, including nested custom items.
func sameTranslationIDs(source, answer TranslatableProfile) bool {
	if len(source.Skills) != len(answer.Skills) || len(source.Experience) != len(answer.Experience) ||
		len(source.Projects) != len(answer.Projects) || len(source.Education) != len(answer.Education) ||
		len(source.CustomSections) != len(answer.CustomSections) {
		return false
	}
	for i, row := range source.Skills {
		if answer.Skills[i].ID != row.ID {
			return false
		}
	}
	for i, row := range source.Experience {
		if answer.Experience[i].ID != row.ID {
			return false
		}
	}
	for i, row := range source.Projects {
		if answer.Projects[i].ID != row.ID {
			return false
		}
	}
	for i, row := range source.Education {
		if answer.Education[i].ID != row.ID {
			return false
		}
	}
	for i, section := range source.CustomSections {
		got := answer.CustomSections[i]
		if got.ID != section.ID || len(got.Items) != len(section.Items) {
			return false
		}
		for j, item := range section.Items {
			if got.Items[j].ID != item.ID {
				return false
			}
		}
	}
	return true
}

func (s *Store) queryState(ctx context.Context, tx *sql.Tx, execution TranslationExecution) *sql.Row {
	return tx.QueryRowContext(ctx, s.rebind(`SELECT phase FROM "GoProfileTranslation" WHERE id=? AND "copyId"=? AND "sourceId"=? AND "tokenId"=? AND "providerStarted"=TRUE`),
		execution.ID, execution.CopyID, execution.SourceID, execution.TokenID)
}

func (s *Store) writeProfileTranslation(ctx context.Context, tx *sql.Tx, profileID, sourceID string, translated TranslatableProfile) error {
	if profileID == "" || sourceID == "" || sourceID == profileID {
		return ErrValidation
	}
	if _, err := tx.ExecContext(ctx, s.rebind(`UPDATE "Profile" SET headline=?,summary=?,"updatedAt"=? WHERE id=?`), translated.Headline, translated.Summary, timestampArg(s.dialect, time.Now().UTC()), profileID); err != nil {
		return err
	}
	if err := s.translateProfileSkills(ctx, tx, profileID, translated.Skills); err != nil {
		return err
	}
	for _, row := range translated.Experience {
		if !validStoredID(row.ID, 100) {
			return ErrValidation
		}
		if _, err := tx.ExecContext(ctx, s.rebind(`UPDATE "Experience" SET role=?,location=?,descriptor=?,bullets=?,"updatedAt"=? WHERE id=? AND "profileId"=?`), row.Role, row.Location, row.Descriptor, row.Bullets, timestampArg(s.dialect, time.Now().UTC()), row.ID, profileID); err != nil {
			return err
		}
	}
	for _, row := range translated.Projects {
		if !validStoredID(row.ID, 100) {
			return ErrValidation
		}
		if _, err := tx.ExecContext(ctx, s.rebind(`UPDATE "Project" SET bullets=?,"updatedAt"=? WHERE id=? AND "profileId"=?`), row.Bullets, timestampArg(s.dialect, time.Now().UTC()), row.ID, profileID); err != nil {
			return err
		}
	}
	for _, row := range translated.Education {
		if !validStoredID(row.ID, 100) {
			return ErrValidation
		}
		if _, err := tx.ExecContext(ctx, s.rebind(`UPDATE "Education" SET degree=?,notes=?,"updatedAt"=? WHERE id=? AND "profileId"=?`), row.Degree, row.Notes, timestampArg(s.dialect, time.Now().UTC()), row.ID, profileID); err != nil {
			return err
		}
	}
	return s.translateCustomSections(ctx, tx, profileID, translated.CustomSections)
}

func (s *Store) translateProfileSkills(ctx context.Context, tx *sql.Tx, profileID string, skills []TranslatableSkill) error {
	rows, err := tx.QueryContext(ctx, s.rebind(`SELECT id,name FROM "Skill" WHERE "profileId"=?`), profileID)
	if err != nil {
		return err
	}
	taken := map[string]bool{}
	if err := scanRows(rows, func(row *sql.Rows) error {
		var id, name string
		if err := row.Scan(&id, &name); err != nil {
			return err
		}
		taken[lowerText(name)] = true
		return nil
	}); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, row := range skills {
		if !validStoredID(row.ID, 100) || seen[row.ID] {
			return ErrValidation
		}
		seen[row.ID] = true
		var current string
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT name FROM "Skill" WHERE id=? AND "profileId"=?`), row.ID, profileID).Scan(&current); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			return err
		}
		proposed := documentTrim(row.Name)
		rename := proposed != "" && !taken[lowerText(proposed)]
		if rename {
			delete(taken, lowerText(current))
			taken[lowerText(proposed)] = true
			if _, err := tx.ExecContext(ctx, s.rebind(`UPDATE "Skill" SET name=?,"group"=? WHERE id=? AND "profileId"=?`), proposed, row.Group, row.ID, profileID); err != nil {
				return err
			}
		} else if _, err := tx.ExecContext(ctx, s.rebind(`UPDATE "Skill" SET "group"=? WHERE id=? AND "profileId"=?`), row.Group, row.ID, profileID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) translateCustomSections(ctx context.Context, tx *sql.Tx, profileID string, sections []TranslatableSection) error {
	seen := map[string]bool{}
	for _, section := range sections {
		if !validStoredID(section.ID, 100) || seen[section.ID] {
			return ErrValidation
		}
		seen[section.ID] = true
		if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "CustomSection" SET title=? WHERE id=? AND "profileId"=?`), section.Title, section.ID, profileID)); err != nil {
			return err
		}
		items := map[string]bool{}
		for _, item := range section.Items {
			if !validStoredID(item.ID, 100) || items[item.ID] {
				return ErrValidation
			}
			items[item.ID] = true
			if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "CustomItem" SET title=?,subtitle=?,details=?,"updatedAt"=? WHERE id=? AND "sectionId"=? AND EXISTS (SELECT 1 FROM "CustomSection" WHERE id=? AND "profileId"=?)`), item.Title, item.Subtitle, item.Details, timestampArg(s.dialect, time.Now().UTC()), item.ID, section.ID, section.ID, profileID)); err != nil {
				return err
			}
		}
	}
	return nil
}

func CanonicalProfileLanguage(language string) string {
	requested := lowerText(documentTrim(language))
	candidates := []string{"English", "Dutch", "German", "French", "Spanish", "Italian",
		"Portuguese", "Polish", "Swedish", "Danish", "Norwegian", "Finnish", "Czech", "Greek", "Turkish",
		"Arabic", "Persian", "Hindi", "Chinese (Simplified)", "Japanese", "Korean", "Farsi", "Hebrew", "Urdu", "Pashto", "Dari", "Kurdish (Sorani)", "Sindhi", "Uyghur", "Yiddish", "Dhivehi"}
	for _, value := range candidates {
		if requested != "" && lowerText(value) == requested {
			return value
		}
	}
	return ""
}

func lowerText(value string) string { return strings.ToLower(value) }
