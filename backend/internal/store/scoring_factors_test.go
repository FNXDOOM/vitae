package store

import (
	"testing"
)

func testMust(text string, covered bool) RequirementAnswer {
	return RequirementAnswer{Text: text, MustHave: true, Covered: covered}
}
func testNice(text string, covered bool) RequirementAnswer {
	return RequirementAnswer{Text: text, MustHave: false, Covered: covered}
}
func testAnswers() FactorAnswers {
	return FactorAnswers{
		Requirements: []RequirementAnswer{testMust("5+ years of product design", true), testMust("Figma", true), testNice("Dutch", true)},
		Work:         LevelAnswer{Value: 1, Reason: "You've done this work."},
		Extra:        LevelAnswer{Value: 1, Reason: "Your projects show it."},
		Education:    LevelAnswer{Value: 1, Reason: "Your degree meets it."},
		SeniorityFit: "fits", SeniorityReason: "Within your levels.",
		LocationFit: "fits", LocationReason: "Amsterdam is home.",
	}
}

func TestScoringFactorWeightsAndEmptyRequirements(t *testing.T) {
	fit, err := FitFromAnswers(testAnswers())
	if err != nil || fit.Score != 100 {
		t.Fatalf("fit = %+v %v", fit, err)
	}
	want := []struct {
		id     string
		points float64
		max    int
	}{{"requirements", 35, 35}, {"work", 25, 25}, {"seniority", 15, 15}, {"location", 10, 10}, {"education", 10, 10}, {"extra", 5, 5}}
	for i, line := range fit.Breakdown.Factors {
		if line.Factor != want[i].id || line.Points != want[i].points || line.Max != want[i].max {
			t.Errorf("factor %d = %+v", i, line)
		}
	}
	mixed := testAnswers()
	mixed.SeniorityFit = "above"
	mixed.LocationFit = "stretch"
	mixed.Work.Value = 2.0 / 3.0
	got, err := FitFromAnswers(mixed)
	if err != nil || got.Score != 79 {
		t.Fatalf("partial fit = %+v %v", got, err)
	}
	empty := testAnswers()
	empty.Requirements = nil
	empty.Work.Value = 0.5
	got, err = FitFromAnswers(empty)
	if err != nil || got.Score != 81 || got.Breakdown.Factors[0].Max != 0 || got.Breakdown.Factors[0].Reason != "Not counted: the posting lists no requirements, so the other factors make up the score." {
		t.Fatalf("empty requirements = %+v %v", got, err)
	}
	if _, ok := requirementsFraction(nil); ok {
		t.Fatal("empty requirements received a factor")
	}
	if value, ok := requirementsFraction([]RequirementAnswer{testNice("a", true), testNice("b", false)}); !ok || value != 0.5 {
		t.Fatal("only nice requirements =", value)
	}
	value, ok := requirementsFraction([]RequirementAnswer{testMust("a", true), testMust("b", true), testMust("c", true), testMust("d", true), testNice("e", true), testNice("f", true), testNice("g", false), testNice("h", false)})
	if !ok || value < 0.874 || value > 0.876 {
		t.Fatal("weighted requirements =", value)
	}
}

func TestScoringCapAndReasonCompatibility(t *testing.T) {
	one := testAnswers()
	one.Requirements = []RequirementAnswer{testMust("Kubernetes", false)}
	one.Requirements = append(one.Requirements, testMust("covered", true))
	fit, err := FitFromAnswers(one)
	if err != nil {
		t.Fatal(err)
	}
	if fit.Score != 69 || fit.Breakdown.Cap == nil || fit.Breakdown.Cap.Reason != "“Kubernetes” is a must-have you don't show." {
		t.Fatalf("one missing cap = %+v", fit)
	}
	if fit.Breakdown.Factors[0].Reason != "You show 1 of 2 must-haves." {
		t.Fatal(fit.Breakdown.Factors[0].Reason)
	}
	if len(fit.RedFlags) != 2 || fit.RedFlags[0] != "Capped at 69: “Kubernetes” is a must-have you don't show." || fit.RedFlags[1] != "Missing: Kubernetes" {
		t.Fatalf("red flags = %q", fit.RedFlags)
	}
	if fit.Reasons[0] != "Requirements 18/35: You show 1 of 2 must-haves." {
		t.Fatal(fit.Reasons[0])
	}
	multi := testAnswers()
	multi.Requirements = nil
	for _, name := range []string{"Go", "AWS", "Kafka", "Rust"} {
		multi.Requirements = append(multi.Requirements, testMust(name, false))
	}
	for i := 0; i < 30; i++ {
		multi.Requirements = append(multi.Requirements, testMust("covered", true))
	}
	fit, err = FitFromAnswers(multi)
	if err != nil || fit.Score != 49 || fit.Breakdown.Cap.Reason != "4 must-haves you don't show: “Go”, “AWS” and “Kafka” and more." {
		t.Fatalf("multi cap = %+v %v", fit.Breakdown, err)
	}
	for _, tc := range []struct {
		name   string
		change func(*FactorAnswers)
		want   int
	}{
		{"above", func(a *FactorAnswers) {
			a.SeniorityFit = "far-above"
			a.SeniorityReason = "The role is far above the levels this profile is for."
		}, 69},
		{"below", func(a *FactorAnswers) {
			a.SeniorityFit = "far-below"
			a.SeniorityReason = "The role is far below the levels this profile is for."
		}, 69},
		{"location", func(a *FactorAnswers) {
			a.LocationFit = "cannot"
			a.LocationReason = "The job is somewhere this profile can't work."
		}, 49},
		{"thin", func(a *FactorAnswers) {
			a.Thin = true
			a.SeniorityReason = "The role is within the levels this profile is for."
		}, 60},
		{"lowest cap", func(a *FactorAnswers) { a.Thin = true; a.LocationFit = "cannot" }, 49},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testAnswers()
			tc.change(&a)
			got, err := FitFromAnswers(a)
			if err != nil || got.Score != tc.want {
				t.Fatalf("cap = %d, want %d: %+v %v", got.Score, tc.want, got, err)
			}
		})
	}
	low := testAnswers()
	low.Work.Value = 0
	low.Education.Value = 0
	low.Thin = true
	low.Requirements = []RequirementAnswer{testMust("a", false), testMust("b", false)}
	got, err := FitFromAnswers(low)
	if err != nil || got.Score >= 49 || got.Breakdown.Cap != nil {
		t.Fatalf("non-binding cap was recorded: %+v %v", got, err)
	}
	response := testAnswers()
	response.SeniorityFit = "invented"
	if _, err := FitFromAnswers(response); err == nil {
		t.Fatal("unknown enum was accepted")
	}
}

func TestScoringReasonPlurals(t *testing.T) {
	longRequirement := "5+ years of experience designing accessible backend tools for international teams across different countries and public services while maintaining reliable delivery across multiple regions throughout the year"
	truncated := testAnswers()
	truncated.Requirements = []RequirementAnswer{testMust(longRequirement, false)}
	longFit, err := FitFromAnswers(truncated)
	if err != nil || len(longFit.RedFlags) != 1 || longFit.RedFlags[0] != "Missing: 5+ years of experience designing accessible backend tools for international teams across different countries and public services while maintaining reliable." {
		t.Fatalf("shortened legacy requirement = %q %v", longFit.RedFlags, err)
	}
	answers := testAnswers()
	answers.Requirements = []RequirementAnswer{testMust("a", true), testMust("b", false), testNice("c", true)}
	fit, err := FitFromAnswers(answers)
	if err != nil || fit.Breakdown.Factors[0].Reason != "You show 1 of 2 must-haves and 1 of 1 nice-to-have." {
		t.Fatalf("%q %v", fit.Breakdown.Factors[0].Reason, err)
	}
}
