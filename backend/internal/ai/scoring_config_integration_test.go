//go:build integration

package ai_test

import (
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/ai"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestScoringProviderUsesOwnPurposeAndKey(t *testing.T){
	e:=storetest.New(t)
	e.Exec(`INSERT INTO "Setting" (key,value,"updatedAt") VALUES ('scorer','AI',?), ('scoringProvider','OPENAI',?), ('scoringBaseUrl','https://score.example.invalid/v1',?), ('scoringModel','score-own-model',?), ('scoringApiKeyEnc','v1.CgsMDQ4PEBESExQV.t0xj_dKi8o-LBEVloDTihH4QXKt7sz81koOAhJ48muKQA3Q',?), ('aiTimeoutSeconds','17',?), ('aiThinking','off',?)`,e.Now,e.Now,e.Now,e.Now,e.Now,e.Now,e.Now)
	factory,err:=ai.NewUnitFactory(e.Store,"fixture-master-secret","0.8.0");if err!=nil{t.Fatal(err)}
	factory.Getenv=func(name string)string{switch name{case "DOSSIER_AI_PROVIDER":return "OPENAI";case "DOSSIER_AI_URL":return "https://main.example.invalid/v1";case "DOSSIER_AI_KEY":return "main-key-not-for-scoring";case "DOSSIER_AI_MODEL":return "main-model";default:return ""}}
	selection,err:=factory.ScoringConfig(t.Context());if err!=nil{t.Fatal(err)}
	if selection.Scorer!="AI" || selection.Provider.Kind!=ai.OpenAI || selection.Provider.BaseURL!="https://score.example.invalid/v1" || selection.Provider.Model!="score-own-model" || selection.Provider.APIKey!="fixture-scoring-key" || selection.Provider.Timeout.Seconds()!=17 || selection.Provider.Thinking!="off" {t.Fatalf("selected provider = %+v (key redacted)",selection)}
	ready,err:=factory.ScoreReady(t.Context());if err!=nil||!ready{t.Fatalf("native score readiness = %v %v",ready,err)}
	config,err:=factory.ScoringConfig(t.Context());if err!=nil{t.Fatal(err)}
	if config.Provider.APIKey=="main-key-not-for-scoring"{t.Fatal("main provider key reached separate scoring selection")}
	e.Exec(`DELETE FROM "Setting" WHERE key IN ('scoringProvider','scoringApiKeyEnc','scoringBaseUrl','scoringModel')`)
	config,err=factory.ScoringConfig(t.Context());if err!=nil{t.Fatal(err)}
	if config.Provider.APIKey!="main-key-not-for-scoring" || config.Provider.Model!="main-model" {t.Fatalf("main fallback selection not retained")}
}

func TestScoringProviderDoesNotMisrouteOtherScorers(t *testing.T){
	e:=storetest.New(t)
	e.Exec(`INSERT INTO "Setting" (key,value,"updatedAt") VALUES ('scorer','JEV',?)`,e.Now)
	factory,err:=ai.NewUnitFactory(e.Store,"fixture-master-secret","0.8.0");if err!=nil{t.Fatal(err)}
	selection,err:=factory.ScoringConfig(t.Context());if err!=nil{t.Fatal(err)}
	if selection.Scorer!="JEV" || selection.Provider.APIKey!="" {t.Fatal("external scorer was incorrectly routed to AI provider")}
	ready,err:=factory.ScoreReady(t.Context());if err!=nil||ready{t.Fatalf("unsupported scorer advertised: %v %v",ready,err)}
}
