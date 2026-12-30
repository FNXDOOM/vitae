package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/jobs"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

// GenerateDocument executes one validated, Go-owned document attempt. The
// caller commits its attempt/result. No provider exception escapes as content.
func (factory *UnitFactory) GenerateDocument(ctx context.Context, execution store.DocumentExecution, before jobs.BeforeDocumentProvider) (store.DocumentAnswer, error) {
	if execution.Scope.JobID == "" || execution.AttemptRevision < 1 || execution.Changed || before == nil {
		return store.DocumentAnswer{}, fmt.Errorf("%s: prepared document execution and provider reservation required", ErrConfig)
	}
	if execution.TargetUnitID != "" && (!factory.TargetedRefinement || execution.Operation != store.DocumentRefine) {
		return store.DocumentAnswer{}, store.ErrConflict
	}
	if execution.Operation == store.DocumentAsk && (!factory.DocumentQuestions || execution.Scope.Kind != store.QuestionScope || execution.Original != nil) {
		return store.DocumentAnswer{}, store.ErrConflict
	}
	if execution.Operation == store.CheckRequirements {
		if execution.Scope.Kind != store.RequirementsScope || execution.SourceFingerprint == "" {
			return store.DocumentAnswer{}, store.ErrConflict
		}
		selection, err := factory.scoringConfig(execution.RequirementSettings())
		if err != nil {
			return store.DocumentAnswer{}, err
		}
		if selection.Scorer != "AI" {
			return store.DocumentAnswer{}, fmt.Errorf("%s: unsupported scorer", ErrConfiguration)
		}
		score := store.MobileScoreExecution{Scorer: "AI"}
		candidate, err := scoringProfileState(score, execution.Scoring, time.Now().UTC())
		if err != nil {
			return store.DocumentAnswer{}, err
		}
		if err := before(ctx, execution); err != nil {
			return store.DocumentAnswer{}, err
		}
		answer, err := scoreMobilePosition(ctx, factory.createProvider(selection.Provider), score, execution.Scoring, candidate)
		if err != nil {
			return store.DocumentAnswer{}, err
		}
		return store.DocumentAnswer{PromptVersion: answer.ScoredWith, Requirements: answer.Fit.Breakdown.Requirements}, nil
	}
	var refinement RefinementInput
	if execution.Operation == store.DocumentRefineSet {
		approved, err := execution.SetWording()
		if err != nil {
			return store.DocumentAnswer{}, err
		}
		refinement = RefinementInput{Viewing: store.DocumentSetScope, Resume: approved[domain.DocumentKindResume], Letter: approved[domain.DocumentKindCoverLetter], Email: approved[domain.DocumentKindEmail]}
	} else if execution.Operation == store.DocumentWriteEmail {
		if execution.Scope.Kind != domain.DocumentKindEmail {
			return store.DocumentAnswer{}, store.ErrConflict
		}
	} else if execution.Scope.Kind == domain.DocumentKindEmail {
		email, err := factory.Store.EmailRefinementUnits(execution)
		if err != nil {
			return store.DocumentAnswer{}, err
		}
		refinement = RefinementInput{Viewing: execution.Scope.Kind, Email: email}
	} else if execution.Operation == store.DocumentRefine {
		resume, letter, err := factory.Store.RefinementUnits(ctx, execution)
		if err != nil {
			return store.DocumentAnswer{}, err
		}
		refinement = RefinementInput{Viewing: execution.Scope.Kind, Resume: resume, Letter: letter}
	}
	values, err := factory.Store.UnitSettings(ctx)
	if err != nil {
		return store.DocumentAnswer{}, err
	}
	config, err := ResolveProvider(values, factory.environment(), factory.Secret)
	if err != nil {
		return store.DocumentAnswer{}, err
	}
	if err := config.Ready(); err != nil {
		return store.DocumentAnswer{}, err
	}
	profile, err := factory.Store.DocumentProfileSnapshot(ctx, execution)
	if err != nil {
		return store.DocumentAnswer{}, err
	}
	execution.SourceFingerprint = profile.Fingerprint
	job, err := parseDocumentJob(execution.Extracted, execution.Match, execution.PostingText)
	if err != nil {
		return store.DocumentAnswer{}, err
	}
	if job.Details.Company == "" {
		job.Details.Company = execution.Company
	}
	if job.Details.Location == "" {
		job.Details.Location = execution.Location
	}
	options := defaultTaskOptions(values)
	if execution.Operation == store.DocumentAsk || execution.Operation == store.PrepareInterview || execution.Operation == store.WriteMessage {
		if execution.Language != "" {
			options.Language = execution.Language
		}
	} else {
		options.Language = languageForDocument(execution, options, job.Details.Language)
	}
	parsed, err := ParseProfile(profile.Raw)
	if err != nil {
		return store.DocumentAnswer{}, err
	}
	if before != nil {
		if err := before(ctx, execution); err != nil {
			return store.DocumentAnswer{}, err
		}
	}
	provider := factory.createProvider(config)
	switch execution.Operation {
	case store.WriteMessage:
		return writeMessage(ctx, provider, parsed, execution, job, options)
	case store.PrepareInterview:
		return prepareInterview(ctx, provider, parsed, execution, job, options)
	case store.DocumentWriteEmail:
		return writeEmail(ctx, provider, parsed, execution, job, options)
	case store.DocumentGenerate:
		return factory.generateDocument(ctx, provider, parsed, execution, profile, job, options)
	case store.DocumentRefine, store.DocumentRefineSet:
		return refineComplete(ctx, provider, refinement, parsed, execution, job, options)
	case store.DocumentAsk:
		return answerQuestion(ctx, provider, parsed, execution, job, options)
	default:
		return store.DocumentAnswer{}, fmt.Errorf("%s: unsupported document task", ErrModel)
	}
}

func (factory *UnitFactory) generateDocument(ctx context.Context, provider Provider, profile *Profile, execution DocumentExecution, snapshot store.DocumentProfile, job documentJob, options TaskOptions) (DocumentAnswer, error) {
	if execution.Scope.Kind == domain.DocumentKindCoverLetter {
		answer, err := letterComplete(ctx, provider, profile, execution, job, options)
		if err != nil {
			return store.DocumentAnswer{}, err
		}
		statement := ""
		for _, unit := range answer.Units {
			if !isFrameUnit(unit.ID) {
				statement += unit.Text + "\n"
			}
		}
		language, _ := store.ResolveDocumentLanguage(options.Language, statement)
		if language == "" {
			language = options.Language
		}
		frame, err := FrameFromProfile(snapshot.Raw, DocumentFrameInputs{Company: job.Details.Company, Location: job.Details.Location, Language: language, DateFormat: snapshot.DateFormat, Day: time.Now().UTC()}, snapshot.LinkMode)
		if err != nil {
			return store.DocumentAnswer{}, err
		}
		answer.Units = WithLetterFrame(answer.Units, frame)
		return answer, nil
	}
	if execution.Scope.Kind != domain.DocumentKindResume {
		return store.DocumentAnswer{}, fmt.Errorf("%s: unsupported document kind", ErrModel)
	}
	var sections ProfileSectionLayout
	if len(snapshot.SectionsJSON) > 0 {
		if err := json.Unmarshal(snapshot.SectionsJSON, &sections); err != nil {
			return store.DocumentAnswer{}, fmt.Errorf("%s: profile section settings", ErrInvalidOutput)
		}
	}
	preferences := ResumePreferences{ProjectsLimit: snapshot.ProjectsLimit, ItemsLimit: snapshot.ItemsLimit, KeepSkillOrder: snapshot.KeepSkillOrder, ThemeID: snapshot.ThemeID, Sections: sections}
	base := resumeWithoutOff(profile, sections)
	chosen, trimmed := ChooseResume(base, job, preferences)
	preferences.Trimmed = trimmed
	answer, err := tailoredAnswerComplete(ctx, provider, chosen, execution, job, options, preferences)
	if err != nil {
		return store.DocumentAnswer{}, err
	}
	if answer.ThemeID == "" {
		// Theme fall-back never inserts a nonexistent reference. Existing IDs
		// are already validated by the document-source loader in actual data.
		answer.ThemeID = ""
	}
	return answer, nil
}
