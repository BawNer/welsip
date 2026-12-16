package gwanrt

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// ValidationError represents a compile-time generated input validation failure (HTTP 400).
type ValidationError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("validation failed on %s: %s", e.Field, e.Message)
}

// NewValidationError builds a ValidationError for a given field.
func NewValidationError(field, msg string) *ValidationError {
	return &ValidationError{Field: field, Message: msg}
}

type errorEnvelope struct {
	Error   string `json:"error"`
	Code    string `json:"code,omitempty"`
	Field   string `json:"field,omitempty"`
	Message string `json:"message"`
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

// WriteError maps DomainError / ValidationError / generic errors to a JSON HTTP response.
func WriteError(w http.ResponseWriter, err error) {
	status := HTTPStatusOf(err)
	resp := errorEnvelope{
		Error:   http.StatusText(status),
		Message: err.Error(),
	}
	var de *DomainError
	if errors.As(err, &de) {
		resp.Code = de.Code
		resp.Message = de.Message
	}
	var ve *ValidationError
	if errors.As(err, &ve) {
		resp.Code = "VALIDATION_ERROR"
		resp.Field = ve.Field
		resp.Message = ve.Message
	}
	WriteJSON(w, status, resp)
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
