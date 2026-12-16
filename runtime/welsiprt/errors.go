package welsiprt

import (
	"errors"
	"net/http"
)

var (
	// ErrNotFound indicates a missing route or resource (HTTP 404).
	ErrNotFound = NewDomainError("NOT_FOUND", "resource not found", http.StatusNotFound)
	// ErrMethodNotAllowed indicates an HTTP method not allowed for a matched route (HTTP 405).
	ErrMethodNotAllowed = NewDomainError("METHOD_NOT_ALLOWED", "method not allowed", http.StatusMethodNotAllowed)
)

// DomainError represents a typed domain error mapped to an HTTP status code.
type DomainError struct {
	Code       string            `json:"code"`
	Message    string            `json:"message"`
	Fields     map[string]string `json:"fields,omitempty"`
	HTTPStatus int               `json:"-"`
	preencoded []byte
}

// NewDomainError constructs a DomainError.
func NewDomainError(code, msg string, httpStatus int) *DomainError {
	if httpStatus == 0 {
		httpStatus = http.StatusBadRequest
	}
	de := &DomainError{
		Code:       code,
		Message:    msg,
		HTTPStatus: httpStatus,
	}
	env := errorEnvelope{
		Error:   http.StatusText(httpStatus),
		Code:    code,
		Message: msg,
	}
	de.preencoded = append(env.AppendJSON(make([]byte, 0, 96)), '\n')
	return de
}

func (e *DomainError) clone() *DomainError {
	if e == nil {
		return &DomainError{HTTPStatus: http.StatusBadRequest}
	}
	cp := *e
	cp.preencoded = nil
	if len(e.Fields) > 0 {
		cp.Fields = make(map[string]string, len(e.Fields))
		for k, v := range e.Fields {
			cp.Fields[k] = v
		}
	}
	return &cp
}

// WithField returns a shallow copy of e with an additional field-level error message.
func (e *DomainError) WithField(field, msg string) *DomainError {
	cp := e.clone()
	if cp.Fields == nil {
		cp.Fields = make(map[string]string, 1)
	}
	cp.Fields[field] = msg
	return cp
}

// WithFields returns a shallow copy of e merged with fields.
func (e *DomainError) WithFields(fields map[string]string) *DomainError {
	cp := e.clone()
	if len(fields) == 0 {
		return cp
	}
	if cp.Fields == nil {
		cp.Fields = make(map[string]string, len(fields))
	}
	for k, v := range fields {
		cp.Fields[k] = v
	}
	return cp
}

// WithMessage returns a shallow copy of e with an overridden message.
func (e *DomainError) WithMessage(msg string) *DomainError {
	cp := e.clone()
	cp.Message = msg
	return cp
}

func (e *DomainError) Error() string {
	return e.Message
}

// Is allows errors.Is to match DomainError values by their stable Code across cloned instances.
func (e *DomainError) Is(target error) bool {
	if e == nil {
		return false
	}
	t, ok := target.(*DomainError)
	if !ok || t == nil {
		return false
	}
	return e.Code != "" && e.Code == t.Code
}

// HTTPStatusOf extracts the HTTP status code associated with err, defaulting to 500.
func HTTPStatusOf(err error) int {
	if err == nil {
		return http.StatusOK
	}
	var de *DomainError
	if errors.As(err, &de) && de.HTTPStatus > 0 {
		return de.HTTPStatus
	}
	var ve *ValidationError
	if errors.As(err, &ve) {
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}
