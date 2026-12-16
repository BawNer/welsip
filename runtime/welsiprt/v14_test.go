package welsiprt

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecodeJSONWithLimitEnforces413(t *testing.T) {
	var dst struct {
		Title string `json:"title"`
	}

	// Oversized JSON body > 16 bytes -> 413 ErrBodyTooLarge (NOT 400 ErrInvalidJSON)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"title":"this exceeds sixteen bytes"}`))
	err := DecodeJSONWithLimit(rec, req, &dst, 16)
	if !errors.Is(err, ErrBodyTooLarge) || HTTPStatusOf(err) != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 ErrBodyTooLarge, got %v (status=%d)", err, HTTPStatusOf(err))
	}

	// Optional PATCH decode also enforces MaxBodyBytes -> 413
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(`{"title":"too long for 16 bytes"}`))
	err2 := DecodeJSONOptionalWithLimit(rec2, req2, &dst, 16)
	if !errors.Is(err2, ErrBodyTooLarge) {
		t.Fatalf("expected ErrBodyTooLarge on optional decode, got %v", err2)
	}

	// Multipart limit -> 413
	rec3 := httptest.NewRecorder()
	req3 := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("--b\r\nContent-Disposition: form-data; name=\"a\"\r\n\r\nwaytoolongpayload\r\n--b--\r\n"))
	req3.Header.Set("Content-Type", "multipart/form-data; boundary=b")
	err3 := ParseMultipartFormWithLimit(rec3, req3, 1024, 16)
	if !errors.Is(err3, ErrBodyTooLarge) {
		t.Fatalf("expected ErrBodyTooLarge on multipart, got %v", err3)
	}
}

func TestIsValidEmail(t *testing.T) {
	valid := []string{"user@example.com", "first.last+tag@sub.domain.org"}
	for _, s := range valid {
		if !IsValidEmail(s) {
			t.Fatalf("expected %q to be valid", s)
		}
	}
	invalid := []string{"", "not-an-email", "Alice <alice@example.com>", " user@example.com", "a@localhost", "a@domain.", "@example.com"}
	for _, s := range invalid {
		if IsValidEmail(s) {
			t.Fatalf("expected %q to be invalid", s)
		}
	}
}

func TestNewValidationIssues(t *testing.T) {
	ve := NewValidationIssues([]ValidationIssue{
		{Field: "name", Rule: "min", Param: "2", Message: "от 2 символов"},
		{Field: "name", Rule: "max", Param: "32", Message: "duplicate ignored"},
		{Field: "email", Rule: "email", Message: "не похоже на e-mail"},
	})
	if ve.Field != "email" || ve.Message != "не похоже на e-mail" {
		t.Fatalf("expected sorted first field 'email', got %+v", ve)
	}
	if len(ve.Fields) != 2 || ve.Fields["name"] != "от 2 символов" {
		t.Fatalf("unexpected Fields map: %+v", ve.Fields)
	}
	if len(ve.Issues) != 3 || ve.Issues[0].Rule != "min" || ve.Issues[0].Param != "2" {
		t.Fatalf("unexpected Issues slice: %+v", ve.Issues)
	}
}
