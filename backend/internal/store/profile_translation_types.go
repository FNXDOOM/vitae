package store

import (
	"bytes"
	"encoding/json"
)

// These definitions are generated from a fresh copy's own IDs. Shared basic
// fields, contacts, references, dates, links and all nonlisted properties do
// not enter the model's source profile.
type TranslatableProfile struct {
	Headline       string                   `json:"headline"`
	Summary        string                   `json:"summary"`
	Skills         []TranslatableSkill      `json:"skills"`
	Experience     []TranslatableExperience `json:"experience"`
	Projects       []TranslatableProject    `json:"projects"`
	Education      []TranslatableEducation  `json:"education"`
	CustomSections []TranslatableSection    `json:"customSections"`
}

type TranslatableSkill struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Group string `json:"group"`
}
type TranslatableExperience struct {
	ID         string `json:"id"`
	Role       string `json:"role"`
	Location   string `json:"location"`
	Descriptor string `json:"descriptor"`
	Bullets    string `json:"bullets"`
}
type TranslatableProject struct {
	ID      string `json:"id"`
	Bullets string `json:"bullets"`
}
type TranslatableEducation struct {
	ID     string `json:"id"`
	Degree string `json:"degree"`
	Notes  string `json:"notes"`
}
type TranslatableSection struct {
	ID    string                   `json:"id"`
	Title string                   `json:"title"`
	Items []TranslatableCustomItem `json:"items"`
}
type TranslatableCustomItem struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Details  string `json:"details"`
}

func (p snapshotProfile) translationProfile() TranslatableProfile {
	answer := TranslatableProfile{Headline: p.Basics.Headline, Summary: p.Basics.Summary,
		Skills: []TranslatableSkill{}, Experience: []TranslatableExperience{}, Projects: []TranslatableProject{},
		Education: []TranslatableEducation{}, CustomSections: []TranslatableSection{}}
	for _, row := range p.Skills {
		answer.Skills = append(answer.Skills, TranslatableSkill{ID: row.ID, Name: row.Name, Group: row.Group})
	}
	for _, row := range p.Experience {
		answer.Experience = append(answer.Experience, TranslatableExperience{ID: row.ID, Role: row.Role, Location: row.Location, Descriptor: row.Descriptor, Bullets: row.Bullets})
	}
	for _, row := range p.Projects {
		answer.Projects = append(answer.Projects, TranslatableProject{ID: row.ID, Bullets: row.Bullets})
	}
	for _, row := range p.Education {
		answer.Education = append(answer.Education, TranslatableEducation{ID: row.ID, Degree: row.Degree, Notes: row.Notes})
	}
	for _, row := range p.CustomSections {
		section := TranslatableSection{ID: row.ID, Title: row.Title, Items: []TranslatableCustomItem{}}
		for _, item := range row.Items {
			section.Items = append(section.Items, TranslatableCustomItem{ID: item.ID, Title: item.Title, Subtitle: item.Subtitle, Details: item.Details})
		}
		answer.CustomSections = append(answer.CustomSections, section)
	}
	return answer
}

type TranslationCommand struct {
	TokenID, SourceID, Key   string
	Name, Language, Revision string
}

type TranslationReceipt struct {
	ID        string `json:"-"`
	ProfileID string `json:"profileId"`
	Operation string `json:"-"`
	Replayed  bool   `json:"-"`
	Status    string `json:"status"`
}

type TranslationExecution struct {
	ID, SourceID, CopyID, TokenID, Language string
	SourceRevision, CopyRevision            string
	SharedRevision                          string
	Source                                  json.RawMessage
	ProviderStarted                         bool
}

type translationSourcePackage struct {
	Profile        TranslatableProfile `json:"profile"`
	SharedRevision string              `json:"sharedRevision"`
}

func encodeTranslationSource(profile TranslatableProfile, revision string) (json.RawMessage, error) {
	if revision == "" {
		return nil, ErrValidation
	}
	return json.Marshal(translationSourcePackage{Profile: profile, SharedRevision: revision})
}

func DecodeProfileTranslationSource(raw json.RawMessage) (TranslatableProfile, string, error) {
	return decodeTranslationSource(raw)
}

func decodeTranslationSource(raw json.RawMessage) (TranslatableProfile, string, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var pack translationSourcePackage
	if err := decoder.Decode(&pack); err != nil || !json.Valid(raw) || pack.SharedRevision == "" {
		return TranslatableProfile{}, "", ErrConflict
	}
	return pack.Profile, pack.SharedRevision, nil
}

type TranslationStatus struct {
	ID     string `json:"profileId"`
	Status string `json:"status"`
}

const translationOperationType = "translate-profile"
