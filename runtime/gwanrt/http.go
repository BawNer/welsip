package gwanrt

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"sort"
)

// ValidationError represents a compile-time generated input validation failure (HTTP 400).
type ValidationError struct {
	Field   string            `json:"field"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

func (e *ValidationError) Error() string {
	if len(e.Fields) > 1 {
		if e.Field != "" {
			return fmt.Sprintf("validation failed on %s (%d fields): %s", e.Field, len(e.Fields), e.Message)
		}
		return fmt.Sprintf("validation failed (%d fields)", len(e.Fields))
	}
	return fmt.Sprintf("validation failed on %s: %s", e.Field, e.Message)
}

// NewValidationError builds a ValidationError for a given field.
func NewValidationError(field, msg string) *ValidationError {
	var fields map[string]string
	if field != "" {
		fields = map[string]string{field: msg}
	}
	return &ValidationError{
		Field:   field,
		Message: msg,
		Fields:  fields,
	}
}

// NewValidationErrors builds a multi-field ValidationError with deterministic primary Field/Message.
func NewValidationErrors(fields map[string]string) *ValidationError {
	if len(fields) == 0 {
		return &ValidationError{Message: "validation failed"}
	}
	keys := make([]string, 0, len(fields))
	cp := make(map[string]string, len(fields))
	for k, v := range fields {
		keys = append(keys, k)
		cp[k] = v
	}
	sort.Strings(keys)
	first := keys[0]
	return &ValidationError{
		Field:   first,
		Message: cp[first],
		Fields:  cp,
	}
}

// ErrorWriter formats and writes an HTTP error response.
type ErrorWriter func(w http.ResponseWriter, r *http.Request, err error)

// HTTPMuxConfig configures runtime behavior of generated HTTP / RPC muxes.
type HTTPMuxConfig struct {
	ErrorWriter           ErrorWriter
	AuthErrorHandler      ErrorWriter
	Authorizer            Authorizer
	RateLimitStore        RateLimitStore
	TrustedProxies        []netip.Prefix
	DisableInternalRoutes bool
}

type errorEnvelope struct {
	Error   string            `json:"error"`
	Code    string            `json:"code,omitempty"`
	Field   string            `json:"field,omitempty"`
	Fields  map[string]string `json:"fields,omitempty"`
	Message string            `json:"message"`
}

// WriteJSON serializes v as JSON with the given HTTP status code.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v == nil || status == http.StatusNoContent {
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}

// DefaultErrorWriter maps DomainError / ValidationError / generic errors to a JSON HTTP response.
func DefaultErrorWriter(w http.ResponseWriter, _ *http.Request, err error) {
	status := HTTPStatusOf(err)
	resp := errorEnvelope{
		Error:   http.StatusText(status),
		Message: err.Error(),
	}
	var de *DomainError
	if errors.As(err, &de) {
		resp.Code = de.Code
		resp.Message = de.Message
		if len(de.Fields) > 0 {
			resp.Fields = de.Fields
		}
	}
	var ve *ValidationError
	if errors.As(err, &ve) {
		resp.Code = "VALIDATION_ERROR"
		resp.Field = ve.Field
		resp.Message = ve.Message
		if len(ve.Fields) > 0 {
			resp.Fields = ve.Fields
		}
	}
	WriteJSON(w, status, resp)
}

// WriteError maps DomainError / ValidationError / generic errors to a JSON HTTP response.
func WriteError(w http.ResponseWriter, err error) {
	DefaultErrorWriter(w, nil, err)
}

// DecodeJSON decodes a JSON request body into dst, wrapping malformed payloads as ValidationError.
func DecodeJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return NewValidationError("body", "request body is required")
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<20))
	if err := dec.Decode(dst); err != nil {
		return NewValidationError("body", "invalid JSON: "+err.Error())
	}
	return nil
}
