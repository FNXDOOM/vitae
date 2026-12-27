package ai

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/secret"
)

type ProviderKind string

const (
	Local     ProviderKind = "LOCAL"
	OpenAI    ProviderKind = "OPENAI"
	Anthropic ProviderKind = "ANTHROPIC"
	Mistral   ProviderKind = "MISTRAL"
	LMStudio  ProviderKind = "LMSTUDIO"
)

type ProviderConfig struct {
	Kind             ProviderKind
	BaseURL          string
	Model            string
	APIKey           string
	APIKeyUnreadable bool
	Timeout          time.Duration
	Thinking         string
}

type Environment struct {
	Provider, URL, Model, Key string
	Timeout                   string
}

var providerDefaults = map[ProviderKind]struct {
	URL, Model               string
	Timeout, ThinkingSeconds int
}{
	Local:     {"http://localhost:11434", "", 300, 5},
	OpenAI:    {"https://api.openai.com/v1", "", 120, 5},
	Anthropic: {"https://api.anthropic.com", "claude-sonnet-5-5", 120, 5},
	Mistral:   {"https://api.mistral.ai/v1", "mistral-small-2603", 120, 5},
	LMStudio:  {"http://host.docker.internal:1234", "", 300, 5},
}

func parseProvider(value string) (ProviderKind, bool) {
	switch ProviderKind(strings.ToUpper(value)) {
	case Local, OpenAI, Anthropic, Mistral, LMStudio:
		return ProviderKind(strings.ToUpper(value)), true
	default:
		return "", false
	}
}

func ResolveProvider(values map[string]string, env Environment, master string) (ProviderConfig, error) {
	useSaved := strings.TrimSpace(values["provider"]) != ""
	provider, known := parseProvider(values["provider"])
	if !useSaved || !known {
		provider, known = parseProvider(env.Provider)
	}
	if !known {
		provider = Local
	}
	defaults := providerDefaults[provider]
	config := ProviderConfig{Kind: provider, Thinking: "auto", Timeout: time.Duration(defaults.Timeout) * time.Second}
	base := env.URL
	model := env.Model
	if useSaved {
		base, model = values["baseUrl"], values["model"]
	}
	config.BaseURL = defaults.URL
	config.Model = defaults.Model
	if base != "" {
		config.BaseURL = base
	}
	if model != "" {
		config.Model = model
	}
	if config.Model == "" {
		return config, fmt.Errorf("%w: choose a model", ErrConfiguration)
	}
	if !validProviderURL(config.BaseURL) {
		return config, fmt.Errorf("%w: invalid provider URL", ErrConfiguration)
	}
	if values["apiKeyEnc"] != "" {
		if useSaved {
			key, err := secret.DecryptAPIKey(values["apiKeyEnc"], master)
			if err != nil {
				config.APIKeyUnreadable = true
			} else {
				config.APIKey = key
			}
		}
	}
	if env.Key != "" && (!useSaved || (values["apiKeyEnc"] == "" && strings.EqualFold(env.Provider, string(provider)) && sameProviderServer(provider, values["baseUrl"], env.URL))) {
		config.APIKey = env.Key
	}
	seconds := values["aiTimeoutSeconds"]
	if seconds == "" {
		seconds = env.Timeout
	}
	if seconds != "" {
		parsed, err := strconv.ParseFloat(seconds, 64)
		if err != nil || parsed < 5 || parsed > 3600 {
			return config, fmt.Errorf("%w: provider timeout must be from 5 to 3600 seconds", ErrConfiguration)
		}
		config.Timeout = time.Duration(parsed * float64(time.Second))
	}
	if values["aiThinking"] == "off" {
		config.Thinking = "off"
	}
	return config, nil
}

func (config ProviderConfig) Ready() error {
	if config.APIKeyUnreadable && config.Kind != Local {
		return fmt.Errorf("%w: the saved API key cannot be read", ErrConfiguration)
	}
	if config.Kind.requiresKey() && config.APIKey == "" {
		return fmt.Errorf("%w: add the provider API key", ErrConfiguration)
	}
	if config.Model == "" {
		return fmt.Errorf("%w: choose a provider model", ErrConfiguration)
	}
	return nil
}

func (kind ProviderKind) requiresKey() bool {
	return kind == Anthropic || kind == Mistral
}
func (kind ProviderKind) local() bool {
	return kind == Local || kind == LMStudio
}

var ErrConfiguration = errors.New("AI configuration")

func validProviderURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.User != nil || parsed.Hostname() == "" {
		return false
	}
	return parsed.Scheme == "http" || parsed.Scheme == "https"
}

func sameProviderServer(kind ProviderKind, left, right string) bool {
	return providerOrigin(kind, left) == providerOrigin(kind, right)
}
func providerOrigin(kind ProviderKind, raw string) string {
	if trim(raw) == "" {
		raw = providerDefaults[kind].URL
	}
	parsed, err := url.Parse(trim(raw))
	if err != nil {
		return ""
	}
	scheme := strings.ToLower(parsed.Scheme)
	host := strings.ToLower(parsed.Hostname())
	if parsed.Port() != "" && !(scheme == "https" && parsed.Port() == "443") && !(scheme == "http" && parsed.Port() == "80") {
		host += ":" + parsed.Port()
	}
	return scheme + "://" + host
}
