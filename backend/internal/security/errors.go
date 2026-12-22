// Package security provides defense-in-depth HTTP security middleware,
// cryptographic token helpers, trusted-proxy client IP extraction, sanitized
// JSON error responses, strict JSON decoding, and bounded-memory token-bucket
// rate limiting for the Reqora Go API server.
package security

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"

	"reqora/backend/internal/logger"
)

// APIError represents a client-safe HTTP error payload with a machine-readable
// snake_case code and a generic human-readable message that never exposes
// internal implementation details.
type APIError struct {
	Status  int
	Code    string
	Message string
}

// Error implements the standard error interface using the safe error code and
// message.
func (e *APIError) Error() string {
	if e == nil {
		return ""
	}
	return e.Code + ": " + e.Message
}

// errorEnvelope is the canonical JSON wire format returned for API errors.
type errorEnvelope struct {
	Error errorBody `json:"error"`
}

// errorBody holds the safe client-facing error code and message.
type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Canonical client-safe API error values reused across middleware and handlers.
var (
	ErrBadRequest           = &APIError{Status: http.StatusBadRequest, Code: "bad_request", Message: "The request is invalid."}
	ErrInvalidJSON          = &APIError{Status: http.StatusBadRequest, Code: "invalid_json", Message: "Request body must be valid JSON."}
	ErrUnauthorized         = &APIError{Status: http.StatusUnauthorized, Code: "unauthorized", Message: "Authentication is required."}
	ErrForbidden            = &APIError{Status: http.StatusForbidden, Code: "forbidden", Message: "You do not have permission to perform this action."}
	ErrInvalidOrigin        = &APIError{Status: http.StatusForbidden, Code: "invalid_origin", Message: "Request origin is not allowed."}
	ErrCSRFFailed           = &APIError{Status: http.StatusForbidden, Code: "csrf_validation_failed", Message: "Invalid or missing CSRF token."}
	ErrNotFound             = &APIError{Status: http.StatusNotFound, Code: "not_found", Message: "The requested resource was not found."}
	ErrConflict             = &APIError{Status: http.StatusConflict, Code: "conflict", Message: "The request conflicts with the current resource state."}
	ErrPayloadTooLarge      = &APIError{Status: http.StatusRequestEntityTooLarge, Code: "payload_too_large", Message: "Request body exceeds the maximum allowed size."}
	ErrUnsupportedMediaType = &APIError{Status: http.StatusUnsupportedMediaType, Code: "unsupported_media_type", Message: "Content-Type must be application/json."}
	ErrRateLimitExceeded    = &APIError{Status: http.StatusTooManyRequests, Code: "rate_limit_exceeded", Message: "Too many requests. Please try again later."}
	ErrInternal             = &APIError{Status: http.StatusInternalServerError, Code: "internal_error", Message: "An internal server error occurred."}
)

// NewAPIError constructs a client-safe APIError with the specified HTTP status,
// machine-readable code, and safe message.
func NewAPIError(status int, code, message string) *APIError {
	return &APIError{
		Status:  status,
		Code:    code,
		Message: message,
	}
}

// WriteAPIError serializes apiErr into the canonical JSON error envelope. If
// apiErr is nil, it falls back to ErrInternal.
func WriteAPIError(w http.ResponseWriter, apiErr *APIError) {
	if apiErr == nil {
		apiErr = ErrInternal
	}
	WriteError(w, apiErr.Status, apiErr.Code, apiErr.Message)
}

// WriteError writes a sanitized JSON error payload with the specified HTTP
// status code, machine-readable code, and safe client message.
func WriteError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(errorEnvelope{
		Error: errorBody{
			Code:    code,
			Message: message,
		},
	})
}

// HandleInternalError logs a redacted server-side diagnostic entry for an
// unexpected error and responds with a generic HTTP 500 JSON error without
// leaking SQL messages, DSNs, credentials, or stack traces.
func HandleInternalError(w http.ResponseWriter, r *http.Request, log *slog.Logger, err error) {
	if log != nil {
		method := ""
		path := ""
		if r != nil {
			method = r.Method
			path = r.URL.Path
		}
		errMsg := ""
		if err != nil {
			errMsg = redactErrorString(err.Error())
		}
		log.Error("internal api error",
			"method", method,
			"path", path,
			"error", errMsg,
		)
	}
	WriteAPIError(w, ErrInternal)
}

// DecodeJSON enforces application/json Content-Type, decodes a single JSON
// value into dst with DisallowUnknownFields enabled, and writes a sanitized
// 400/413/415 JSON error response when decoding fails.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	if r == nil || r.Body == nil {
		WriteAPIError(w, ErrInvalidJSON)
		return ErrInvalidJSON
	}

	ct := strings.TrimSpace(r.Header.Get("Content-Type"))
	if ct == "" {
		WriteAPIError(w, ErrUnsupportedMediaType)
		return ErrUnsupportedMediaType
	}
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil || !strings.EqualFold(mediaType, "application/json") {
		WriteAPIError(w, ErrUnsupportedMediaType)
		return ErrUnsupportedMediaType
	}

	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	if err := dec.Decode(dst); err != nil {
		apiErr := classifyJSONError(err)
		WriteAPIError(w, apiErr)
		return apiErr
	}

	// Ensure no trailing garbage or second JSON value exists after the payload.
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		apiErr := classifyJSONError(err)
		if err == nil {
			apiErr = ErrInvalidJSON
		}
		WriteAPIError(w, apiErr)
		return apiErr
	}

	return nil
}

// classifyJSONError maps decoder and body-limit errors to client-safe APIError
// values without echoing Go struct names, field types, or raw offsets.
func classifyJSONError(err error) *APIError {
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		return ErrPayloadTooLarge
	}
	return ErrInvalidJSON
}

// redactErrorString strips embedded PostgreSQL DSN credentials from arbitrary
// diagnostic strings before server-side logging.
func redactErrorString(raw string) string {
	lower := strings.ToLower(raw)
	if !strings.Contains(lower, "postgres://") &&
		!strings.Contains(lower, "postgresql://") &&
		!strings.Contains(lower, "password=") {
		return raw
	}
	fields := strings.Fields(raw)
	for i, f := range fields {
		fl := strings.ToLower(f)
		if strings.HasPrefix(fl, "postgres://") || strings.HasPrefix(fl, "postgresql://") || strings.Contains(fl, "password=") {
			fields[i] = logger.RedactDSN(f)
		}
	}
	return strings.Join(fields, " ")
}
