package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

const (
	regenerationRequestTimeout   = 15 * time.Second
	maxRegenerationResponseBytes = 64 * 1024
	regenerationOperationStart   = "start"
	regenerationOperationStatus  = "status"
	regenerationOutcomeRewritten = "rewritten"
	regenerationOutcomeChanged   = "changed"
)

var (
	errRegenerationUnavailable       = errors.New("regeneration backend unavailable")
	errInvalidRegenerationProjection = errors.New("invalid regeneration projection")
)

type regenerationInternalStart struct {
	Operation                string              `json:"operation"`
	ProfileID                string              `json:"profileId"`
	ApplicationID            string              `json:"applicationId"`
	Kind                     domain.DocumentKind `json:"kind"`
	UnitID                   string              `json:"unitId"`
	ExpectedDocumentRevision string              `json:"expectedDocumentRevision"`
	IdempotencyKey           string              `json:"idempotencyKey"`
}

type regenerationInternalStatus struct {
	Operation     string              `json:"operation"`
	ProfileID     string              `json:"profileId"`
	ApplicationID string              `json:"applicationId"`
	Kind          domain.DocumentKind `json:"kind"`
	UnitID        string              `json:"unitId"`
	JobID         string              `json:"jobId"`
}

type regenerationVersion struct {
	ID        string                `json:"id"`
	CreatedAt regenerationTimestamp `json:"createdAt"`
}

type regenerationProjection struct {
	JobID                string                `json:"jobId"`
	Status               string                `json:"status"`
	Step                 *string               `json:"step"`
	Error                *string               `json:"error"`
	JobRevision          regenerationTimestamp `json:"jobRevision"`
	Retryable            *bool                 `json:"retryable"`
	OutcomeUnknown       *bool                 `json:"outcomeUnknown"`
	DocumentRevision     regenerationTimestamp `json:"documentRevision"`
	CurrentLatestVersion *regenerationVersion  `json:"currentLatestVersion"`
	Outcome              *string               `json:"outcome"`
}

type regenerationTimestamp string

func (t *regenerationTimestamp) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return errInvalidRegenerationProjection
	}
	parsed, err := domain.ParseDocumentRevision(value)
	if err != nil {
		return errInvalidRegenerationProjection
	}
	*t = regenerationTimestamp(parsed.Format(time.RFC3339Nano))
	return nil
}

func (t regenerationTimestamp) MarshalJSON() ([]byte, error) {
	if t == "" {
		return nil, errInvalidRegenerationProjection
	}
	return json.Marshal(string(t))
}

func (p regenerationProjection) valid() bool {
	if !validID(p.JobID) {
		return false
	}
	if p.JobRevision == "" || p.DocumentRevision == "" {
		return false
	}
	if p.Retryable == nil || *p.Retryable {
		return false
	}
	if p.OutcomeUnknown == nil {
		return false
	}
	switch p.Status {
	case "QUEUED", "RUNNING", "DONE", "FAILED":
	default:
		return false
	}
	if (p.Status == "DONE") != (p.Outcome != nil) {
		return false
	}
	if p.Outcome != nil {
		switch *p.Outcome {
		case regenerationOutcomeRewritten, regenerationOutcomeChanged:
		default:
			return false
		}
	}
	if p.CurrentLatestVersion != nil {
		latest := p.CurrentLatestVersion
		if !validID(latest.ID) || latest.CreatedAt == "" {
			return false
		}
	}
	return true
}

func validRegenerationProjectionKeys(data []byte) bool {
	required := [...]string{
		"jobId",
		"status",
		"step",
		"error",
		"jobRevision",
		"retryable",
		"outcomeUnknown",
		"documentRevision",
		"currentLatestVersion",
		"outcome",
	}
	fields := make(map[string]json.RawMessage, len(required))
	if err := json.Unmarshal(data, &fields); err != nil {
		return false
	}
	if len(fields) != len(required) {
		return false
	}
	for _, key := range required {
		if _, present := fields[key]; !present {
			return false
		}
	}
	return true
}

type regenerationInternalResult struct {
	projection regenerationProjection
	status     int
	replayed   bool
}

type regenerationInternalStatusError struct {
	status int
}

func (e *regenerationInternalStatusError) Error() string {
	return "regeneration internal request rejected"
}

func newRegenerationHTTPClient() *http.Client {
	return &http.Client{
		Timeout:   regenerationRequestTimeout,
		Transport: &http.Transport{},
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (s *Server) callRegenerationInternal(
	ctx context.Context,
	authorization string,
	payload any,
) (regenerationInternalResult, error) {
	var result regenerationInternalResult
	reply, err := s.postMobileInternal(ctx, authorization, auth.MobileInternalPath, payload)
	if err != nil {
		return result, err
	}
	if !validRegenerationProjectionKeys(reply.body) {
		return result, errRegenerationUnavailable
	}
	decoder := json.NewDecoder(bytes.NewReader(reply.body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result.projection); err != nil {
		return regenerationInternalResult{}, errRegenerationUnavailable
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) || !result.projection.valid() {
		return regenerationInternalResult{}, errRegenerationUnavailable
	}
	result.status = reply.status
	result.replayed = reply.replayed
	return result, nil
}

type internalReply struct {
	status   int
	replayed bool
	body     []byte
	filename string
}

func (s *Server) postMobileInternal(ctx context.Context, authorization, path string, payload any) (internalReply, error) {
	var result internalReply
	rawBody, err := json.Marshal(payload)
	if err != nil || s.internalClient == nil {
		return result, errRegenerationUnavailable
	}
	nonce, err := auth.NewMobileInternalNonce()
	if err != nil {
		return result, errRegenerationUnavailable
	}
	timestamp := s.now().UTC().Unix()
	signed := auth.MobileInternalRequest{
		Method:        http.MethodPost,
		Path:          path,
		Timestamp:     timestamp,
		Nonce:         nonce,
		Authorization: authorization,
		Body:          rawBody,
	}
	signature, err := s.auth.SignMobileInternalRequest(signed)
	if err != nil {
		return result, errRegenerationUnavailable
	}
	endpoint := strings.TrimSuffix(s.config.NextInternalURL, "/") + signed.Path
	outgoing, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return result, errRegenerationUnavailable
	}
	outgoing.Header.Set("Content-Type", "application/json")
	outgoing.Header.Set("Authorization", authorization)
	outgoing.Header.Set("X-Dossier-Internal-Timestamp", strconv.FormatInt(timestamp, 10))
	outgoing.Header.Set("X-Dossier-Internal-Nonce", nonce)
	outgoing.Header.Set("X-Dossier-Internal-Signature", signature)
	response, err := s.internalClient.Do(outgoing)
	if err != nil {
		if response != nil && response.Body != nil {
			_ = response.Body.Close()
		}
		return result, errRegenerationUnavailable
	}
	defer response.Body.Close()
	pdf := path == auth.MobileReadPath && response.Header.Get("Content-Type") == "application/pdf" && response.StatusCode == 200
	limit := maxRegenerationResponseBytes
	if pdf {
		limit = 16 << 20
		result.filename = response.Header.Get("Content-Disposition")
	}
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, int64(limit)+1))
	if err != nil || len(responseBody) > limit {
		return result, errRegenerationUnavailable
	}
	if !pdf && !utf8.Valid(responseBody) {
		return result, errRegenerationUnavailable
	}
	if response.StatusCode >= 400 && response.StatusCode < 500 {
		return result, &regenerationInternalStatusError{status: response.StatusCode}
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return result, errRegenerationUnavailable
	}
	result.body = responseBody
	result.status = response.StatusCode
	result.replayed = response.Header.Get("Idempotency-Replayed") == "true"
	return result, nil
}
