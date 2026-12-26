package store

import (
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"golang.org/x/text/cases"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"
)

// Keep these equivalences in sync with src/lib/demand-count.ts. They apply
// only to coverage and suggestions, never to user-entered skill names.
var skillSynonyms = map[string]string{
	"js": "javascript", "ts": "typescript", "k8s": "kubernetes", "postgres": "postgresql",
	"react js": "react", "reactjs": "react", "node js": "node", "nodejs": "node",
	"vue js": "vue", "vuejs": "vue", "next js": "nextjs", "golang": "go",
	"gcp": "google cloud", "google cloud platform": "google cloud", "aws": "amazon web services",
	"a11y": "accessibility", "ux research": "user research", "ci cd": "ci/cd", "ml": "machine learning",
}

func skillKey(name string) string {
	plain := strings.Map(func(r rune) rune {
		if unicode.IsMark(r) {
			return -1
		}
		return r
	}, norm.NFKD.String(name))
	var key strings.Builder
	space := false
	for _, r := range cases.Lower(language.Und).String(plain) {
		if !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != '+' && r != '#' && r != '/' {
			space = key.Len() > 0
			continue
		}
		if space {
			key.WriteByte(' ')
			space = false
		}
		key.WriteRune(r)
	}
	if synonym, ok := skillSynonyms[key.String()]; ok {
		return synonym
	}
	return key.String()
}

// The highest vote wins within one posting. An extraction alone is neutral.
type demandVote int

const (
	unknownVote demandVote = iota
	gapVote
	coveredVote
)

type demandAsk struct {
	name string
	vote demandVote
}
type demandSource struct {
	at      time.Time
	company string
	asks    []demandAsk
}
type skillTally struct {
	domain.AskedSkill
	covered, gaps int
	spellings     map[string]int
	names         []string
}

func countDemand(sources []demandSource, listed, hidden map[string]bool) (int, []domain.AskedSkill, []string) {
	sort.SliceStable(sources, func(i, j int) bool { return sources[i].at.After(sources[j].at) })
	tallies := map[string]*skillTally{}
	postings := 0
	for _, src := range sources {
		seen := map[string]demandAsk{}
		for _, ask := range src.asks {
			ask.name = documentTrim(ask.name)
			key := skillKey(ask.name)
			if key == "" {
				continue
			}
			if first, ok := seen[key]; ok {
				ask.name = first.name
				ask.vote = max(first.vote, ask.vote)
			}
			seen[key] = ask
		}
		if len(seen) == 0 {
			continue
		}
		postings++
		company := documentTrim(src.company)
		for key, ask := range seen {
			t := tallies[key]
			if t == nil {
				t = &skillTally{AskedSkill: domain.AskedSkill{Key: key, Companies: []string{}}, spellings: map[string]int{}}
				tallies[key] = t
			}
			t.Count++
			if ask.vote == coveredVote {
				t.covered++
			} else if ask.vote == gapVote {
				t.gaps++
			}
			if t.spellings[ask.name] == 0 {
				t.names = append(t.names, ask.name)
			}
			t.spellings[ask.name]++
			if company != "" && len(t.Companies) < 3 && !slices.Contains(t.Companies, company) {
				t.Companies = append(t.Companies, company)
			}
		}
	}
	items := []domain.AskedSkill{}
	if postings < 5 {
		return postings, items, nil
	}
	for key, t := range tallies {
		t.Covered = listed[key] || t.covered > 0 && t.covered >= t.gaps
		if !t.Covered && hidden[key] {
			continue
		}
		for _, name := range t.names {
			if t.spellings[name] > t.spellings[t.Name] {
				t.Name = name
			}
		}
		items = append(items, t.AskedSkill)
	}
	c := collate.New(language.English)
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		if cmp := c.CompareString(a.Name, b.Name); cmp != 0 {
			return cmp < 0
		}
		return a.Key < b.Key
	})
	// The web sheet lists eight items. Its card can include three gaps
	// outside those eight; only these three can supply a role prompt.
	var gaps []string
	visible := items[:0]
	for i, item := range items {
		gap := !item.Covered && len(gaps) < 3
		if gap {
			gaps = append(gaps, item.Key)
		}
		if i < 8 || gap {
			visible = append(visible, item)
		}
	}
	return postings, visible, gaps
}
