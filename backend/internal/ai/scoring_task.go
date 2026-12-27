package ai

import (
	"context"
	"fmt"
	"math"
	"time"
	"unicode/utf16"

	"github.com/FNXDOOM/vitae/backend/internal/jobs"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

const scorePostingVersion = "score-posting@3"

const scorePostingInstructions = `You judge how well a job posting fits one of a candidate's profiles, as JSON. You don't give a score: you answer six questions, and the app adds the answers up.

1. requirements: for every numbered line of the posting, once each:
- kind:
  "must": A must-have: something applicants must bring, such as a skill, tool, kind or length of experience, degree, certificate, language or work permit the job requires.
  "nice": A nice-to-have: something the job would like but doesn't require, for example marked as a plus, a bonus, preferred or ideally.
  "other": Not asked of applicants: about the company or the team, the job's tasks, benefits, pay, the hiring process or how to apply.
- covered: whether the candidate's profile shows what the line asks for, anywhere in it (skills, languages, facts, work experience, extra activities, education). Directly or clearly, never a stretch.
- evidence: when covered, the part of the profile that shows it, in a few words, such as "Senior Designer at Acme", "Figma (skill)", "Dutch (native)" or "MSc Computer Science"; otherwise "".
- skill: the one skill, tool or language the line is about, as the candidate would list it, such as "Figma" or "Kubernetes"; "" when it's about something else, such as years or a degree.

2. work: how close the paid work in candidate.workExperience is to the job's day-to-day work, a level from 0 to 3:
  0: Unrelated: the candidate's paid work is a different kind of work, in a different field.
  1: Loosely related: some overlap in tools or field, but the job's main work would be new to the candidate.
  2: Related: the candidate has done similar work, in another setting or with other tools.
  3: Closely matching: the candidate has done this kind of work before, in a comparable role.

3. extra: how much candidate.extraActivities support the candidate for the job, a level from 0 to 3:
  0: Nothing in the candidate's projects, volunteering, certifications, publications or other activities relates to the job, or there are none.
  1: Loosely related to the job.
  2: Related: they show skills or interests the job asks for.
  3: Directly relevant: they show the job's main work, or a certification or publication it asks for.

4. education: how well candidate.education meets what the posting asks for in education, a level from 0 to 2:
  0: The posting asks for a degree, level or field of study the candidate's education doesn't meet.
  1: Partly: the candidate's education is in a related field, or a level below what the posting asks for.
  2: The candidate's education meets what the posting asks for, or the posting asks for no particular education.

5. seniority: where the job's level (its title, seniority, scope and the years it asks for) is against candidate.seniority.levels, the levels the candidate is looking for. The levels, lowest first: Internship, Entry level, Mid level, Senior, Lead or director. Use the roles and years only to read an unclear posting.
  "far-below": The job's level is two or more steps below the lowest of the candidate's levels.
  "below": The job's level is one step below the lowest of the candidate's levels.
  "fits": The job's level is within the candidate's levels, or the posting gives no sign of its level.
  "above": The job's level is one step above the highest of the candidate's levels.
  "far-above": The job's level is two or more steps above the highest of the candidate's levels, or an explicit lead/director role for a more junior candidate.

6. location: whether the candidate can work where and how the job is, by candidate.location and any facts about work permits.
  "fits": The candidate can work where and how the job is: one of the ways of working they accept, in a place they accept, or remote for employers where they accept.
  "stretch": Possible, but not quite as the candidate wants: a little beyond their radius, a move they're willing to make, or the posting is unclear about where the job is.
  "cannot": The job needs something the candidate doesn't accept: on-site or hybrid somewhere they won't work or move to, remote only for employers in places they don't accept, or a work permit their profile doesn't show.

thin: true when the posting is too short or too vague to tell what the job requires of applicants.

Each reason is one short sentence to the candidate ("You…"), pointing at a specific part of the posting and of the profile. Never invent experience the profile doesn't show. Never use age, gender, nationality, ethnicity, religion, disability, family status or any other protected characteristic.`

type scoreReasoned struct {
	Level  float64 `json:"level"`
	Reason string  `json:"reason"`
}
type scoreModelResponse struct {
	Requirements []struct {
		Line     int    `json:"line"`
		Kind     string `json:"kind"`
		Covered  bool   `json:"covered"`
		Evidence string `json:"evidence"`
		Skill    string `json:"skill"`
	} `json:"requirements"`
	Work, Extra, Education scoreReasoned
	Seniority              struct {
		Fit    string `json:"fit"`
		Reason string `json:"reason"`
	} `json:"seniority"`
	Location struct {
		Fit    string `json:"fit"`
		Reason string `json:"reason"`
	} `json:"location"`
	Thin bool `json:"thin"`
}

func scoreShortReason(text string) string {
	units := utf16.Encode([]rune(trim(text)))
	if len(units) > 300 {
		units = units[:300]
	}
	return string(utf16.Decode(units))
}
func scoringScaleLevel(value float64, levels int, reason string, fallback []string) store.LevelAnswer {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		value = 0
	}
	level := math.Min(float64(levels-1), math.Max(0, math.Round(value)))
	text := scoreShortReason(reason)
	if text == "" {
		text = fallback[int(level)]
	}
	return store.LevelAnswer{Value: level / float64(levels-1), Reason: text}
}

func scoreFactorsFrom(response scoreModelResponse, lines []string) (store.FactorAnswers, error) {
	if !map[string]bool{"far-below": true, "below": true, "fits": true, "above": true, "far-above": true}[response.Seniority.Fit] || !map[string]bool{"fits": true, "stretch": true, "cannot": true}[response.Location.Fit] {
		return store.FactorAnswers{}, fmt.Errorf("%s: factor labels", ErrInvalidOutput)
	}
	seen := map[int]int{}
	for index, entry := range response.Requirements {
		if _, exists := seen[entry.Line]; !exists {
			if entry.Line < 0 || entry.Line >= len(lines) {
				continue
			}
			seen[entry.Line] = index
		}
	}
	answers := store.FactorAnswers{Requirements: []store.RequirementAnswer{}, Thin: response.Thin}
	for index, text := range lines {
		position, found := seen[index]
		if !found {
			continue
		}
		entry := response.Requirements[position]
		if entry.Kind != "must" && entry.Kind != "nice" && entry.Kind != "other" {
			return store.FactorAnswers{}, fmt.Errorf("%s: requirement label", ErrInvalidOutput)
		}
		if entry.Kind == "other" {
			continue
		}
		var evidence, skill *string
		if entry.Covered && scoreShortReason(entry.Evidence) != "" {
			value := trim(entry.Evidence)
			if len(utf16.Encode([]rune(value))) > 120 {
				value = string(utf16.Decode(utf16.Encode([]rune(value))[:120]))
			}
			evidence = &value
		}
		if trimmed := trim(entry.Skill); trimmed != "" {
			if len(utf16.Encode([]rune(trimmed))) > 60 {
				trimmed = string(utf16.Decode(utf16.Encode([]rune(trimmed))[:60]))
			}
			skill = &trimmed
		}
		answers.Requirements = append(answers.Requirements, store.RequirementAnswer{Text: text, MustHave: entry.Kind == "must", Covered: entry.Covered, Evidence: evidence, Skill: skill})
	}
	work := []string{"Your paid work so far is in a different field.", "Your paid work is loosely related: this job's main work would be new to you.", "You've done similar work, in another setting or with other tools.", "You've done this kind of work before, in a comparable role."}
	extra := []string{"None of your projects, volunteering, certifications or other activities relate to this job.", "Some of your extra activities are loosely related to this job.", "Your extra activities show skills or interests this job asks for.", "Your extra activities show this job's main work, or a credential it asks for."}
	education := []string{"The posting asks for education yours doesn't meet.", "Your education partly meets what the posting asks for.", "Your education meets what the posting asks for, or it asks for none in particular."}
	answers.Work = scoringScaleLevel(response.Work.Level, 4, response.Work.Reason, work)
	answers.Extra = scoringScaleLevel(response.Extra.Level, 4, response.Extra.Reason, extra)
	answers.Education = scoringScaleLevel(response.Education.Level, 3, response.Education.Reason, education)
	seniority := map[string]string{"far-below": "The role is far below the levels this profile is for.", "below": "The role is a step below the levels this profile is for.", "fits": "The role's level is within the levels this profile is for.", "above": "The role is a step above the levels this profile is for.", "far-above": "The role is far above the levels this profile is for."}
	location := map[string]string{"fits": "You can work where and how this job is.", "stretch": "Where this job is would take a stretch, or the posting is unclear about where the job is.", "cannot": "This job is somewhere this profile can't work."}
	answers.SeniorityFit = response.Seniority.Fit
	answers.SeniorityReason = scoreShortReason(response.Seniority.Reason)
	answers.LocationFit = response.Location.Fit
	answers.LocationReason = scoreShortReason(response.Location.Reason)
	if answers.SeniorityReason == "" {
		answers.SeniorityReason = seniority[response.Seniority.Fit]
	}
	if answers.LocationReason == "" {
		answers.LocationReason = location[response.Location.Fit]
	}
	return answers, nil
}

// ScoreMobilePosition performs the selected AI scorer task after a real
// source/provider reservation and lets the store compute and save its factors.
func (factory *UnitFactory) ScoreMobilePosition(ctx context.Context, execution store.MobileScoreExecution, before jobs.BeforeProvider) (store.ScoreAnswer, error) {
	if execution.JobID == "" || execution.Scorer != "AI" || before == nil {
		return store.ScoreAnswer{}, fmt.Errorf("%s: mobile score ownership", ErrConfiguration)
	}
	selection, err := factory.ScoringConfig(ctx)
	if err != nil {
		return store.ScoreAnswer{}, err
	}
	if selection.Scorer != "AI" {
		return store.ScoreAnswer{}, fmt.Errorf("%s: scoring provider is not supported by this worker", ErrConfiguration)
	}
	source, err := factory.Store.MobileScoreSource(ctx, execution)
	if err != nil {
		return store.ScoreAnswer{}, err
	}
	profile, err := scoringProfileState(execution, source, time.Now().UTC())
	if err != nil {
		return store.ScoreAnswer{}, err
	}
	if err := before(ctx); err != nil {
		return store.ScoreAnswer{}, err
	}
	provider := factory.createProvider(selection.Provider)
	return scoreMobilePosition(ctx, provider, execution, source, profile)
}
