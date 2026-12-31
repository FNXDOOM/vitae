package domain

type ResumeSections struct {
	ProfileID   string             `json:"profileId"`
	Revision    string             `json:"revision"`
	Rows        []ResumeSectionRow `json:"rows"`
	Split       bool               `json:"split"`
	Addresses   bool               `json:"addresses"`
	EntrySkills bool               `json:"entrySkills"`
}

type ResumeSectionRow struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	Title   string `json:"title"`
	Hidden  bool   `json:"hidden"`
	Sidebar bool   `json:"sidebar"`
}

type DraftSections struct {
	ResumeSections
	ApplicationID string `json:"applicationId"`
	FollowsBase   bool   `json:"followsBase"`
}

type ResumeSectionEdit struct {
	Revision string `json:"revision"`
	Action   string `json:"action"`
	Section  string `json:"section,omitempty"`
	Title    string `json:"title,omitempty"`
}

type DraftSectionChoice struct {
	Key    string     `json:"key"`
	Name   string     `json:"name"`
	Format string     `json:"format,omitempty"`
	Detail string     `json:"detail,omitempty"`
	Fields JSONObject `json:"fields,omitempty"`
}

type SectionOperation string

const (
	ImportSection     SectionOperation = "draftSectionAddition"
	CreateSection     SectionOperation = "draftCustomSection"
	AddCustomItem     SectionOperation = "draftCustomItem"
	AddEntry          SectionOperation = "draftEntry"
	PullEntry         SectionOperation = "draftProfilePull"
	PushEntry         SectionOperation = "draftProfilePush"
	EditHeader        SectionOperation = "draftHeader"
	SentHeader        SectionOperation = "sentHeader"
	SentEntry         SectionOperation = "sentEntryDetails"
	SentAdd           SectionOperation = "sentEntry"
	SentCustomSection SectionOperation = "sentCustomSection"
	SentCustomItem    SectionOperation = "sentCustomItem"
	SentEntrySkills   SectionOperation = "sentEntrySkills"
	SentPull          SectionOperation = "sentProfilePull"
	SentSync          SectionOperation = "sentProfileSync"
	SentPush          SectionOperation = "sentProfilePush"
	EditEntry         SectionOperation = "draftEntryDetails"
	EntrySkills       SectionOperation = "draftEntrySkills"
	SyncProfile       SectionOperation = "draftProfileSync"
)

// Sent actions reuse entry validation and transformations, but never draft
// authorization, preview revisions or idempotency namespaces.
func (op SectionOperation) SentAction() SectionOperation {
	switch op {
	case SentHeader:
		return EditHeader
	case SentEntry:
		return EditEntry
	case SentAdd:
		return AddEntry
	case SentCustomSection:
		return CreateSection
	case SentCustomItem:
		return AddCustomItem
	case SentEntrySkills:
		return EntrySkills
	case SentPull:
		return PullEntry
	case SentSync:
		return SyncProfile
	case SentPush:
		return PushEntry
	}
	return ""
}

type DraftHeader struct {
	Name     string       `json:"name"`
	Headline string       `json:"headline"`
	Phone    string       `json:"phone"`
	Email    string       `json:"email"`
	City     string       `json:"city"`
	Country  string       `json:"country"`
	Links    []HeaderLink `json:"links"`
}

type HeaderLink struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

type DraftSectionChoices struct {
	ProfileID     string               `json:"profileId"`
	ApplicationID string               `json:"applicationId"`
	Revision      string               `json:"revision"`
	Choices       []DraftSectionChoice `json:"choices"`
	Header        *DraftHeader         `json:"header,omitempty"`
	ProfileHeader *DraftHeader         `json:"profileHeader,omitempty"`
}

type DraftSectionAddition struct {
	Revision       string              `json:"revision"`
	Section        string              `json:"section"`
	Confirm        bool                `json:"confirm"`
	Custom         *DraftCustomSection `json:"custom,omitempty"`
	Entry          JSONObject          `json:"entry,omitempty"`
	UnitID         string              `json:"unitId,omitempty"`
	Share          bool                `json:"share,omitempty"`
	Header         *DraftHeader        `json:"header,omitempty"`
	UseProfile     bool                `json:"useProfile,omitempty"`
	Selection      []string            `json:"selection,omitempty"`
	SkillsRevision string              `json:"skillsRevision,omitempty"`
}

type DraftCustomSection struct {
	Format string     `json:"format"`
	Title  string     `json:"title"`
	Item   CustomItem `json:"item"`
}
