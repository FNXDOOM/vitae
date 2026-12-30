package ai

import (
	"context"
	"fmt"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/secret"
)

// SelectedScorer is a service selection, not a provider transport type.
type SelectedScorerConfig struct {
	Scorer string
	Provider ProviderConfig
}

func scoringSelection(values map[string]string, environment func(string) string) (string,error) {
	selected:=values["scorer"]
	env:=""
	if selected=="" {env=environment("DOSSIER_SCORER")}
	switch strings.ToLower(strings.TrimSpace(selected)) {
	case "ai":return "AI",nil
	case "jev":return "JEV",nil
	case "openai-decisions":return "DECISIONS",nil
	case "openrouter":return "OPENROUTER",nil
	case "":
		switch strings.ToLower(strings.TrimSpace(env)) {
		case "ai":return "AI",nil
		case "jev":return "JEV",nil
		case "openai-decisions":return "DECISIONS",nil
		case "openrouter":return "OPENROUTER",nil
		case "":return "AI",nil
		default:return "",fmt.Errorf("%s: scoring model is unavailable",ErrConfiguration)
		}
	default:return "",fmt.Errorf("%s: scoring model is unavailable",ErrConfiguration)
	}
}

// ScoringConfig selects the selected service and purpose-specific saved
// provider without exposing a main-provider secret to a different server.
func (factory *UnitFactory) ScoringConfig(ctx context.Context) (SelectedScorerConfig,error) {
	values,err:=factory.Store.UnitSettings(ctx)
	if err!=nil{return SelectedScorerConfig{},err}
	return factory.scoringConfig(values)
}

func (factory *UnitFactory) scoringConfig(values map[string]string) (SelectedScorerConfig,error) {
	selected,err:=scoringSelection(values,factory.Getenv)
	if err!=nil{return SelectedScorerConfig{},err}
	if selected!="AI" {return SelectedScorerConfig{Scorer:selected},nil}
	if values["scoringProvider"]=="" {
		config,err:=ResolveProvider(values,factory.environment(),factory.Secret)
		if err!=nil{return SelectedScorerConfig{Scorer:selected},err}
		return SelectedScorerConfig{Scorer:selected,Provider:config},config.Ready()
	}
	if _,ok:=parseProvider(values["scoringProvider"]);!ok{return SelectedScorerConfig{Scorer:selected},fmt.Errorf("%s: scoring provider",ErrConfiguration)}
	own:=map[string]string{
		"provider":values["scoringProvider"],"baseUrl":values["scoringBaseUrl"],"model":values["scoringModel"],
		"aiTimeoutSeconds":values["aiTimeoutSeconds"],"aiThinking":values["aiThinking"],
	}
	config,err:=ResolveProvider(own,Environment{Timeout:factory.environment().Timeout},factory.Secret)
	if err!=nil{return SelectedScorerConfig{Scorer:selected},err}
	if encrypted:=values["scoringApiKeyEnc"];encrypted!="" {
		config.APIKey,err=secret.DecryptScoringAPIKey(encrypted,factory.Secret)
		if err!=nil {config.APIKeyUnreadable=true}
	}
	if err:=config.Ready();err!=nil{return SelectedScorerConfig{Scorer:selected},err}
	return SelectedScorerConfig{Scorer:selected,Provider:config},nil
}

func (factory *UnitFactory) RequirementScorerReady(settings map[string]string) bool {
	config, err := factory.scoringConfig(settings)
	return err == nil && config.Scorer == "AI"
}

// ScoreReady is a local configuration/scorer check, never a live model call.
func (factory *UnitFactory) ScoreReady(ctx context.Context) (bool,error) {
	config,err:=factory.ScoringConfig(ctx)
	return config.Scorer=="AI",err
}
