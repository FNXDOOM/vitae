package store

import (
	"fmt"
	"math"
	"strings"
	"unicode/utf16"
)

func clampScoreLevel(value float64) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0
	}
	return math.Max(0, math.Min(1, value))
}

func requirementsFraction(answers []RequirementAnswer) (float64, bool) {
	total, covered := 0, 0
	for _, entry := range answers {
		weight := 1
		if entry.MustHave {
			weight = 3
		}
		total += weight
		if entry.Covered {
			covered += weight
		}
	}
	if total == 0 {
		return 0, false
	}
	return float64(covered) / float64(total), true
}

func requirementsReason(answers []RequirementAnswer) string {
	if len(answers) == 0 {
		return "Not counted: the posting lists no requirements, so the other factors make up the score."
	}
	must, nice, coveredMust, coveredNice := 0, 0, 0, 0
	for _, entry := range answers {
		if entry.MustHave {
			must++
			if entry.Covered {
				coveredMust++
			}
		} else {
			nice++
			if entry.Covered {
				coveredNice++
			}
		}
	}
	parts := []string{}
	if must > 0 {
		suffix := "must-haves"
		if must == 1 {
			suffix = "must-have"
		}
		parts = append(parts, fmt.Sprintf("%d of %d %s", coveredMust, must, suffix))
	}
	if nice > 0 {
		suffix := "nice-to-haves"
		if nice == 1 {
			suffix = "nice-to-have"
		}
		parts = append(parts, fmt.Sprintf("%d of %d %s", coveredNice, nice, suffix))
	}
	return "You show " + strings.Join(parts, " and ") + "."
}

func shortFactorText(text string, max int) string {
	return shortenUtf16(strings.Join(strings.Fields(documentTrim(text)), " "), max)
}

func shortenUtf16(text string, maximum int) string {
	units := utf16.Encode([]rune(text))
	if len(units) <= maximum {
		return text
	}
	cut := string(utf16.Decode(units[:maximum-1]))
	if space := strings.LastIndex(cut, " "); space > maximum/2 {
		cut = cut[:space]
	}
	return cut + "."
}

func missingRequirementReason(missing []RequirementAnswer) string {
	items := []string{}
	for _, entry := range missing {
		items = append(items, "“"+shortFactorText(entry.Text, 80)+"”")
	}
	if len(items) <= 1 {
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

func scalarFactorCap(answers FactorAnswers) *ScoreCap {
	missing := []RequirementAnswer{}
	for _, entry := range answers.Requirements {
		if entry.MustHave && !entry.Covered {
			missing = append(missing, entry)
		}
	}
	caps := []ScoreCap{}
	if len(missing) == 1 {
		caps = append(caps, ScoreCap{At: 69, Reason: missingRequirementReason(missing) + " is a must-have you don't show."})
	}
	if len(missing) > 1 {
		reason := fmt.Sprintf("%d must-haves you don't show: %s", len(missing), missingRequirementReason(missing[:min(3, len(missing))]))
		if len(missing) > 3 {
			reason += " and more"
		}
		caps = append(caps, ScoreCap{At: 49, Reason: reason + "."})
	}
	if answers.SeniorityFit == "far-above" {
		caps = append(caps, ScoreCap{At: 69, Reason: "The role is far above the levels this profile is for."})
	}
	if answers.SeniorityFit == "far-below" {
		caps = append(caps, ScoreCap{At: 69, Reason: "The role is far below the levels this profile is for."})
	}
	if answers.LocationFit == "cannot" {
		caps = append(caps, ScoreCap{At: 49, Reason: "The job is somewhere this profile can't work."})
	}
	if answers.Thin {
		caps = append(caps, ScoreCap{At: 60, Reason: "The posting says too little to judge."})
	}
	if len(caps) == 0 {
		return nil
	}
	lowest := caps[0]
	for _, candidate := range caps[1:] {
		if candidate.At < lowest.At {
			lowest = candidate
		}
	}
	return &lowest
}

// FitFromAnswers is the six-factor model-independent scoring engine.
func FitFromAnswers(answers FactorAnswers) (ScoreFit, error) {
	if map[string]bool{"far-below": true, "below": true, "fits": true, "above": true, "far-above": true}[answers.SeniorityFit] == false || map[string]bool{"fits": true, "stretch": true, "cannot": true}[answers.LocationFit] == false {
		return ScoreFit{}, ErrValidation
	}
	values := map[string]*float64{
		"work":      scorePointer(clampScoreLevel(answers.Work.Value)),
		"education": scorePointer(clampScoreLevel(answers.Education.Value)),
		"extra":     scorePointer(clampScoreLevel(answers.Extra.Value)),
	}
	if value, present := requirementsFraction(answers.Requirements); present {
		values["requirements"] = scorePointer(value)
	}
	values["seniority"] = scorePointer(map[string]float64{"far-below": 0, "below": 0.5, "fits": 1, "above": 0.5, "far-above": 0}[answers.SeniorityFit])
	values["location"] = scorePointer(map[string]float64{"fits": 1, "stretch": 0.5, "cannot": 0}[answers.LocationFit])
	reasons := map[string]string{
		"requirements": requirementsReason(answers.Requirements), "work": answers.Work.Reason,
		"seniority": answers.SeniorityReason, "location": answers.LocationReason,
		"education": answers.Education.Reason, "extra": answers.Extra.Reason,
	}
	weights := []struct {
		id     string
		weight int
	}{{"requirements", 35}, {"work", 25}, {"seniority", 15}, {"location", 10}, {"education", 10}, {"extra", 5}}
	breakdown := ScoreBreakdown{Factors: []FactorLine{}, Requirements: append([]RequirementAnswer{}, answers.Requirements...)}
	var points float64
	max := 0
	for _, factor := range weights {
		line := FactorLine{Factor: factor.id, Max: factor.weight, Reason: reasons[factor.id]}
		if value := values[factor.id]; value != nil {
			line.Points = math.Round(*value*float64(factor.weight)*10) / 10
			points += *value * float64(factor.weight)
			max += factor.weight
		} else {
			line.Max = 0
		}
		breakdown.Factors = append(breakdown.Factors, line)
	}
	uncapped := 0
	if max > 0 {
		uncapped = int(math.Round(points / float64(max) * 100))
	}
	capFor := scalarFactorCap(answers)
	score := uncapped
	if capFor != nil {
		if uncapped > capFor.At {
			breakdown.Cap = capFor
			score = capFor.At
		}
	}
	fit := ScoreFit{Score: score, Reasons: []string{}, RedFlags: []string{}, Breakdown: breakdown}
	labels := map[string]string{"requirements": "Requirements", "work": "Work experience", "seniority": "Seniority", "location": "Location", "education": "Education", "extra": "Extra activities"}
	for _, line := range breakdown.Factors {
		reason := line.Reason
		if line.Max == 0 {
			reason = labels[line.Factor] + ": " + reason
		} else {
			reason = fmt.Sprintf("%s %d/%d: %s", labels[line.Factor], int(math.Round(line.Points)), line.Max, reason)
		}
		fit.Reasons = append(fit.Reasons, reason)
	}
	if breakdown.Cap != nil {
		fit.RedFlags = append(fit.RedFlags, fmt.Sprintf("Capped at %d: %s", breakdown.Cap.At, breakdown.Cap.Reason))
	}
	count := 0
	for _, entry := range answers.Requirements {
		if entry.MustHave && !entry.Covered && count < 3 {
			fit.RedFlags = append(fit.RedFlags, "Missing: "+shortFactorText(entry.Text, 160))
			count++
		}
	}
	if len(fit.RedFlags) > 4 {
		fit.RedFlags = fit.RedFlags[:4]
	}
	return fit, nil
}

func scorePointer(value float64) *float64 { return &value }
