package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
)

func (s *Store) loadSnapshotProfileTx(
	ctx context.Context,
	transaction *sql.Tx,
	profileID string,
	headline string,
	summary string,
	settings snapshotProfileSettings,
) (snapshotProfile, error) {
	profile := snapshotProfile{}
	fields, err := s.loadSnapshotProfileFieldsTx(ctx, transaction)
	if err != nil {
		return profile, err
	}
	profile.Basics = snapshotBasicsFromFields(fields, headline, summary)
	profile.Skills, err = querySnapshotRows(
		ctx,
		s,
		transaction,
		"SELECT \"id\", \"name\", \"group\" FROM \"Skill\" WHERE \"profileId\" = ? ORDER BY \"sort\" ASC, \"createdAt\" ASC",
		[]any{profileID},
		func(row rowScanner) (snapshotSkill, error) {
			var skill snapshotSkill
			err := row.Scan(&skill.ID, &skill.Name, &skill.Group)
			return skill, err
		},
	)
	if err != nil {
		return profile, fmt.Errorf("load snapshot skills: %w", err)
	}
	profile.Languages, err = querySnapshotRows(
		ctx,
		s,
		transaction,
		"SELECT \"id\", \"name\", \"level\" FROM \"Language\" ORDER BY \"sort\" ASC, \"createdAt\" ASC",
		nil,
		func(row rowScanner) (snapshotLanguage, error) {
			var language snapshotLanguage
			err := row.Scan(&language.ID, &language.Name, &language.Level)
			return language, err
		},
	)
	if err != nil {
		return profile, fmt.Errorf("load snapshot languages: %w", err)
	}
	profile.Experience, err = s.loadSnapshotExperienceTx(ctx, transaction, profileID)
	if err != nil {
		return profile, err
	}
	sort.SliceStable(profile.Experience, func(i, j int) bool {
		a := profile.Experience[i]
		b := profile.Experience[j]
		return snapshotEntryLess(a.snapshotDateSpan, b.snapshotDateSpan, a.Sort, b.Sort, settings.ExperienceOrder)
	})
	profile.Projects, err = s.loadSnapshotProjectsTx(ctx, transaction, profileID)
	if err != nil {
		return profile, err
	}
	sort.SliceStable(profile.Projects, func(i, j int) bool {
		a := profile.Projects[i]
		b := profile.Projects[j]
		return snapshotEntryLess(a.snapshotDateSpan, b.snapshotDateSpan, a.Sort, b.Sort, settings.ProjectOrder)
	})
	profile.Education, err = s.loadSnapshotEducationTx(ctx, transaction, profileID)
	if err != nil {
		return profile, err
	}
	sort.SliceStable(profile.Education, func(i, j int) bool {
		a := profile.Education[i]
		b := profile.Education[j]
		return snapshotEntryLess(a.snapshotDateSpan, b.snapshotDateSpan, a.Sort, b.Sort, settings.EducationOrder)
	})
	profile.Certifications, err = s.loadSnapshotCertificationsTx(ctx, transaction, profileID)
	if err != nil {
		return profile, err
	}
	profile.Publications, err = s.loadSnapshotPublicationsTx(ctx, transaction, profileID)
	if err != nil {
		return profile, err
	}
	profile.References, err = s.loadSnapshotReferencesTx(ctx, transaction, profileID)
	if err != nil {
		return profile, err
	}
	profile.CustomSections, err = s.loadSnapshotCustomSectionsTx(ctx, transaction, profileID)
	if err != nil {
		return profile, err
	}
	profile.Facts, err = querySnapshotRows(
		ctx,
		s,
		transaction,
		"SELECT \"id\", \"text\" FROM \"Fact\" WHERE \"applicationId\" IS NULL ORDER BY \"sort\" ASC, \"createdAt\" ASC",
		nil,
		func(row rowScanner) (snapshotFact, error) {
			var fact snapshotFact
			err := row.Scan(&fact.ID, &fact.Text)
			return fact, err
		},
	)
	if err != nil {
		return profile, fmt.Errorf("load snapshot facts: %w", err)
	}
	normalizeSnapshotProfile(&profile)
	return profile, nil
}

func (s *Store) loadSnapshotProfileFieldsTx(ctx context.Context, transaction *sql.Tx) (map[string]string, error) {
	type fieldRow struct {
		Key   string
		Value string
	}
	rows, err := querySnapshotRows(ctx, s, transaction, `SELECT "key", "value" FROM "ProfileField" WHERE "key" <> 'photo'`, nil, func(row rowScanner) (fieldRow, error) {
		var field fieldRow
		err := row.Scan(&field.Key, &field.Value)
		return field, err
	})
	if err != nil {
		return nil, fmt.Errorf("load snapshot profile fields: %w", err)
	}
	fields := make(map[string]string, len(rows))
	for _, row := range rows {
		fields[row.Key] = row.Value
	}
	return fields, nil
}

func snapshotBasicsFromFields(fields map[string]string, headline, summary string) snapshotBasics {
	basics := snapshotBasics{
		Name:     fields["name"],
		Headline: headline,
		Email:    fields["email"],
		Phone:    fields["phone"],
		DOB:      fields["dob"],
		Address:  fields["address"],
		City:     fields["city"],
		Country:  fields["country"],
		Summary:  summary,
		ShowAge:  fields["showAge"] == "true",
		Links:    []snapshotLink{},
	}
	rawLinks := make(map[string]json.RawMessage, 3)
	if value, ok := fields["links"]; ok {
		rawLinks["links"] = json.RawMessage(value)
	}
	for _, key := range []string{"website", "linkedin"} {
		if value, ok := fields[key]; ok {
			encoded, _ := json.Marshal(value)
			rawLinks[key] = encoded
		}
	}
	basics.Links = snapshotLinksFromJSON(rawLinks)
	return basics
}

func (s *Store) loadSnapshotExperienceTx(ctx context.Context, transaction *sql.Tx, profileID string) ([]snapshotExperience, error) {
	entries, err := querySnapshotRows(
		ctx,
		s,
		transaction,
		"SELECT \"id\", \"role\", \"company\", \"location\", \"descriptor\", \"volunteering\", \"startYear\", \"startMonth\", \"endYear\", \"endMonth\", \"current\", \"bullets\", \"sort\" FROM \"Experience\" WHERE \"profileId\" = ?",
		[]any{profileID},
		func(row rowScanner) (snapshotExperience, error) {
			var entry snapshotExperience
			var volunteering flexibleBool
			var current flexibleBool
			var startYear sql.NullInt64
			var startMonth sql.NullInt64
			var endYear sql.NullInt64
			var endMonth sql.NullInt64
			err := row.Scan(
				&entry.ID,
				&entry.Role,
				&entry.Company,
				&entry.Location,
				&entry.Descriptor,
				&volunteering,
				&startYear,
				&startMonth,
				&endYear,
				&endMonth,
				&current,
				&entry.Bullets,
				&entry.Sort,
			)
			entry.Volunteering = volunteering.Value
			entry.Current = current.Value
			entry.StartYear = snapshotNumber(startYear)
			entry.StartMonth = snapshotNumber(startMonth)
			entry.EndYear = snapshotNumber(endYear)
			entry.EndMonth = snapshotNumber(endMonth)
			entry.SkillIDs = []string{}
			return entry, err
		},
	)
	if err != nil {
		return nil, fmt.Errorf("load snapshot experience: %w", err)
	}
	if err := s.attachSnapshotExperienceSkillsTx(ctx, transaction, profileID, entries); err != nil {
		return nil, err
	}
	return entries, nil
}

func (s *Store) attachSnapshotExperienceSkillsTx(ctx context.Context, transaction *sql.Tx, profileID string, entries []snapshotExperience) error {
	type linkRow struct {
		ExperienceID string
		SkillID      string
	}
	links, err := querySnapshotRows(
		ctx,
		s,
		transaction,
		"SELECT \"experienceId\", \"skillId\" FROM \"ExperienceSkill\" WHERE \"experienceId\" IN (SELECT \"id\" FROM \"Experience\" WHERE \"profileId\" = ?)",
		[]any{profileID},
		func(row rowScanner) (linkRow, error) {
			var link linkRow
			err := row.Scan(&link.ExperienceID, &link.SkillID)
			return link, err
		},
	)
	if err != nil {
		return fmt.Errorf("load snapshot experience skills: %w", err)
	}
	indices := make(map[string]int, len(entries))
	for index := range entries {
		indices[entries[index].ID] = index
	}
	for _, link := range links {
		if index, ok := indices[link.ExperienceID]; ok {
			entries[index].SkillIDs = append(entries[index].SkillIDs, link.SkillID)
		}
	}
	return nil
}

func (s *Store) loadSnapshotProjectsTx(ctx context.Context, transaction *sql.Tx, profileID string) ([]snapshotProject, error) {
	entries, err := querySnapshotRows(
		ctx,
		s,
		transaction,
		"SELECT \"id\", \"name\", \"link\", \"startYear\", \"startMonth\", \"endYear\", \"endMonth\", \"current\", \"bullets\", \"sort\" FROM \"Project\" WHERE \"profileId\" = ?",
		[]any{profileID},
		func(row rowScanner) (snapshotProject, error) {
			var entry snapshotProject
			var current flexibleBool
			var startYear sql.NullInt64
			var startMonth sql.NullInt64
			var endYear sql.NullInt64
			var endMonth sql.NullInt64
			err := row.Scan(
				&entry.ID,
				&entry.Name,
				&entry.Link,
				&startYear,
				&startMonth,
				&endYear,
				&endMonth,
				&current,
				&entry.Bullets,
				&entry.Sort,
			)
			entry.Current = current.Value
			entry.StartYear = snapshotNumber(startYear)
			entry.StartMonth = snapshotNumber(startMonth)
			entry.EndYear = snapshotNumber(endYear)
			entry.EndMonth = snapshotNumber(endMonth)
			entry.SkillIDs = []string{}
			return entry, err
		},
	)
	if err != nil {
		return nil, fmt.Errorf("load snapshot projects: %w", err)
	}
	if err := s.attachSnapshotProjectSkillsTx(ctx, transaction, profileID, entries); err != nil {
		return nil, err
	}
	return entries, nil
}

func (s *Store) attachSnapshotProjectSkillsTx(ctx context.Context, transaction *sql.Tx, profileID string, entries []snapshotProject) error {
	type linkRow struct {
		ProjectID string
		SkillID   string
	}
	links, err := querySnapshotRows(
		ctx,
		s,
		transaction,
		"SELECT \"projectId\", \"skillId\" FROM \"ProjectSkill\" WHERE \"projectId\" IN (SELECT \"id\" FROM \"Project\" WHERE \"profileId\" = ?)",
		[]any{profileID},
		func(row rowScanner) (linkRow, error) {
			var link linkRow
			err := row.Scan(&link.ProjectID, &link.SkillID)
			return link, err
		},
	)
	if err != nil {
		return fmt.Errorf("load snapshot project skills: %w", err)
	}
	indices := make(map[string]int, len(entries))
	for index := range entries {
		indices[entries[index].ID] = index
	}
	for _, link := range links {
		if index, ok := indices[link.ProjectID]; ok {
			entries[index].SkillIDs = append(entries[index].SkillIDs, link.SkillID)
		}
	}
	return nil
}

func (s *Store) loadSnapshotEducationTx(ctx context.Context, transaction *sql.Tx, profileID string) ([]snapshotEducation, error) {
	entries, err := querySnapshotRows(
		ctx,
		s,
		transaction,
		"SELECT \"id\", \"degree\", \"school\", \"startYear\", \"startMonth\", \"endYear\", \"endMonth\", \"current\", \"notes\", \"sort\" FROM \"Education\" WHERE \"profileId\" = ?",
		[]any{profileID},
		func(row rowScanner) (snapshotEducation, error) {
			var entry snapshotEducation
			var current flexibleBool
			var startYear sql.NullInt64
			var startMonth sql.NullInt64
			var endYear sql.NullInt64
			var endMonth sql.NullInt64
			err := row.Scan(
				&entry.ID,
				&entry.Degree,
				&entry.School,
				&startYear,
				&startMonth,
				&endYear,
				&endMonth,
				&current,
				&entry.Notes,
				&entry.Sort,
			)
			entry.Current = current.Value
			entry.StartYear = snapshotNumber(startYear)
			entry.StartMonth = snapshotNumber(startMonth)
			entry.EndYear = snapshotNumber(endYear)
			entry.EndMonth = snapshotNumber(endMonth)
			return entry, err
		},
	)
	if err != nil {
		return nil, fmt.Errorf("load snapshot education: %w", err)
	}
	return entries, nil
}

func (s *Store) loadSnapshotCertificationsTx(ctx context.Context, transaction *sql.Tx, profileID string) ([]snapshotCertification, error) {
	entries, err := querySnapshotRows(
		ctx,
		s,
		transaction,
		"SELECT \"id\", \"name\", \"issuer\", \"year\", \"month\", \"expiryYear\", \"expiryMonth\", \"credentialId\", \"link\", \"onResumes\" FROM \"Certification\" WHERE \"profileId\" = ? ORDER BY \"sort\" ASC, \"createdAt\" ASC",
		[]any{profileID},
		func(row rowScanner) (snapshotCertification, error) {
			var entry snapshotCertification
			var year sql.NullInt64
			var month sql.NullInt64
			var expiryYear sql.NullInt64
			var expiryMonth sql.NullInt64
			var onResumes flexibleBool
			err := row.Scan(
				&entry.ID,
				&entry.Name,
				&entry.Issuer,
				&year,
				&month,
				&expiryYear,
				&expiryMonth,
				&entry.CredentialID,
				&entry.Link,
				&onResumes,
			)
			entry.Year = snapshotNumber(year)
			entry.Month = snapshotNumber(month)
			entry.ExpiryYear = snapshotNumber(expiryYear)
			entry.ExpiryMonth = snapshotNumber(expiryMonth)
			entry.OnResumes = onResumes.Value
			return entry, err
		},
	)
	if err != nil {
		return nil, fmt.Errorf("load snapshot certifications: %w", err)
	}
	return entries, nil
}

func (s *Store) loadSnapshotPublicationsTx(ctx context.Context, transaction *sql.Tx, profileID string) ([]snapshotPublication, error) {
	entries, err := querySnapshotRows(
		ctx,
		s,
		transaction,
		"SELECT \"id\", \"citation\", \"link\", \"onResumes\" FROM \"Publication\" WHERE \"profileId\" = ? ORDER BY \"sort\" ASC, \"createdAt\" ASC",
		[]any{profileID},
		func(row rowScanner) (snapshotPublication, error) {
			var entry snapshotPublication
			var onResumes flexibleBool
			err := row.Scan(&entry.ID, &entry.Citation, &entry.Link, &onResumes)
			entry.OnResumes = onResumes.Value
			return entry, err
		},
	)
	if err != nil {
		return nil, fmt.Errorf("load snapshot publications: %w", err)
	}
	return entries, nil
}

func (s *Store) loadSnapshotReferencesTx(ctx context.Context, transaction *sql.Tx, profileID string) ([]snapshotReference, error) {
	entries, err := querySnapshotRows(
		ctx,
		s,
		transaction,
		"SELECT \"id\", \"name\", \"relation\", \"company\", \"email\", \"phone\" FROM \"Reference\" WHERE \"profileId\" = ? ORDER BY \"sort\" ASC, \"createdAt\" ASC",
		[]any{profileID},
		func(row rowScanner) (snapshotReference, error) {
			var entry snapshotReference
			err := row.Scan(&entry.ID, &entry.Name, &entry.Relation, &entry.Company, &entry.Email, &entry.Phone)
			return entry, err
		},
	)
	if err != nil {
		return nil, fmt.Errorf("load snapshot references: %w", err)
	}
	return entries, nil
}

func (s *Store) loadSnapshotCustomSectionsTx(ctx context.Context, transaction *sql.Tx, profileID string) ([]snapshotCustomSection, error) {
	sections, err := querySnapshotRows(
		ctx,
		s,
		transaction,
		"SELECT \"id\", \"title\", \"format\", \"countsAs\" FROM \"CustomSection\" WHERE \"profileId\" = ? ORDER BY \"createdAt\" ASC",
		[]any{profileID},
		func(row rowScanner) (snapshotCustomSection, error) {
			var section snapshotCustomSection
			err := row.Scan(&section.ID, &section.Title, &section.Format, &section.CountsAs)
			section.Items = []snapshotCustomItem{}
			return section, err
		},
	)
	if err != nil {
		return nil, fmt.Errorf("load snapshot custom sections: %w", err)
	}
	for index := range sections {
		items, err := querySnapshotRows(
			ctx,
			s,
			transaction,
			"SELECT \"id\", \"title\", \"subtitle\", \"startYear\", \"startMonth\", \"endYear\", \"endMonth\", \"current\", \"details\", \"link\", \"onResumes\" FROM \"CustomItem\" WHERE \"sectionId\" = ? ORDER BY \"sort\" ASC, \"createdAt\" ASC",
			[]any{sections[index].ID},
			func(row rowScanner) (snapshotCustomItem, error) {
				var item snapshotCustomItem
				var current flexibleBool
				var onResumes flexibleBool
				var startYear sql.NullInt64
				var startMonth sql.NullInt64
				var endYear sql.NullInt64
				var endMonth sql.NullInt64
				err := row.Scan(
					&item.ID,
					&item.Title,
					&item.Subtitle,
					&startYear,
					&startMonth,
					&endYear,
					&endMonth,
					&current,
					&item.Details,
					&item.Link,
					&onResumes,
				)
				item.Current = current.Value
				item.OnResumes = onResumes.Value
				item.StartYear = snapshotNumber(startYear)
				item.StartMonth = snapshotNumber(startMonth)
				item.EndYear = snapshotNumber(endYear)
				item.EndMonth = snapshotNumber(endMonth)
				return item, err
			},
		)
		if err != nil {
			return nil, fmt.Errorf("load snapshot custom section items: %w", err)
		}
		sections[index].Items = items
	}
	return sections, nil
}
