package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"

	"github.com/FNXDOOM/vitae/backend/internal/store"
)

type apiError struct {
	status  int
	code    string
	message string
	fields  map[string]string
}

type errorResponse struct {
	Error errorBody `json:"error"`
}

type errorBody struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

func (s *Server) writeJSON(
	writer http.ResponseWriter,
	request *http.Request,
	status int,
	value any,
) {
	payload, err := json.Marshal(value)
	if err != nil {
		s.logger.Error("response encoding failed",
			"error_type", fmt.Sprintf("%T", err),
			"request_id", writer.Header().Get("X-Request-ID"),
		)
		status = http.StatusInternalServerError
		payload = []byte(`{"error":{"code":"internal_error","message":"Unexpected server error."}}`)
	}
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(status)
	if _, err := writer.Write(append(payload, byte(10))); err != nil {
		s.logger.Error("response write failed",
			"error_type", fmt.Sprintf("%T", err),
			"request_id", writer.Header().Get("X-Request-ID"),
		)
	}
}

func (s *Server) writeAPIError(
	writer http.ResponseWriter,
	request *http.Request,
	apiErr apiError,
) {
	if apiErr.status >= 500 {
		s.logger.Error("request failed",
			"error_type", apiErr.code,
			"request_id", writer.Header().Get("X-Request-ID"),
			"path", logPath(request),
		)
	}
	s.writeJSON(writer, request, apiErr.status, errorResponse{Error: errorBody{
		Code:    apiErr.code,
		Message: apiErr.message,
		Fields:  apiErr.fields,
	}})
}

func (s *Server) storeError(writer http.ResponseWriter, request *http.Request, err error) {
	apiErr := apiError{
		status:  http.StatusInternalServerError,
		code:    "internal_error",
		message: "Unexpected server error.",
	}
	switch {
	case errors.Is(err, store.ErrValidation):
		apiErr.status = http.StatusBadRequest
		apiErr.code = "validation_error"
		apiErr.message = "Check the request fields and try again."
	case errors.Is(err, store.ErrNotFound):
		apiErr.status = http.StatusNotFound
		apiErr.code = "not_found"
		apiErr.message = "Resource not found."
	case errors.Is(err, store.ErrUnauthorized):
		apiErr.status = http.StatusUnauthorized
		apiErr.code = "unauthorized"
		apiErr.message = "Authentication failed."
	case errors.Is(err, store.ErrInvalidPairing):
		apiErr.status = http.StatusForbidden
		apiErr.code = "invalid_pairing"
		apiErr.message = "The pairing code or secret is invalid."
	case errors.Is(err, store.ErrPairingPending):
		apiErr.status = http.StatusConflict
		apiErr.code = "pairing_pending"
		apiErr.message = "Approve this pairing in Vitae first."
		writer.Header().Set("Retry-After", "2")
	case errors.Is(err, store.ErrPairingExpired):
		apiErr.status = http.StatusGone
		apiErr.code = "pairing_expired"
		apiErr.message = "This pairing expired. Start a new one."
	case errors.Is(err, store.ErrTokenLimit):
		apiErr.status = http.StatusConflict
		apiErr.code = "token_limit"
		apiErr.message = "Revoke an unused device or connector token first."
	case errors.Is(err, store.ErrLegacyExecution):
		apiErr.status = http.StatusConflict
		apiErr.code = "conflict"
		apiErr.message = "The resource changed or the request was already used. Refresh and try again."
	case errors.Is(err, store.ErrConflict):
		apiErr.status = http.StatusConflict
		apiErr.code = "conflict"
		apiErr.message = "The resource changed or the request was already used. Refresh and try again."
	case errors.Is(err, store.ErrPDFRender):
		apiErr.status = http.StatusBadGateway
		apiErr.code = "pdf_unavailable"
		apiErr.message = "The PDF could not be rendered. Try again."
	case errors.Is(err, store.ErrPDFTooLarge):
		apiErr.status = http.StatusRequestEntityTooLarge
		apiErr.code = "pdf_too_large"
		apiErr.message = "The PDF exceeds the mobile download limit."
	default:
		s.logger.Error("store request failed",
			"error_type", fmt.Sprintf("%T", err),
			"request_id", writer.Header().Get("X-Request-ID"),
			"path", logPath(request),
		)
	}
	s.writeAPIError(writer, request, apiErr)
}

func (s *Server) decodeJSON(
	writer http.ResponseWriter,
	request *http.Request,
	destination any,
	maximumBytes int64,
) *apiError {
	mediaType, _, err := mime.ParseMediaType(request.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return &apiError{status: http.StatusUnsupportedMediaType, code: "unsupported_media_type", message: "Use application/json."}
	}
	request.Body = http.MaxBytesReader(writer, request.Body, maximumBytes)
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return decodeError(err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return &apiError{status: http.StatusBadRequest, code: "invalid_json", message: "Send one JSON object."}
	}
	return nil
}

func decodeError(err error) *apiError {
	var maximumBytesError *http.MaxBytesError
	if errors.As(err, &maximumBytesError) {
		return &apiError{status: http.StatusRequestEntityTooLarge, code: "payload_too_large", message: "The JSON body is too large."}
	}
	return &apiError{status: http.StatusBadRequest, code: "invalid_json", message: "Send a valid JSON object."}
}
