package ai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
)

type localProvider struct {
	config    ProviderConfig
	root      string
	discovery *jsonTransport
}

var localFlavours = struct {
	sync.Mutex
	values map[string]string
}{values: map[string]string{}}

func newLocal(config ProviderConfig, version string) *localProvider {
	root := strings.TrimRight(config.BaseURL, "/")
	root = strings.TrimSuffix(root, "/v1")
	return &localProvider{config: config, root: root, discovery: newTransport(config.Timeout, config.APIKey != "")}
}

func (provider *localProvider) chat(ctx context.Context, call chatCall) (chatAnswer, error) {
	flavour, err := provider.flavour(ctx)
	if err != nil {
		return chatAnswer{}, err
	}
	if flavour == "ollama" {
		return newOllama(provider.config).chat(ctx, call)
	}
	config := provider.config
	config.BaseURL = provider.root + "/v1"
	return newOpenAI(config, "").chat(ctx, call)
}

func (provider *localProvider) flavour(ctx context.Context) (string, error) {
	localFlavours.Lock()
	flavour := localFlavours.values[provider.root]
	localFlavours.Unlock()
	if flavour != "" {
		return flavour, nil
	}
	probe, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var response struct {
		Version any `json:"version"`
	}
	err := provider.discovery.doJSON(probe, http.MethodGet, provider.root+"/api/version", provider.headers(), nil, &response)
	var failure *ProviderError
	if err != nil && (!errors.As(err, &failure) || failure.status != http.StatusNotFound) {
		return "", err
	}
	flavour = "openai"
	if _, ok := response.Version.(string); ok {
		flavour = "ollama"
	}
	localFlavours.Lock()
	if len(localFlavours.values) > 128 {
		localFlavours.values = map[string]string{}
	}
	localFlavours.values[provider.root] = flavour
	localFlavours.Unlock()
	return flavour, nil
}

func (provider *localProvider) headers() http.Header {
	headers := http.Header{}
	if provider.config.APIKey != "" {
		headers.Set("Authorization", "Bearer "+provider.config.APIKey)
	}
	return headers
}

func localJSONSchema(value json.RawMessage) map[string]any {
	var schema map[string]any
	_ = json.Unmarshal(value, &schema)
	return schema
}
