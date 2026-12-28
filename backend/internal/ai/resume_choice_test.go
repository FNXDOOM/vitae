package ai

import "testing"

func TestResumeSkillMention(t *testing.T) {
	for _, tc := range []struct {
		name, text, skill string
		want              bool
	}{
		{"optional dot", "NodeJS services", "Node.js", true},
		{"literal dot", "node.js services", "Node.js", true},
		{"literal punctuation", "C++ developer", "C++", true},
		{"no substring", "good", "Go", false},
		{"no pattern", "anything", ".*", false},
		{"word boundary", "myNode.js", "Node.js", false},
		{"hyphen", "user-research", "User Research", true},
		{"no suffix", "NodeJSON", "Node.json", false},
		{"short character", "云", "云", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := mentionsPhrase(tc.text, tc.skill); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestResumeRanksLinkedSkillsAndRestoresVisiblePositions(t *testing.T) {
	p := &Profile{
		Experience: []Experience{{ID: "off"}},
		Skills:     []Skill{{ID: "node", Name: "Node.js"}},
		Projects:   []Project{{ID: "first"}, {ID: "linked", SkillIDs: []string{"node"}}},
		CustomSections: []CustomSection{{ID: "section", Format: "LINES", Items: []CustomItem{
			{ID: "blank", Title: " ", OnResumes: true},
			{ID: "private", Title: "hidden"},
			{ID: "show", Title: "Visible", OnResumes: true},
		}}},
	}
	chosen, trimmed := ChooseResume(p, documentJob{Posting: "NodeJS"}, ResumePreferences{
		ProjectsLimit: 1, ItemsLimit: 1, Sections: ProfileSectionLayout{Off: []string{"experience"}},
	})
	if len(chosen.Projects) != 1 || chosen.Projects[0].ID != "linked" || len(trimmed) != 1 ||
		trimmed[0].Unit.ID != "project:first" || *trimmed[0].Index != 1 {
		t.Fatalf("chosen=%+v trimmed=%+v", chosen, trimmed)
	}
	if items := chosen.CustomSections[0].Items; len(items) != 1 || items[0].ID != "show" {
		t.Fatalf("custom items %+v", items)
	}
}
