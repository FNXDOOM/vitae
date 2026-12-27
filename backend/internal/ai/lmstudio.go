package ai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
)

type lmStudioProvider struct {
	config     ProviderConfig
	root       string
	compatible *openAIProvider
	transport  *jsonTransport
}

type lmStudioLoading struct {
	sync.Mutex
	calls map[string]chan struct{}
}

var lmStudioLoads = lmStudioLoading{calls: map[string]chan struct{}{}}

func newLMStudio(config ProviderConfig) *lmStudioProvider {
	root := strings.TrimRight(config.BaseURL, "/")
	for _, suffix := range []string{"/api/v1", "/v1"} {
		root = strings.TrimSuffix(root, suffix)
	}
	config.BaseURL = root + "/v1"
	return &lmStudioProvider{config: config, root: root,
		compatible: newOpenAI(config, ""), transport: newTransport(config.Timeout, config.APIKey != "")}
}

func (provider *lmStudioProvider) chat(ctx context.Context, call chatCall) (chatAnswer, error) {
	if err := provider.ready(ctx, provider.config.Model); err != nil {
		return chatAnswer{}, err
	}
	answer, err := provider.compatible.chat(ctx, call)
	if err != nil || !answer.CutOff || !answer.Thought {
		return answer, err
	}
	// The legacy LM Studio path expands its bounded context once for thinking,
	// then falls back to reasoning disabled without changing the unit fence.
	expanded := call
	expanded.MaxTokens += 4096
	answer, err = provider.compatible.chat(ctx, expanded)
	if err != nil || !answer.CutOff || !answer.Thought {
		return answer, err
	}
	fallback := call
	fallback.Request.Effort = "low"
	return provider.compatible.chat(ctx, fallback)
}

func (provider *lmStudioProvider) ready(ctx context.Context, model string) error {
	models, err := provider.models(ctx)
	if err != nil || models == nil {
		return err
	}
	var selected *lmStudioModel
	for i := range models {
		candidate := &models[i]
		if candidate.Key == model {
			selected = candidate
			break
		}
		for _, loaded := range candidate.LoadedInstances {
			if loaded.ID == model {
				selected = candidate
				break
			}
		}
		if selected != nil {
			break
		}
	}
	if selected == nil || selected.Type != "llm" {
		return &ProviderError{Kind: ErrModel, model: model}
	}
	needed := 16384
	if selected.MaxContextLength != nil && *selected.MaxContextLength < needed {
		needed = *selected.MaxContextLength
	}
	smallest := needed
	if len(selected.LoadedInstances) > 0 {
		for _, loaded := range selected.LoadedInstances {
			length := needed
			if loaded.Config.ContextLength != nil {
				length = *loaded.Config.ContextLength
			}
			if length < smallest {
				smallest = length
			}
		}
		if smallest >= needed {
			return nil
		}
		return fmt.Errorf("%w: the selected LM Studio model has insufficient context", ErrConfiguration)
	}
	key := provider.root + " " + selected.Key
	lmStudioLoads.Lock()
	owner := false
	existing := lmStudioLoads.calls[key]
	if existing == nil {
		existing = make(chan struct{})
		lmStudioLoads.calls[key] = existing
		owner = true
	}
	lmStudioLoads.Unlock()
	if !owner {
		select {
		case <-existing:
			return provider.ready(ctx, model)
		case <-ctx.Done():
			return classNetworkError(ctx, ctx.Err())
		}
	}
	err = provider.transport.doJSON(ctx, http.MethodPost, provider.root+"/api/v1/models/load", provider.headers(), map[string]any{"model": selected.Key, "context_length": needed}, nil)
	lmStudioLoads.Lock()
	delete(lmStudioLoads.calls, key)
	lmStudioLoads.Unlock()
	close(existing)
	return err
}

type lmStudioModel struct {
	Type             string `json:"type"`
	Key              string `json:"key"`
	MaxContextLength *int   `json:"max_context_length"`
	LoadedInstances  []struct {
		ID     string `json:"id"`
		Config struct {
			ContextLength *int `json:"context_length"`
		} `json:"config"`
	} `json:"loaded_instances"`
}

func (provider *lmStudioProvider) models(ctx context.Context) ([]lmStudioModel, error) {
	var result struct {
		Models []lmStudioModel `json:"models"`
	}
	err := provider.transport.doJSON(ctx, http.MethodGet, provider.root+"/api/v1/models", provider.headers(), nil, &result)
	var failure *ProviderError
	if errors.As(err, &failure) && failure.status == http.StatusNotFound {
		return nil, nil
	}
	if err == nil && result.Models == nil {
		return nil, nil
	}
	return result.Models, err
}

func (provider *lmStudioProvider) headers() http.Header {
	headers := http.Header{}
	if provider.config.APIKey != "" {
		headers.Set("Authorization", "Bearer "+provider.config.APIKey)
	}
	return headers
}
