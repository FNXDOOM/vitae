package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type CompletionRequest struct {
	Task, System string
	Messages     []ChatMessage
	Creativity   string
	Effort       string
	SchemaName   string
	Schema       json.RawMessage
	MaxTokens    int
}

type CompletionResponse struct {
	Text string
	Data map[string]any
}

type Provider interface {
	Kind() string
	Model() string
	Complete(context.Context, CompletionRequest) (CompletionResponse, error)
}

type ErrorKind string

const (
	ErrUnreachable   ErrorKind = "unreachable"
	ErrAuth          ErrorKind = "auth"
	ErrModel         ErrorKind = "model"
	ErrRateLimited   ErrorKind = "rate-limited"
	ErrBusy          ErrorKind = "busy"
	ErrTimeout       ErrorKind = "timeout"
	ErrTooLong       ErrorKind = "too-long"
	ErrCancelled     ErrorKind = "cancelled"
	ErrInvalidOutput ErrorKind = "invalid-output"
	ErrCutOff        ErrorKind = "cut-off"
	ErrProvider      ErrorKind = "provider"
	ErrConfig        ErrorKind = "config"
)

type ProviderError struct {
	Kind    ErrorKind
	model   string
	hint    string
	status  int
	headers http.Header
}

func (e *ProviderError) Error() string {
	switch e.Kind {
	case ErrUnreachable:
		return "couldn't reach the provider"
	case ErrAuth:
		return "the provider rejected its API key"
	case ErrModel:
		return "the provider model is unavailable"
	case ErrRateLimited:
		return "provider rate-limited"
	case ErrBusy:
		return "provider busy"
	case ErrTimeout:
		return "provider timed out"
	case ErrTooLong:
		return "prompt exceeds the model's context"
	case ErrCancelled:
		return "cancelled"
	case ErrInvalidOutput:
		return "invalid provider structured answer"
	case ErrCutOff:
		return "model response exceeded its token budget"
	default:
		return "provider request failed"
	}
}
func (e *ProviderError) statusCode() int { return e.status }
func errorHint(err error) string {
	var target *ProviderError
	if errors.As(err, &target) {
		return target.hint
	}
	return ""
}

// jsonTransport prevents credential forwarding across authorities and caps
// every response. hint is internal protocol metadata, never public text.
type jsonTransport struct{ client *http.Client }

func newTransport(timeout time.Duration, _ bool) *jsonTransport {
	base, _ := http.DefaultTransport.(*http.Transport)
	if base == nil {
		base = &http.Transport{}
	}
	clone := base.Clone()
	clone.MaxIdleConnsPerHost = 4
	clone.IdleConnTimeout = 30 * time.Second
	clone.TLSHandshakeTimeout = 15 * time.Second
	client := &http.Client{Transport: clone, Timeout: timeout}
	client.CheckRedirect = func(to *http.Request, previous []*http.Request) error {
		// Even keyless local models receive private profile and document data.
		if len(previous) == 0 || len(previous) > 3 || to.Response == nil ||
			(to.Response.StatusCode != 307 && to.Response.StatusCode != 308) ||
			to.URL.User != nil || to.URL.Scheme != previous[0].URL.Scheme ||
			!strings.EqualFold(to.URL.Host, previous[0].URL.Host) || to.Method != previous[0].Method {
			return http.ErrUseLastResponse
		}
		return nil
	}
	return &jsonTransport{client: client}
}

func (transport *jsonTransport) doJSON(ctx context.Context, method, endpoint string, headers http.Header, body any, output any) error {
	var payload io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode provider request: %w", err)
		}
		payload = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, payload)
	if err != nil {
		return &ProviderError{Kind: ErrConfig, hint: "request construction"}
	}
	req.Header.Set("Accept", "application/json")
	for key, values := range headers {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := transport.client.Do(req)
	if err != nil {
		return classNetworkError(ctx, err)
	}
	defer response.Body.Close()
	const maxResponse = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxResponse+1))
	if err != nil {
		return &ProviderError{Kind: ErrUnreachable, status: response.StatusCode}
	}
	if len(raw) > maxResponse {
		return &ProviderError{Kind: ErrProvider, status: response.StatusCode, hint: "response too large"}
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		err := providerFailure(response.StatusCode, raw)
		var target *ProviderError
		if errors.As(err, &target) {
			target.headers = response.Header.Clone()
		}
		return err
	}
	if output != nil && json.Unmarshal(raw, output) != nil {
		return &ProviderError{Kind: ErrProvider, status: response.StatusCode, hint: "invalid response envelope"}
	}
	return nil
}

func classNetworkError(ctx context.Context, err error) error {
	if ctx.Err() == context.Canceled {
		return &ProviderError{Kind: ErrCancelled}
	}
	if ctx.Err() == context.DeadlineExceeded || errors.Is(err, context.DeadlineExceeded) {
		return &ProviderError{Kind: ErrTimeout}
	}
	var network net.Error
	if errors.As(err, &network) && network.Timeout() {
		return &ProviderError{Kind: ErrTimeout}
	}
	return &ProviderError{Kind: ErrNetwork}
}

// Keep network and credential error details private to their classification.
const ErrNetwork = ErrUnreachable

func providerFailure(status int, response []byte) error {
	hint := refusalHint(response)
	lower := strings.ToLower(hint)
	kind := ErrProvider
	switch status {
	case 400, 422:
		if strings.Contains(lower, "context") || strings.Contains(lower, "too long") || strings.Contains(lower, "too many tokens") || strings.Contains(lower, "maximum") && strings.Contains(lower, "tokens") || strings.Contains(lower, "token limit") || strings.Contains(lower, "exceeds") {
			kind = ErrTooLong
		}
	case 401, 403:
		kind = ErrAuth
	case 404:
		kind = ErrModel
	case 413:
		kind = ErrTooLong
	case 429:
		kind = ErrRateLimited
	case 503, 529:
		kind = ErrBusy
	}
	if strings.Contains(lower, "model ") && (strings.Contains(lower, "not found") || strings.Contains(lower, "pull the model")) {
		kind = ErrModel
	}
	if len(hint) > 500 {
		hint = hint[:500]
	}
	return &ProviderError{Kind: kind, status: status, hint: hint}
}

func refusalHint(response []byte) string {
	var raw map[string]any
	if json.Unmarshal(response, &raw) != nil {
		return ""
	}
	var builder strings.Builder
	for name, value := range raw {
		if name == "error" {
			switch object := value.(type) {
			case string:
				builder.WriteString(object)
			case map[string]any:
				for _, key := range strings.Split("message,type,code,metadata.raw", ",") {
					var child any = object
					for _, part := range strings.Split(key, ".") {
						object, _ := child.(map[string]any)
						child = object[part]
					}
					switch value := child.(type) {
					case string:
						builder.WriteByte(' ')
						builder.WriteString(value)
					case float64:
						builder.WriteByte(' ')
						builder.WriteString(strconv.FormatFloat(value, 'f', -1, 64))
					}
				}
			}
		}
	}
	return builder.String()
}
