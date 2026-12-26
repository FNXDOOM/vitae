package store

import (
	"slices"
	"testing"
)

func TestDemandCounting(t *testing.T) {
	for name, want := range map[string]string{
		" Café-Design ": "cafe design", "Ｃ++": "c++", "C#": "c#", "React.js": "react",
		"Postgres": "postgresql", "CI CD": "ci/cd", "CI/CD": "ci/cd", "K8s": "kubernetes", "A11Y": "accessibility",
	} {
		if got := skillKey(name); got != want {
			t.Errorf("%s: got %q want %q", name, got, want)
		}
	}
	sources := []demandSource{
		{company: "Alpha", asks: []demandAsk{{"K8s", gapVote}, {"Kubernetes", coveredVote}, {"React", gapVote}}},
		{company: "Beta", asks: []demandAsk{{"Kubernetes", gapVote}, {"React", coveredVote}}},
		{company: "Alpha", asks: []demandAsk{{"Kubernetes", unknownVote}, {"React.js", gapVote}}},
		{asks: []demandAsk{{"JS", unknownVote}}},
		{asks: []demandAsk{{"CSS", gapVote}}},
		{asks: []demandAsk{{" ", gapVote}}},
	}
	n, items, gaps := countDemand(sources, map[string]bool{"javascript": true}, map[string]bool{"kubernetes": true, "css": true})
	if n != 5 || len(items) != 3 || items[0].Name != "Kubernetes" || !items[0].Covered || items[0].Count != 3 ||
		!slices.Equal(items[0].Companies, []string{"Alpha", "Beta"}) || items[1].Covered || !items[2].Covered || !slices.Equal(gaps, []string{"react"}) {
		t.Fatalf("unexpected projection: %d %+v %v", n, items, gaps)
	}
}

func TestDemandSourceValidation(t *testing.T) {
	match := `{"items":[{"requirement":"A","result":"gap","skill":null,"experienceIds":[],"note":null},
		{"requirement":"B","result":"gap","skill":null,"experienceIds":[],"note":null,"addable":null}]}`
	asks, hidden := matchAsks([]byte(match), []string{"React.js", "JS"}, map[string]bool{"A": true, "B": true})
	if len(asks) != 1 || asks[0].name != "React.js" || !slices.Equal(hidden, []string{"react"}) {
		t.Fatal("legacy fallback or explicit null changed")
	}
	invalid := match[:len(match)-2] + `,{"result":"gap"}]}`
	if asks, hidden := matchAsks([]byte(invalid), []string{"React.js"}, map[string]bool{"A": true}); len(asks)+len(hidden) != 0 {
		t.Fatal("partial invalid match")
	}
	for _, raw := range []string{`{"requirements":[]}`, `{"requirements":[],"factors":[{}],"cap":null}`, `{"requirements":[{"skill":"Go"}],"factors":[],"cap":null}`} {
		if _, ok := scoreAsks([]byte(raw)); ok {
			t.Fatalf("accepted invalid score %s", raw)
		}
	}
}
