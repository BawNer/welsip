package welsiprt

import (
	"bufio"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"sync"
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
	first := ""
	hasFirst := false
	for _, iss := range issues {
		if _, exists := fields[iss.Field]; !exists {
			fields[iss.Field] = iss.Message
			if !hasFirst || iss.Field < first {
				first = iss.Field
				hasFirst = true
			}
		}
	}
	return &ValidationError{
		Field:   first,
		Message: fields[first],
		Fields:  fields,
		Issues:  cpIssues,
	}
}

// IsValidEmail checks whether s is a clean email address without display names or surrounding whitespace,
// allocating zero heap memory.
func IsValidEmail(s string) bool {
	if len(s) < 3 || len(s) > 254 {
		return false
	}
	at := -1
	for i := 0; i < len(s); i++ {
		if s[i] == '@' {
			if at >= 0 {
				return false
			}
			at = i
		}
	}
	if at <= 0 || at >= len(s)-1 {
		return false
	}

	local := s[:at]
	if len(local) > 64 || local[0] == '.' || local[len(local)-1] == '.' {
		return false
	}
	prevDot := false
	for i := 0; i < len(local); i++ {
		c := local[i]
		if c == '.' {
			if prevDot {
				return false
			}
			prevDot = true
			continue
		}
		prevDot = false
		if !isEmailLocalByte(c) {
			return false
		}
	}

	domain := s[at+1:]
	if len(domain) < 3 || len(domain) > 253 || domain[0] == '.' || domain[len(domain)-1] == '.' {
		return false
	}
	dotCount := 0
	labelStart := 0
	for i := 0; i <= len(domain); i++ {
		if i < len(domain) && domain[i] != '.' {
			c := domain[i]
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-') {
				return false
			}
			continue
		}
		labelLen := i - labelStart
		if labelLen < 1 || labelLen > 63 {
			return false
		}
		if domain[labelStart] == '-' || domain[i-1] == '-' {
			return false
		}
		if i < len(domain) {
			dotCount++
		} else {
			// TLD must be >= 2 bytes and alphabetic (or punycode xn--...)
			if labelLen < 2 {
				return false
			}
			tld := domain[labelStart:i]
			hasLetter := false
			for j := 0; j < len(tld); j++ {
				c := tld[j]
				if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
					hasLetter = true
				}
			}
			if !hasLetter {
				return false
			}
		}
		labelStart = i + 1
	}
	return dotCount > 0
}

func isEmailLocalByte(c byte) bool {
	if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
		return true
	}
	switch c {
	case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '/', '=', '?', '^', '_', '`', '{', '|', '}', '~':
		return true
	}
	return false
}

// ErrorWriter formats and writes an HTTP error response.
type ErrorWriter func(w http.ResponseWriter, r *http.Request, err error)

// PathParamErrorFunc maps a path parameter parse/conversion failure to a custom error (e.g. 404 ErrNotFound).
type PathParamErrorFunc func(field, raw string, err error) error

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
	PathParamError        PathParamErrorFunc
	JSONFallback          bool
	BackgroundPool        *BackgroundPool
	EventBus              EventBus
}

type errorEnvelope struct {
	Error   string            `json:"error"`
	Code    string            `json:"code,omitempty"`
	Field   string            `json:"field,omitempty"`
	Fields  map[string]string `json:"fields,omitempty"`
	Message string            `json:"message"`
}

func (e errorEnvelope) AppendJSON(dst []byte) []byte {
	dst = append(dst, `{"error":`...)
	dst = AppendJSONString(dst, e.Error)
	if e.Code != "" {
		dst = append(dst, `,"code":`...)
		dst = AppendJSONString(dst, e.Code)
	}
	if e.Field != "" {
		dst = append(dst, `,"field":`...)
		dst = AppendJSONString(dst, e.Field)
	}
	if len(e.Fields) > 0 {
		dst = append(dst, `,"fields":{`...)
		var stackKeys [16]string
		keys := stackKeys[:0]
		if len(e.Fields) > len(stackKeys) {
			keys = make([]string, 0, len(e.Fields))
		}
		for k := range e.Fields {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for i, k := range keys {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = AppendJSONString(dst, k)
			dst = append(dst, ':')
			dst = AppendJSONString(dst, e.Fields[k])
		}
		dst = append(dst, '}')
	}
	dst = append(dst, `,"message":`...)
	dst = AppendJSONString(dst, e.Message)
	return append(dst, '}')
}

// WriteJSON serializes v as JSON with the given HTTP status code, using zero-reflection
// JSONAppender + pooled byte buffers when implemented by v.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v == nil || status == http.StatusNoContent {
		return
	}
	if app, ok := v.(JSONAppender); ok {
		bp := acquireJSONBuf()
		buf := app.AppendJSON((*bp)[:0])
		buf = append(buf, '\n')
		_, _ = w.Write(buf)
		*bp = buf
		releaseJSONBuf(bp)
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}

// DefaultErrorWriter maps DomainError / ValidationError / generic errors to a JSON HTTP response.
func DefaultErrorWriter(w http.ResponseWriter, _ *http.Request, err error) {
	if de, ok := err.(*DomainError); ok {
		status := de.HTTPStatus
		if status <= 0 {
			status = http.StatusBadRequest
		}
		if len(de.preencoded) > 0 && len(de.Fields) == 0 {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(status)
			_, _ = w.Write(de.preencoded)
			return
		}
		WriteJSON(w, status, errorEnvelope{
			Error:   http.StatusText(status),
			Code:    de.Code,
			Fields:  de.Fields,
			Message: de.Message,
		})
		return
	}
	if ve, ok := err.(*ValidationError); ok {
		WriteJSON(w, http.StatusBadRequest, errorEnvelope{
			Error:   http.StatusText(http.StatusBadRequest),
			Code:    "VALIDATION_ERROR",
			Field:   ve.Field,
			Fields:  ve.Fields,
			Message: ve.Message,
		})
		return
	}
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
// via pooled zero-reflection decoding when supported by dst, or http.MaxBytesReader + encoding/json otherwise.
func DecodeJSONWithLimit(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	if r.Body == nil {
		return ErrInvalidJSON.WithMessage("request body is required")
	}
	if u, ok := dst.(JSONBytesUnmarshaler); ok {
		bp, buf, err := readBodyPooled(r, maxBytes)
		if err != nil {
			return err
		}
		defer releaseJSONDecBuf(bp)
		if isAllJSONWS(buf) {
			return ErrInvalidJSON.WithMessage("invalid JSON: EOF")
		}
		if err := u.UnmarshalJSONBytes(buf); err != nil {
			return ErrInvalidJSON.WithMessage("invalid JSON: " + err.Error())
		}
		return nil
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

// DecodeJSONOptionalWithLimit decodes an optional JSON request body enforcing maxBytes.
func DecodeJSONOptionalWithLimit(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	if r.Body == nil || r.Body == http.NoBody {
		return nil
	}
	if u, ok := dst.(JSONBytesUnmarshaler); ok {
		bp, buf, err := readBodyPooled(r, maxBytes)
		if err != nil {
			return err
		}
		defer releaseJSONDecBuf(bp)
		if isAllJSONWS(buf) {
			return nil
		}
		if err := u.UnmarshalJSONBytes(buf); err != nil {
			return ErrInvalidJSON.WithMessage("invalid JSON: " + err.Error())
		}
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

// MapPathParamError maps a path parameter binding error through fn when non-nil, or returns a ValidationError.
func MapPathParamError(fn PathParamErrorFunc, field, raw string, err error, defaultMsg string) error {
	if fn != nil {
		return fn(field, raw, err)
	}
	msg := defaultMsg
	if msg == "" {
		if err != nil {
			msg = "invalid value: " + err.Error()
		} else {
			msg = "invalid value"
		}
	}
	return NewValidationError(field, msg)
}

// UnmarshalTextValue unmarshals raw into dst (which must implement encoding.TextUnmarshaler).
func UnmarshalTextValue(dst any, raw string) error {
	tu, ok := dst.(encoding.TextUnmarshaler)
	if !ok {
		return fmt.Errorf("type %T does not implement encoding.TextUnmarshaler", dst)
	}
	return tu.UnmarshalText([]byte(raw))
}

// UnmarshalTextPtr allocates a T value, unmarshals raw via encoding.TextUnmarshaler, and assigns *dst.
func UnmarshalTextPtr[T any](dst **T, raw string) error {
	var v T
	tu, ok := any(&v).(encoding.TextUnmarshaler)
	if !ok {
		return fmt.Errorf("type %T does not implement encoding.TextUnmarshaler", &v)
	}
	if err := tu.UnmarshalText([]byte(raw)); err != nil {
		return err
	}
	*dst = &v
	return nil
}

// IsEmpty reports whether v is considered empty/zero without using reflection.
func IsEmpty[T any](v T) bool {
	if z, ok := any(v).(interface{ IsZero() bool }); ok {
		return z.IsZero()
	}
	return isEqualZeroSafe(v)
}

func isEqualZeroSafe[T any](v T) (empty bool) {
	defer func() {
		if recover() != nil {
			empty = false
		}
	}()
	var zero T
	return any(v) == any(zero)
}

// SplitPathSegments splits a clean URL path into dst without heap allocations,
// returning the number of non-empty segments (or len(dst)+1 if the path has more segments than cap(dst)).
func SplitPathSegments(p string, dst []string) int {
	n := 0
	i := 0
	for i < len(p) {
		for i < len(p) && p[i] == '/' {
			i++
		}
		if i >= len(p) {
			break
		}
		start := i
		for i < len(p) && p[i] != '/' {
			i++
		}
		if n < len(dst) {
			dst[n] = p[start:i]
		}
		n++
	}
	return n
}

var jsonFallbackPool = sync.Pool{
	New: func() any {
		return &jsonFallbackWriter{}
	},
}

// JSONFallbackMiddleware intercepts plain-text 404/405 responses (e.g. from http.ServeMux)
// and formats them with errWriter (preserving headers like Allow on 405).
func JSONFallbackMiddleware(errWriter ErrorWriter) func(http.Handler) http.Handler {
	if errWriter == nil {
		errWriter = DefaultErrorWriter
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fw := jsonFallbackPool.Get().(*jsonFallbackWriter)
			fw.w = w
			fw.r = r
			fw.errWriter = errWriter
			fw.suppressed = false
			defer func() {
				fw.w = nil
				fw.r = nil
				fw.errWriter = nil
				fw.suppressed = false
				jsonFallbackPool.Put(fw)
			}()
			next.ServeHTTP(fw, r)
		})
	}
}

type jsonFallbackWriter struct {
	w          http.ResponseWriter
	r          *http.Request
	errWriter  ErrorWriter
	suppressed bool
}

func (f *jsonFallbackWriter) Header() http.Header {
	return f.w.Header()
}

func (f *jsonFallbackWriter) WriteHeader(code int) {
	if (code == http.StatusNotFound || code == http.StatusMethodNotAllowed) &&
		strings.HasPrefix(f.w.Header().Get("Content-Type"), "text/plain") {
		f.suppressed = true
		f.w.Header().Del("Content-Type")
		f.w.Header().Del("X-Content-Type-Options")
		err := ErrNotFound
		if code == http.StatusMethodNotAllowed {
			err = ErrMethodNotAllowed
		}
		f.errWriter(f.w, f.r, err)
		return
	}
	f.w.WriteHeader(code)
}

func (f *jsonFallbackWriter) Write(p []byte) (int, error) {
	if f.suppressed {
		return len(p), nil
	}
	return f.w.Write(p)
}

func (f *jsonFallbackWriter) Unwrap() http.ResponseWriter {
	return f.w
}

func (f *jsonFallbackWriter) Flush() {
	_ = http.NewResponseController(f.w).Flush()
}

func (f *jsonFallbackWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(f.w).Hijack()
}
