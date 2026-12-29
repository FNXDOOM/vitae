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
