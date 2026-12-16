package welsiprt

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDomainErrorIsAcrossClones(t *testing.T) {
	sentinel := NewDomainError("CONFLICT", "conflict", http.StatusConflict)
	cloned := sentinel.WithField("email", "taken").WithMessage("email already used")
	if !errors.Is(cloned, sentinel) {
		t.Fatal("expected errors.Is(cloned, sentinel) to be true")
	}
	other := NewDomainError("OTHER", "other", http.StatusBadRequest)
	if errors.Is(cloned, other) {
		t.Fatal("expected errors.Is(cloned, other) to be false")
	}
}

func TestTypedDecodeErrorsAndEmptyPatch(t *testing.T) {
	var dst struct {
		Name string `json:"name"`
	}

	// 1. DecodeJSON invalid syntax -> ErrInvalidJSON
	reqBad := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("{bad"))
	if err := DecodeJSON(reqBad, &dst); !errors.Is(err, ErrInvalidJSON) || HTTPStatusOf(err) != http.StatusBadRequest {
		t.Fatalf("expected ErrInvalidJSON (400), got %v", err)
	}

	// 2. MaxBytesReader -> ErrBodyTooLarge (413)
	rec := httptest.NewRecorder()
	reqLarge := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"very-long-payload"}`))
	reqLarge.Body = http.MaxBytesReader(rec, reqLarge.Body, 8)
	if err := DecodeJSON(reqLarge, &dst); !errors.Is(err, ErrBodyTooLarge) || HTTPStatusOf(err) != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected ErrBodyTooLarge (413), got %v", err)
	}

	// 3. DecodeJSONOptional treats empty body (PATCH "") as valid empty object
	reqEmpty := httptest.NewRequest(http.MethodPatch, "/", http.NoBody)
	if err := DecodeJSONOptional(reqEmpty, &dst); err != nil {
		t.Fatalf("expected nil on empty PATCH body, got %v", err)
	}
	reqEOF := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(""))
	if err := DecodeJSONOptional(reqEOF, &dst); err != nil {
		t.Fatalf("expected nil on zero-byte PATCH body, got %v", err)
	}

	// 4. ParseMultipartForm invalid boundary -> ErrInvalidMultipart (400)
	reqMP := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("not-multipart"))
	reqMP.Header.Set("Content-Type", "multipart/form-data; boundary=missing")
	if err := ParseMultipartForm(reqMP, 1024); !errors.Is(err, ErrInvalidMultipart) || HTTPStatusOf(err) != http.StatusBadRequest {
		t.Fatalf("expected ErrInvalidMultipart (400), got %v", err)
	}
}

func TestNullableTriStateJSON(t *testing.T) {
	type patchReq struct {
		Bio   Nullable[string] `json:"bio"`
		Title Nullable[string] `json:"title"`
		Age   Nullable[int]    `json:"age"`
	}

	var p patchReq
	if err := json.Unmarshal([]byte(`{"bio":null,"title":"hello"}`), &p); err != nil {
		t.Fatal(err)
	}
	if !p.Bio.Set || p.Bio.Valid {
		t.Fatalf("expected bio Set=true, Valid=false, got %+v", p.Bio)
	}
	if !p.Title.Set || !p.Title.Valid || p.Title.Value != "hello" || p.Title.ValueOr("x") != "hello" {
		t.Fatalf("expected title Set=true, Valid=true, Value=hello, got %+v", p.Title)
	}
	if p.Age.Set || p.Age.Valid || p.Age.ValueOr(42) != 42 {
		t.Fatalf("expected age omitted (Set=false), got %+v", p.Age)
	}

	out, err := json.Marshal(Null[string]())
	if err != nil || string(out) != "null" {
		t.Fatalf("unexpected Null marshal: %s, %v", string(out), err)
	}
	out2, err := json.Marshal(Some("welsip"))
	if err != nil || string(out2) != `"welsip"` {
		t.Fatalf("unexpected Some marshal: %s, %v", string(out2), err)
	}
}

func TestPatternPreservedThroughRequestIDAndStripPrefix(t *testing.T) {
	inner := http.NewServeMux()
	inner.HandleFunc("GET /items/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	var observedPattern string
	outerMW := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r)
			observedPattern = r.Pattern
		})
	}

	handler := Chain(
		StripPrefixPreservePattern("/api/v2", inner),
		outerMW,
		RequestIDMiddleware,
	)

	req := httptest.NewRequest(http.MethodGet, "/api/v2/items/123", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || observedPattern != "GET /items/{id}" {
		t.Fatalf("expected preserved pattern 'GET /items/{id}', got code=%d pattern=%q", w.Code, observedPattern)
	}
}
