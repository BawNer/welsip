package gwanrt

import (
	"errors"
	"net/http"
)

// DomainError represents a typed domain error mapped to an HTTP status code.
type DomainError struct {
	Code       string `json:"code"`
	Message    string `json:"message"`
	HTTPStatus int    `json:"-"`
}

// NewDomainError constructs a DomainError.
func NewDomainError(code, msg string, httpStatus int) *DomainError {
	if httpStatus == 0 {
		httpStatus = http.StatusBadRequest
	}
	return &DomainError{
		Code:       code,
		Message:    msg,
		HTTPStatus: httpStatus,
	}
}

func (e *DomainError) Error() string {
	return e.Message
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
