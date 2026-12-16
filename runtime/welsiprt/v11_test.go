package welsiprt

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDomainErrorWithFieldsImmutabilityAndErrorWriter(t *testing.T) {
	base := NewDomainError("CONFLICT", "resource conflict", http.StatusConflict)
	derived := base.WithField("email", "already taken").WithFields(map[string]string{
		"username": "already reserved",
	})

	if len(base.Fields) != 0 {
		t.Fatalf("expected base error not to be mutated, got %+v", base.Fields)
	}
	if len(derived.Fields) != 2 || derived.Fields["email"] != "already taken" || derived.Fields["username"] != "already reserved" {
		t.Fatalf("unexpected derived fields: %+v", derived.Fields)
	}

	rr := httptest.NewRecorder()
	DefaultErrorWriter(rr, httptest.NewRequest(http.MethodPost, "/users", nil), derived)
	if rr.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d", rr.Code)
	}
	var body struct {
		Code    string            `json:"code"`
		Message string            `json:"message"`
		Fields  map[string]string `json:"fields"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Code != "CONFLICT" || len(body.Fields) != 2 {
		t.Fatalf("unexpected JSON error response: %s", rr.Body.String())
	}

	ve := NewValidationErrors(map[string]string{
		"title": "is required",
		"email": "is required",
	})
	if ve.Field != "email" || len(ve.Fields) != 2 {
		t.Fatalf("expected deterministic first field 'email' and 2 fields, got %+v", ve)
	}
}

func TestResponseMetaDynamicStatusCookiesAndStream(t *testing.T) {
	// 1. Dynamic status + headers + cookies
	meta := NewResponseMeta()
	ctx := WithResponseMeta(context.Background(), meta)
	SetStatus(ctx, http.StatusOK)
	SetHeader(ctx, "X-Idempotency-Replayed", "true")
	SetCookie(ctx, Cookie{Name: "sid", Value: "abc", HttpOnly: true, SameSite: SameSiteLax})
	ClearCookie(ctx, "old_sid", "/app")

	rr := httptest.NewRecorder()
	meta.WriteResponse(rr, http.StatusCreated, map[string]string{"id": "m-1"})
	if rr.Code != http.StatusOK {
		t.Fatalf("expected dynamic status 200 overriding 201, got %d", rr.Code)
	}
	if rr.Header().Get("X-Idempotency-Replayed") != "true" {
		t.Fatalf("missing custom header")
	}
	cookies := rr.Result().Cookies()
	if len(cookies) != 2 {
		t.Fatalf("expected 2 cookies, got %d", len(cookies))
	}

	// 2. Binary stream response
	sMeta := NewResponseMeta()
	sCtx := WithResponseMeta(context.Background(), sMeta)
	SetStream(sCtx, "text/plain; charset=utf-8", "report.txt", io.NopCloser(strings.NewReader("hello stream")))
	sRec := httptest.NewRecorder()
	sMeta.WriteResponse(sRec, http.StatusOK, nil)
	if sRec.Code != http.StatusOK || sRec.Body.String() != "hello stream" {
		t.Fatalf("unexpected stream response: code=%d body=%q", sRec.Code, sRec.Body.String())
	}
	if !strings.Contains(sRec.Header().Get("Content-Disposition"), "report.txt") {
		t.Fatalf("expected Content-Disposition attachment, got %q", sRec.Header().Get("Content-Disposition"))
	}
}

func TestMultipartUploadAndParseSizeBytes(t *testing.T) {
	sz, err := ParseSizeBytes("32MiB")
	if err != nil || sz != 32*1024*1024 {
		t.Fatalf("unexpected ParseSizeBytes result: %d, %v", sz, err)
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("avatar", "pic.png")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write([]byte("PNGDATA"))
	_ = mw.WriteField("title", "profile")
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/upload", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if err := req.ParseMultipartForm(sz); err != nil {
		t.Fatal(err)
	}
	uf, err := ParseMultipartFile(req, "avatar")
	if err != nil || uf == nil {
		t.Fatalf("ParseMultipartFile failed: uf=%v err=%v", uf, err)
	}
	data, err := uf.ReadAll()
	if err != nil || string(data) != "PNGDATA" || uf.Filename != "pic.png" {
		t.Fatalf("unexpected uploaded file: name=%q data=%q err=%v", uf.Filename, string(data), err)
	}
}

func TestMemoryRateLimitStoreSweepAndTrustedProxies(t *testing.T) {
	store := NewMemoryRateLimitStore()
	allowed, rem, _, err := store.Allow(context.Background(), "k1", 2, 20*time.Millisecond)
	if err != nil || !allowed || rem != 1 {
		t.Fatalf("first allow unexpected: %v %d %v", allowed, rem, err)
	}
	allowed, rem, _, err = store.Allow(context.Background(), "k1", 2, 20*time.Millisecond)
	if err != nil || !allowed || rem != 0 {
		t.Fatalf("second allow unexpected: %v %d %v", allowed, rem, err)
	}
	allowed, _, _, _ = store.Allow(context.Background(), "k1", 2, 20*time.Millisecond)
	if allowed {
		t.Fatalf("expected 3rd request to be rate-limited")
	}

	time.Sleep(30 * time.Millisecond)
	if swept := store.Sweep(time.Now()); swept != 1 {
		t.Fatalf("expected 1 swept bucket, got %d", swept)
	}

	trusted, err := ParseTrustedProxies([]string{"10.0.0.0/8", "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}

	// Untrusted direct caller tries to spoof X-Forwarded-For -> ignored!
	untrustedReq := httptest.NewRequest(http.MethodGet, "/", nil)
	untrustedReq.RemoteAddr = "198.51.100.7:1234"
	untrustedReq.Header.Set("X-Forwarded-For", "1.2.3.4")
	if got := ClientIPWithTrustedProxies(untrustedReq, trusted); got != "198.51.100.7" {
		t.Fatalf("expected spoofed XFF to be ignored, got %q", got)
	}

	// Trusted proxy chain: client 203.0.113.5 -> proxy 10.0.1.2 -> proxy 127.0.0.1
	trustedReq := httptest.NewRequest(http.MethodGet, "/", nil)
	trustedReq.RemoteAddr = "127.0.0.1:4321"
	trustedReq.Header.Set("X-Forwarded-For", "203.0.113.5, 10.0.1.2")
	if got := ClientIPWithTrustedProxies(trustedReq, trusted); got != "203.0.113.5" {
		t.Fatalf("expected real client IP 203.0.113.5, got %q", got)
	}

	// KeyByUserOrIP prefers authenticated subject when present
	keyFn := RateLimitKeyByUserOrIP(trusted)
	if got := keyFn(trustedReq); got != "ip:203.0.113.5" {
		t.Fatalf("expected ip key, got %q", got)
	}
	authReq := trustedReq.WithContext(WithClaims(trustedReq.Context(), &Claims{Subject: "u-42"}))
	if got := keyFn(authReq); got != "user:u-42" {
		t.Fatalf("expected user key, got %q", got)
	}
}

func TestCSRFMiddlewareAndRecoveryErrorWriter(t *testing.T) {
	calledCustomErr := false
	ew := func(w http.ResponseWriter, r *http.Request, err error) {
		calledCustomErr = true
		WriteJSON(w, HTTPStatusOf(err), map[string]string{"custom_code": err.Error()})
	}

	okNext := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	csrf := CSRFMiddleware(CSRFConfig{
		TrustedOrigins: []string{"https://app.example.com"},
		BypassPatterns: []string{"POST /webhooks/stripe"},
		ErrorWriter:    ew,
	})(okNext)

	// 1. Cross-site POST blocked with custom ErrorWriter (403)
	r1 := httptest.NewRequest(http.MethodPost, "http://api.example.com/messages", nil)
	r1.Header.Set("Sec-Fetch-Site", "cross-site")
	r1.Header.Set("Origin", "https://evil.example.net")
	w1 := httptest.NewRecorder()
	csrf.ServeHTTP(w1, r1)
	if w1.Code != http.StatusForbidden || !calledCustomErr {
		t.Fatalf("expected 403 via custom ErrorWriter, got code=%d called=%v", w1.Code, calledCustomErr)
	}

	// 2. Trusted origin allowed
	r2 := httptest.NewRequest(http.MethodPost, "http://api.example.com/messages", nil)
	r2.Header.Set("Sec-Fetch-Site", "cross-site")
	r2.Header.Set("Origin", "https://app.example.com")
	w2 := httptest.NewRecorder()
	csrf.ServeHTTP(w2, r2)
	if w2.Code != http.StatusOK {
		t.Fatalf("expected trusted origin 200, got %d", w2.Code)
	}

	// 3. Safe GET allowed even cross-site
	r3 := httptest.NewRequest(http.MethodGet, "http://api.example.com/messages", nil)
	r3.Header.Set("Sec-Fetch-Site", "cross-site")
	w3 := httptest.NewRecorder()
	csrf.ServeHTTP(w3, r3)
	if w3.Code != http.StatusOK {
		t.Fatalf("expected safe GET 200, got %d", w3.Code)
	}

	// 4. Bypass pattern allowed
	r4 := httptest.NewRequest(http.MethodPost, "http://api.example.com/webhooks/stripe", nil)
	r4.Header.Set("Sec-Fetch-Site", "cross-site")
	w4 := httptest.NewRecorder()
	csrf.ServeHTTP(w4, r4)
	if w4.Code != http.StatusOK {
		t.Fatalf("expected bypass route 200, got %d", w4.Code)
	}

	// 5. RecoveryMiddlewareWithErrorWriter uses custom writer
	panicHandler := RecoveryMiddlewareWithErrorWriter(ew)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	}))
	w5 := httptest.NewRecorder()
	panicHandler.ServeHTTP(w5, httptest.NewRequest(http.MethodGet, "/boom", nil))
	if w5.Code != http.StatusInternalServerError || !strings.Contains(w5.Body.String(), "custom_code") {
		t.Fatalf("expected custom error writer on panic, got code=%d body=%s", w5.Code, w5.Body.String())
	}
}
