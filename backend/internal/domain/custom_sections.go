package domain

import "time"

const MaxCustomItems = 500

type CustomHeading struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Format   string `json:"format"`
	CountsAs string `json:"countsAs"`
}

type CustomItem struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Subtitle   string `json:"subtitle"`
	StartYear  *int   `json:"startYear"`
	StartMonth *int   `json:"startMonth"`
	EndYear    *int   `json:"endYear"`
	EndMonth   *int   `json:"endMonth"`
	Current    bool   `json:"current"`
	Details    string `json:"details"`
	Link       string `json:"link"`
	OnResumes  bool   `json:"onResumes"`
}

type CustomSection struct {
	CustomHeading
	Revision string       `json:"revision"`
	Items    []CustomItem `json:"items"`
}

type CustomCommand struct {
	Action    string         `json:"action"`
	SectionID string         `json:"sectionId"`
	Revision  string         `json:"revision"`
	Title     string         `json:"title"`
	Format    string         `json:"format"`
	CountsAs  string         `json:"countsAs"`
	Section   *CustomSection `json:"section"`
	Item      *CustomItem    `json:"item"`
	IDs       []string       `json:"ids"`
}

type CustomWrite struct {
	Profile, Token, Key string
	Now                 time.Time
	Command             CustomCommand
}

type CustomFormatPreview struct {
	ProfileID     string `json:"profileId"`
	SectionID     string `json:"sectionId"`
	Revision      string `json:"revision"`
	DraftRevision string `json:"draftRevision"`
	Drafts        int    `json:"drafts"`
}

type CustomFormatEdit struct {
	SectionID     string `json:"sectionId"`
	Revision      string `json:"revision"`
	DraftRevision string `json:"draftRevision"`
	Title         string `json:"title"`
	Format        string `json:"format"`
	CountsAs      string `json:"countsAs"`
	ConfirmDrafts bool   `json:"confirmDrafts"`
}
