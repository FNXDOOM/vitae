package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// The snapshot types mirror frozenCopySchema in src/lib/frozen-copy.ts. The
// photo is deliberately absent: sent applications keep using the live photo.
type snapshotProfile struct {
	Basics         snapshotBasics          `json:"basics"`
	Skills         []snapshotSkill         `json:"skills"`
	Languages      []snapshotLanguage      `json:"languages"`
	Experience     []snapshotExperience    `json:"experience"`
	Projects       []snapshotProject       `json:"projects"`
	Education      []snapshotEducation     `json:"education"`
	Certifications []snapshotCertification `json:"certifications"`
	Publications   []snapshotPublication   `json:"publications"`
	References     []snapshotReference     `json:"references"`
	CustomSections []snapshotCustomSection `json:"customSections"`
	Facts          []snapshotFact          `json:"facts"`
}

type snapshotBasics struct {
	Name     string         `json:"name"`
	Headline string         `json:"headline"`
	Email    string         `json:"email"`
	Phone    string         `json:"phone"`
	DOB      string         `json:"dob"`
	Address  string         `json:"address"`
	City     string         `json:"city"`
	Country  string         `json:"country"`
	Summary  string         `json:"summary"`
	ShowAge  bool           `json:"showAge"`
	Links    []snapshotLink `json:"links"`
}

type snapshotLink struct {
	Label      string `json:"label"`
	URL        string `json:"url"`
	labelUnits []uint16
	urlUnits   []uint16
	skip       bool
}

type snapshotSkill struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Group string `json:"group"`
}

type snapshotLanguage struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Level string `json:"level"`
}

type snapshotDateSpan struct {
	StartYear  *float64 `json:"startYear"`
	StartMonth *float64 `json:"startMonth"`
	EndYear    *float64 `json:"endYear"`
	EndMonth   *float64 `json:"endMonth"`
	Current    bool     `json:"current"`
}

type snapshotExperience struct {
	ID           string `json:"id"`
	Role         string `json:"role"`
	Company      string `json:"company"`
	Location     string `json:"location"`
	Descriptor   string `json:"descriptor"`
	Volunteering bool   `json:"volunteering"`
	Bullets      string `json:"bullets"`
	snapshotDateSpan
	SkillIDs []string `json:"skillIds"`
	Sort     int      `json:"-"`
}

type snapshotProject struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Link    string `json:"link"`
	Bullets string `json:"bullets"`
	snapshotDateSpan
	SkillIDs []string `json:"skillIds"`
	Sort     int      `json:"-"`
}

type snapshotEducation struct {
	ID     string `json:"id"`
	Degree string `json:"degree"`
	School string `json:"school"`
	Notes  string `json:"notes"`
	snapshotDateSpan
	Sort int `json:"-"`
}

type snapshotCertification struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Issuer       string   `json:"issuer"`
	Year         *float64 `json:"year"`
	Month        *float64 `json:"month"`
	ExpiryYear   *float64 `json:"expiryYear"`
	ExpiryMonth  *float64 `json:"expiryMonth"`
	CredentialID string   `json:"credentialId"`
	Link         string   `json:"link"`
	OnResumes    bool     `json:"onResumes"`
}

type snapshotPublication struct {
	ID        string `json:"id"`
	Citation  string `json:"citation"`
	Link      string `json:"link"`
	OnResumes bool   `json:"onResumes"`
}

type snapshotReference struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Relation string `json:"relation"`
	Company  string `json:"company"`
	Email    string `json:"email"`
	Phone    string `json:"phone"`
}

type snapshotCustomSection struct {
	ID       string               `json:"id"`
	Title    string               `json:"title"`
	Format   string               `json:"format"`
	CountsAs string               `json:"countsAs"`
	Items    []snapshotCustomItem `json:"items"`
}

type snapshotCustomItem struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Subtitle  string `json:"subtitle"`
	Details   string `json:"details"`
	Link      string `json:"link"`
	OnResumes bool   `json:"onResumes"`
	snapshotDateSpan
}

type snapshotFact struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type snapshotTheme struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	BuiltIn        bool   `json:"builtIn"`
	HeadFont       string `json:"headFont"`
	BodyFont       string `json:"bodyFont"`
	Accent         string `json:"accent"`
	Layout         string `json:"layout"`
	Align          string `json:"align"`
	HeadingStyle   string `json:"headingStyle"`
	Density        string `json:"density"`
	HeaderStyle    string `json:"headerStyle"`
	SidebarStyle   string `json:"sidebarStyle"`
	DateStyle      string `json:"dateStyle"`
	PhotoShape     string `json:"photoShape"`
	PhotoPosition  string `json:"photoPosition"`
	PhotoSize      string `json:"photoSize"`
	Highlight      string `json:"highlight"`
	PageStyle      string `json:"pageStyle"`
	NameStyle      string `json:"nameStyle"`
	LanguageStyle  string `json:"languageStyle"`
	EdgeBar        bool   `json:"edgeBar"`
	VerticalWord   bool   `json:"verticalWord"`
	Word           string `json:"word"`
	Glow           bool   `json:"glow"`
	QuoteMark      bool   `json:"quoteMark"`
	ScriptHeadline bool   `json:"scriptHeadline"`
	KeepsLayout    bool   `json:"keepsLayout"`
}

type snapshotThemes struct {
	Resume      *snapshotTheme `json:"RESUME"`
	CoverLetter *snapshotTheme `json:"COVER_LETTER"`
}

type snapshotCopy struct {
	Profile           snapshotProfile `json:"profile"`
	Edited            []string        `json:"edited"`
	Added             []string        `json:"added"`
	Themes            snapshotThemes  `json:"themes"`
	Paper             string          `json:"paper"`
	DateFormat        string          `json:"dateFormat"`
	IncludeReferences bool            `json:"includeReferences"`
	EntrySkills       bool            `json:"entrySkills"`
	FollowedBase      bool            `json:"followedBase"`
}

type snapshotSectionLayout struct {
	Order          []string             `json:"order"`
	Off            []string             `json:"off"`
	WithReferences *bool                `json:"withReferences,omitempty"`
	Titles         *map[string]string   `json:"titles,omitempty"`
	Links          string               `json:"links,omitempty"`
	EntrySkills    *bool                `json:"entrySkills,omitempty"`
	SkillsOf       *map[string][]string `json:"skillsOf,omitempty"`
}

type snapshotProfileSettings struct {
	BaseThemeID     string
	ResumeLanguage  string
	FitBaseResume   bool
	ResumeSections  snapshotSectionLayout
	ExperienceOrder string
	ProjectOrder    string
	EducationOrder  string
}

var builtInSectionOrder = []string{
	"summary",
	"experience",
	"volunteering",
	"projects",
	"education",
	"certifications",
	"publications",
	"references",
	"skills",
	"languages",
}

func defaultSnapshotSectionLayout() snapshotSectionLayout {
	return snapshotSectionLayout{
		Order: append([]string(nil), builtInSectionOrder...),
		Off:   []string{},
	}
}

func defaultSnapshotProfileSettings() snapshotProfileSettings {
	return snapshotProfileSettings{
		BaseThemeID:     "editorial",
		ResumeSections:  defaultSnapshotSectionLayout(),
		ExperienceOrder: "date",
		ProjectOrder:    "date",
		EducationOrder:  "date",
	}
}

func parseSnapshotProfileSettings(raw jsonColumn) snapshotProfileSettings {
	settings := defaultSnapshotProfileSettings()
	if !raw.Valid {
		return settings
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw.Raw, &values); err != nil {
		return settings
	}
	text := func(key string) (string, bool) {
		value, ok := values[key]
		if !ok {
			return "", false
		}
		var parsed string
		if err := json.Unmarshal(value, &parsed); err != nil {
			return "", false
		}
		return parsed, true
	}
	if value, ok := text("baseThemeId"); ok {
		settings.BaseThemeID = value
	}
	settings.ResumeLanguage, _ = text("resumeLanguage")
	if value, ok := text("fitBaseResume"); ok {
		settings.FitBaseResume = settingFlag(map[string]string{"fitBaseResume": value}, "fitBaseResume", false)
	}
	if value, ok := text("resumeSections"); ok {
		if layout, err := parseSnapshotSectionLayout([]byte(value)); err == nil {
			settings.ResumeSections = layout
		}
	}
	if value, ok := text("experienceOrder"); ok && (value == "date" || value == "manual") {
		settings.ExperienceOrder = value
	}
	if value, ok := text("projectOrder"); ok && (value == "date" || value == "manual") {
		settings.ProjectOrder = value
	}
	if value, ok := text("educationOrder"); ok && (value == "date" || value == "manual") {
		settings.EducationOrder = value
	}
	return settings
}

func parseSnapshotSectionLayout(data []byte) (snapshotSectionLayout, error) {
	layout, ok := validSnapshotSectionLayoutJSON(data)
	if !ok {
		return snapshotSectionLayout{}, fmt.Errorf("invalid section layout")
	}
	return layout, nil
}

func editorialSnapshotTheme() snapshotTheme {
	return snapshotTheme{
		ID:             "editorial",
		Name:           "Editorial",
		BuiltIn:        true,
		HeadFont:       "NEWSREADER",
		BodyFont:       "GEIST",
		Accent:         "#7a3b2e",
		Layout:         "SINGLE",
		Align:          "LEFT",
		HeadingStyle:   "PLAIN",
		Density:        "REGULAR",
		HeaderStyle:    "PLAIN",
		SidebarStyle:   "PLAIN",
		DateStyle:      "INLINE",
		PhotoShape:     "CIRCLE",
		PhotoPosition:  "HEADER_END",
		PhotoSize:      "REGULAR",
		Highlight:      "",
		PageStyle:      "WHITE",
		NameStyle:      "REGULAR",
		LanguageStyle:  "WORDS",
		EdgeBar:        false,
		VerticalWord:   false,
		Word:           "",
		Glow:           false,
		QuoteMark:      false,
		ScriptHeadline: false,
		KeepsLayout:    false,
	}
}

func settingEnum(values map[string]string, key string, allowed []string, fallback string) string {
	value, ok := values[key]
	if !ok {
		return fallback
	}
	for _, candidate := range allowed {
		if value == candidate {
			return value
		}
	}
	return fallback
}

// z.stringbool() is case-insensitive and does not trim its input.
func settingFlag(values map[string]string, key string, fallback bool) bool {
	value, ok := values[key]
	if !ok {
		return fallback
	}
	switch strings.ToLower(value) {
	case "true", "1", "yes", "on", "y", "enabled":
		return true
	case "false", "0", "no", "off", "n", "disabled":
		return false
	default:
		return fallback
	}
}

func normalizeSnapshotProfile(profile *snapshotProfile) {
	if profile.Basics.Links == nil {
		profile.Basics.Links = []snapshotLink{}
	}
	if profile.Skills == nil {
		profile.Skills = []snapshotSkill{}
	}
	if profile.Languages == nil {
		profile.Languages = []snapshotLanguage{}
	}
	if profile.Experience == nil {
		profile.Experience = []snapshotExperience{}
	}
	if profile.Projects == nil {
		profile.Projects = []snapshotProject{}
	}
	if profile.Education == nil {
		profile.Education = []snapshotEducation{}
	}
	if profile.Certifications == nil {
		profile.Certifications = []snapshotCertification{}
	}
	if profile.Publications == nil {
		profile.Publications = []snapshotPublication{}
	}
	if profile.References == nil {
		profile.References = []snapshotReference{}
	}
	if profile.CustomSections == nil {
		profile.CustomSections = []snapshotCustomSection{}
	}
	if profile.Facts == nil {
		profile.Facts = []snapshotFact{}
	}
	for index := range profile.Experience {
		if profile.Experience[index].SkillIDs == nil {
			profile.Experience[index].SkillIDs = []string{}
		}
	}
	for index := range profile.Projects {
		if profile.Projects[index].SkillIDs == nil {
			profile.Projects[index].SkillIDs = []string{}
		}
	}
	for index := range profile.CustomSections {
		if profile.CustomSections[index].Items == nil {
			profile.CustomSections[index].Items = []snapshotCustomItem{}
		}
	}
}

func readExistingSnapshot(raw jsonColumn) (snapshotProfile, []string, []string, bool) {
	var empty snapshotProfile
	if !raw.Valid || len(bytes.TrimSpace(raw.Raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw.Raw), []byte("null")) {
		return empty, nil, nil, false
	}
	validated, ok := validSnapshotCopyJSON(raw.Raw)
	if !ok {
		return empty, nil, nil, false
	}
	var profile snapshotProfile
	if err := json.Unmarshal(validated.object["profile"], &profile); err != nil {
		return empty, nil, nil, false
	}
	normalizeSnapshotProfile(&profile)
	return profile, validated.edited, validated.added, true
}

func (basics *snapshotBasics) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	parsed := snapshotBasics{Links: []snapshotLink{}}
	fields := map[string]*string{
		"name":     &parsed.Name,
		"headline": &parsed.Headline,
		"email":    &parsed.Email,
		"phone":    &parsed.Phone,
		"dob":      &parsed.DOB,
		"address":  &parsed.Address,
		"city":     &parsed.City,
		"country":  &parsed.Country,
		"summary":  &parsed.Summary,
	}
	for key, destination := range fields {
		value, ok := raw[key]
		if !ok {
			continue
		}
		var text string
		if err := json.Unmarshal(value, &text); err == nil {
			*destination = text
		}
	}
	if value, ok := raw["showAge"]; ok {
		var show bool
		if err := json.Unmarshal(value, &show); err == nil {
			parsed.ShowAge = show
		}
	}
	parsed.Links = snapshotLinksFromJSON(raw)
	*basics = parsed
	return nil
}

func (certification *snapshotCertification) UnmarshalJSON(data []byte) error {
	type plain snapshotCertification
	parsed := plain{OnResumes: true}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return err
	}
	*certification = snapshotCertification(parsed)
	return nil
}

func (publication *snapshotPublication) UnmarshalJSON(data []byte) error {
	type plain snapshotPublication
	parsed := plain{OnResumes: true}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return err
	}
	*publication = snapshotPublication(parsed)
	return nil
}

func (item *snapshotCustomItem) UnmarshalJSON(data []byte) error {
	type plain snapshotCustomItem
	parsed := plain{OnResumes: true}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return err
	}
	*item = snapshotCustomItem(parsed)
	return nil
}

func (section *snapshotCustomSection) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	countsAs, exists := fields["countsAs"]
	delete(fields, "countsAs")
	sanitized, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	type plain snapshotCustomSection
	parsed := plain{CountsAs: "EXTRA_ACTIVITIES", Items: []snapshotCustomItem{}}
	if err := json.Unmarshal(sanitized, &parsed); err != nil {
		return err
	}
	if exists {
		var value string
		if err := json.Unmarshal(countsAs, &value); err == nil {
			switch value {
			case "WORK_EXPERIENCE", "EDUCATION", "EXTRA_ACTIVITIES":
				parsed.CountsAs = value
			}
		}
	}
	*section = snapshotCustomSection(parsed)
	return nil
}

var snapshotSchemePattern = regexp.MustCompile(`(?i)^[a-z][a-z\d+.-]*://`)

var snapshotLinkLabels = []struct {
	site  string
	label string
}{
	{"linkedin.com", "LinkedIn"},
	{"github.com", "GitHub"},
	{"gitlab.com", "GitLab"},
	{"leetcode.com", "LeetCode"},
	{"stackoverflow.com", "Stack Overflow"},
	{"behance.net", "Behance"},
	{"dribbble.com", "Dribbble"},
	{"kaggle.com", "Kaggle"},
	{"medium.com", "Medium"},
	{"orcid.org", "ORCID"},
	{"scholar.google.com", "Google Scholar"},
	{"youtube.com", "YouTube"},
	{"xing.com", "XING"},
}

func snapshotLinkLabel(raw string) string {
	host := snapshotSchemePattern.ReplaceAllString(strings.TrimSpace(raw), "")
	if index := strings.IndexAny(host, "/?#"); index >= 0 {
		host = host[:index]
	}
	host = strings.ToLower(host)
	host = strings.TrimPrefix(host, "www.")
	for _, entry := range snapshotLinkLabels {
		if host == entry.site || strings.HasSuffix(host, "."+entry.site) {
			return entry.label
		}
	}
	return "Website"
}

func snapshotSchemaLength(value string) int {
	// Zod 4 measures schema length limits in Unicode code points.
	return utf8.RuneCountInString(value)
}

func snapshotEntryLess(a, b snapshotDateSpan, aSort, bSort int, order string) bool {
	if order == "manual" {
		return aSort < bSort
	}
	aKey, aOK := snapshotStartKey(a)
	bKey, bOK := snapshotStartKey(b)
	if aOK != bOK {
		return aOK
	}
	if aKey != bKey {
		return aKey > bKey
	}
	return aSort < bSort
}

func snapshotStartKey(span snapshotDateSpan) (float64, bool) {
	if span.StartYear == nil {
		return 0, false
	}
	month := float64(0)
	if span.StartMonth != nil {
		month = *span.StartMonth
	}
	return *span.StartYear*12 + month, true
}

func extractedAsksForReferences(raw jsonColumn) bool {
	if !raw.Valid {
		return false
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw.Raw, &object); err != nil {
		return false
	}
	for _, key := range []string{"title", "company", "role", "location", "mode", "salary", "language"} {
		if !snapshotNullableString(object, key) {
			return false
		}
	}
	if value, ok := object["deadline"]; !ok {
		return false
	} else if !bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
		var date string
		if err := json.Unmarshal(value, &date); err != nil {
			return false
		}
		if _, err := time.Parse("2006-01-02", date); err != nil {
			return false
		}
	}
	if !snapshotRequirementsValid(object["requirements"]) {
		return false
	}
	value, ok := object["asksForReferences"]
	if !ok {
		return false
	}
	var asks bool
	if err := json.Unmarshal(value, &asks); err != nil {
		return false
	}
	return asks
}

func snapshotNullableString(object map[string]json.RawMessage, key string) bool {
	value, ok := object[key]
	if !ok {
		return false
	}
	if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
		return true
	}
	var text string
	return json.Unmarshal(value, &text) == nil
}

func snapshotRequirementsValid(raw json.RawMessage) bool {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return false
	}
	var requirements []json.RawMessage
	if err := json.Unmarshal(raw, &requirements); err != nil {
		return false
	}
	for _, rawRequirement := range requirements {
		var requirement map[string]json.RawMessage
		if err := json.Unmarshal(rawRequirement, &requirement); err != nil {
			return false
		}
		var text string
		value, ok := requirement["text"]
		if !ok || json.Unmarshal(value, &text) != nil {
			return false
		}
		var kind string
		value, ok = requirement["kind"]
		if !ok || json.Unmarshal(value, &kind) != nil {
			return false
		}
		switch kind {
		case "skill", "years", "language", "other":
		default:
			return false
		}
		if !snapshotNullableString(requirement, "skill") || !snapshotNullableString(requirement, "language") {
			return false
		}
		value, ok = requirement["years"]
		if !ok {
			return false
		}
		if !bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			var years float64
			if err := json.Unmarshal(value, &years); err != nil {
				return false
			}
		}
	}
	return true
}
