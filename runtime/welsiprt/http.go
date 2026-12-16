package welsiprt

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"net/netip"
	"sort"
	"strings"
)

// DefaultMaxBodyBytes is the default 4 MiB limit applied by DecodeJSON and DecodeJSONOptional.
const DefaultMaxBodyBytes int64 = 4 << 20

// ValidationIssue describes a structured rule failure for a single field, enabling custom localization.
type ValidationIssue struct {
	Field   string `json:"field"`
	Rule    string `json:"rule"`
	Param   string `json:"param,omitempty"`
	Message string `json:"message"`
}

// ValidationError represents a compile-time generated input validation failure (HTTP 400).
type ValidationError struct {
	Field   string            `json:"field"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
	Issues  []ValidationIssue `json:"-"`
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
	var issues []ValidationIssue
	if field != "" {
		fields = map[string]string{field: msg}
		issues = []ValidationIssue{{Field: field, Rule: "custom", Message: msg}}
	}
	return &ValidationError{
		Field:   field,
		Message: msg,
		Fields:  fields,
		Issues:  issues,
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
	issues := make([]ValidationIssue, 0, len(keys))
	for _, k := range keys {
		issues = append(issues, ValidationIssue{Field: k, Rule: "custom", Message: cp[k]})
	}
	first := keys[0]
	return &ValidationError{
		Field:   first,
		Message: cp[first],
		Fields:  cp,
		Issues:  issues,
	}
}

// NewValidationIssues builds a ValidationError from structured per-field issues while preserving rule metadata.
func NewValidationIssues(issues []ValidationIssue) *ValidationError {
	if len(issues) == 0 {
		return &ValidationError{Message: "validation failed"}
	}
	cpIssues := make([]ValidationIssue, len(issues))
	copy(cpIssues, issues)
	fields := make(map[string]string, len(issues))
	keys := make([]string, 0, len(issues))
	for _, iss := range issues {
		if _, exists := fields[iss.Field]; !exists {
			fields[iss.Field] = iss.Message
			keys = append(keys, iss.Field)
		}
	}
	sort.Strings(keys)
	first := keys[0]
	return &ValidationError{
		Field:   first,
		Message: fields[first],
		Fields:  fields,
		Issues:  cpIssues,
	}
}

// IsValidEmail checks whether s is a clean email address without display names or surrounding whitespace.
func IsValidEmail(s string) bool {
	if s == "" || strings.TrimSpace(s) != s {
		return false
	}
	addr, err := mail.ParseAddress(s)
	if err != nil || addr.Address != s {
		return false
	}
	at := strings.LastIndexByte(addr.Address, '@')
	if at <= 0 || at >= len(addr.Address)-1 {
		return false
	}
	domain := addr.Address[at+1:]
	dot := strings.IndexByte(domain, '.')
	return dot > 0 && dot < len(domain)-1 && !strings.HasSuffix(domain, ".")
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
	MaxBodyBytes          int64
	MaxMultipartBytes     int64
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

var (
	// ErrInvalidJSON indicates a missing or syntactically invalid JSON request body (HTTP 400).
	ErrInvalidJSON = NewDomainError("INVALID_JSON", "invalid JSON request body", http.StatusBadRequest)
	// ErrBodyTooLarge indicates a request body exceeding configured limits / http.MaxBytesError (HTTP 413).
	ErrBodyTooLarge = NewDomainError("BODY_TOO_LARGE", "request body too large", http.StatusRequestEntityTooLarge)
	// ErrInvalidMultipart indicates a malformed multipart/form-data request body (HTTP 400).
	ErrInvalidMultipart = NewDomainError("INVALID_MULTIPART", "invalid multipart form", http.StatusBadRequest)
)

// DecodeJSON decodes a JSON request body into dst using DefaultMaxBodyBytes (4 MiB).
func DecodeJSON(r *http.Request, dst any) error {
	return DecodeJSONWithLimit(nil, r, dst, DefaultMaxBodyBytes)
}

// DecodeJSONWithLimit decodes a JSON request body into dst enforcing maxBytes (defaults to DefaultMaxBodyBytes if <= 0)
// via http.MaxBytesReader so oversized payloads return ErrBodyTooLarge (HTTP 413).
func DecodeJSONWithLimit(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	if r.Body == nil {
		return ErrInvalidJSON.WithMessage("request body is required")
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBodyBytes
	}
	reader := http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(reader)
	if err := dec.Decode(dst); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return ErrBodyTooLarge
		}
		return ErrInvalidJSON.WithMessage("invalid JSON: " + err.Error())
	}
	return nil
}

// DecodeJSONOptional decodes a JSON request body into dst using DefaultMaxBodyBytes,
// treating an empty body (e.g. PATCH {}) as a no-op.
func DecodeJSONOptional(r *http.Request, dst any) error {
	return DecodeJSONOptionalWithLimit(nil, r, dst, DefaultMaxBodyBytes)
}

// DecodeJSONOptionalWithLimit decodes an optional JSON request body enforcing maxBytes via http.MaxBytesReader.
func DecodeJSONOptionalWithLimit(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	if r.Body == nil || r.Body == http.NoBody {
		return nil
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBodyBytes
	}
	reader := http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(reader)
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return ErrBodyTooLarge
		}
		return ErrInvalidJSON.WithMessage("invalid JSON: " + err.Error())
	}
	return nil
}

type maxBytesTracker struct {
	r        io.ReadCloser
	exceeded bool
}

func (t *maxBytesTracker) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			t.exceeded = true
		}
	}
	return n, err
}

func (t *maxBytesTracker) Close() error {
	return t.r.Close()
}

// ParseMultipartForm parses a multipart/form-data request, mapping errors to ErrBodyTooLarge / ErrInvalidMultipart.
func ParseMultipartForm(r *http.Request, maxMemory int64) error {
	return ParseMultipartFormWithLimit(nil, r, maxMemory, 0)
}

// ParseMultipartFormWithLimit parses a multipart/form-data request with an optional total body limit in bytes.
func ParseMultipartFormWithLimit(w http.ResponseWriter, r *http.Request, maxMemory, maxBytes int64) error {
	var tracker *maxBytesTracker
	if maxBytes > 0 && r.Body != nil {
		tracker = &maxBytesTracker{r: http.MaxBytesReader(w, r.Body, maxBytes)}
		r.Body = tracker
	}
	if err := r.ParseMultipartForm(maxMemory); err != nil {
		if tracker != nil && tracker.exceeded {
			return ErrBodyTooLarge
		}
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return ErrBodyTooLarge
		}
		return ErrInvalidMultipart.WithMessage("invalid multipart form: " + err.Error())
	}
	return nil
}
