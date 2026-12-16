package welsiprt

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type testUUID [16]byte

func (u *testUUID) UnmarshalText(b []byte) error {
	s := string(b)
	if len(s) != 8 || !strings.HasPrefix(s, "id-") {
		return errors.New("invalid testUUID")
	}
	copy(u[:], s)
	return nil
}

func (u testUUID) String() string {
	return string(bytes.TrimRight(u[:], "\x00"))
}

func (u testUUID) IsZero() bool {
	return u == (testUUID{})
}

func TestRequestStateMetadataAndHeaders(t *testing.T) {
	pfxs, err := ParseTrustedProxies([]string{"10.0.0.0/8"})
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.RemoteAddr = "10.1.2.3:54321"
	req.Host = "internal.local"
	req.Header.Set("X-Forwarded-For", "198.51.100.77, 10.1.2.9")
	req.Header.Set("X-Forwarded-Host", "api.example.com, proxy.local")
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("User-Agent", "welsip-test/1.6")
	req.Header.Set("X-Custom-Hdr", "abc")

	rs := NewRequestStateForRequest(req, pfxs)
	if rs.Meta == nil {
		t.Fatal("expected embedded Meta pointer to be non-nil")
	}
	ctx := WithRequestState(context.Background(), rs)

	if got := RequestClientIP(ctx); got != "198.51.100.77" {
		t.Fatalf("RequestClientIP = %q, want 198.51.100.77", got)
	}
	if got := RequestUserAgent(ctx); got != "welsip-test/1.6" {
		t.Fatalf("RequestUserAgent = %q, want welsip-test/1.6", got)
	}
	if got := RequestHost(ctx); got != "api.example.com" {
		t.Fatalf("RequestHost = %q, want api.example.com", got)
	}
	if got := RequestScheme(ctx); got != "https" {
		t.Fatalf("RequestScheme = %q, want https", got)
	}
	if got := RequestHeader(ctx, "X-Custom-Hdr"); got != "abc" {
		t.Fatalf("RequestHeader = %q, want abc", got)
	}

	// Untrusted proxy must ignore forwarded headers and inspect TLS
	untrustedReq := httptest.NewRequest(http.MethodGet, "/test", nil)
	untrustedReq.RemoteAddr = "203.0.113.5:1234"
	untrustedReq.Host = "direct.example.com"
	untrustedReq.TLS = &tls.ConnectionState{}
	untrustedReq.Header.Set("X-Forwarded-For", "1.2.3.4")
	untrustedReq.Header.Set("X-Forwarded-Host", "spoofed.example.com")
	untrustedReq.Header.Set("X-Forwarded-Proto", "http")

	ctx2 := WithRequestState(context.Background(), NewRequestStateForRequest(untrustedReq, pfxs))
	if got := RequestClientIP(ctx2); got != "203.0.113.5" {
		t.Fatalf("untrusted RequestClientIP = %q, want 203.0.113.5", got)
	}
	if got := RequestHost(ctx2); got != "direct.example.com" {
		t.Fatalf("untrusted RequestHost = %q, want direct.example.com", got)
	}
	if got := RequestScheme(ctx2); got != "https" {
		t.Fatalf("untrusted TLS RequestScheme = %q, want https", got)
	}
}

func TestClaimsDataAndNullablePtr(t *testing.T) {
	type authUser struct {
		ID   string
		Role string
	}

	rs := NewRequestState()
	rs.SetClaims(&Claims{
		Subject: "u-1",
		Data:    authUser{ID: "u-1", Role: "owner"},
	})
	ctx := WithRequestState(context.Background(), rs)

	u, ok := ClaimsData[authUser](ctx)
	if !ok || u.ID != "u-1" || u.Role != "owner" {
		t.Fatalf("ClaimsData = (%+v, %v), want authUser{u-1, owner}, true", u, ok)
	}
	if _, ok := ClaimsData[string](ctx); ok {
		t.Fatal("expected ClaimsData type mismatch to return false")
	}

	// Nullable.Ptr()
	var unset Nullable[string]
	if unset.Ptr() != nil {
		t.Fatalf("expected nil Ptr for unset Nullable, got %v", unset.Ptr())
	}
	if Null[string]().Ptr() != nil {
		t.Fatal("expected nil Ptr for Null Nullable")
	}
	p := Some("hello").Ptr()
	if p == nil || *p != "hello" {
		t.Fatalf("expected *p == hello, got %v", p)
	}
	*p = "mutated"
	someVal := Some("hello")
	p2 := someVal.Ptr()
	*p2 = "changed"
	if someVal.Value != "hello" {
		t.Fatal("mutating returned pointer must not mutate Nullable copy")
	}
}

func TestTextUnmarshalerAndIsEmpty(t *testing.T) {
	var id testUUID
	if !IsEmpty(id) {
		t.Fatal("expected zero testUUID to be empty")
	}
	if err := UnmarshalTextValue(&id, "id-12345"); err != nil {
		t.Fatalf("UnmarshalTextValue failed: %v", err)
	}
	if IsEmpty(id) || id.String() != "id-12345" {
		t.Fatalf("unexpected id after unmarshal: %q", id.String())
	}
	if err := UnmarshalTextValue(&id, "bad"); err == nil {
		t.Fatal("expected error for invalid testUUID")
	}

	var idPtr *testUUID
	if err := UnmarshalTextPtr(&idPtr, "id-99999"); err != nil {
		t.Fatalf("UnmarshalTextPtr failed: %v", err)
	}
	if idPtr == nil || idPtr.String() != "id-99999" {
		t.Fatalf("unexpected idPtr: %v", idPtr)
	}

	var ts time.Time
	if !IsEmpty(ts) {
		t.Fatal("expected zero time.Time to be empty")
	}
	if err := UnmarshalTextValue(&ts, "2026-12-16T10:00:00Z"); err != nil {
		t.Fatalf("UnmarshalTextValue time.Time failed: %v", err)
	}
	if IsEmpty(ts) {
		t.Fatal("expected parsed time.Time to not be empty")
	}

	custom := MapPathParamError(func(field, raw string, err error) error {
		return ErrNotFound.WithMessage("missing " + field)
	}, "guild_id", "nope", errors.New("bad"), "invalid uuid")
	if !errors.Is(custom, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", custom)
	}
	defErr := MapPathParamError(nil, "guild_id", "nope", errors.New("bad"), "")
	if HTTPStatusOf(defErr) != http.StatusBadRequest {
		t.Fatalf("expected 400 fallback error, got %d", HTTPStatusOf(defErr))
	}
}

func TestJSONFallbackMiddleware(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ok", func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /domain-404", func(w http.ResponseWriter, r *http.Request) {
		WriteError(w, ErrNotFound.WithMessage("custom json 404"))
	})

	mw := JSONFallbackMiddleware(func(w http.ResponseWriter, r *http.Request, err error) {
		WriteJSON(w, HTTPStatusOf(err), map[string]string{
			"error": err.Error(),
			"path":  r.URL.Path,
		})
	})
	// Wrapping twice verifies natural idempotency.
	handler := mw(mw(mux))

	// 1. Unmatched path -> mux emits text/plain 404 -> converted to JSON 404
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/missing", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("404 code = %d, want 404", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("expected JSON content-type, got %q", rec.Header().Get("Content-Type"))
	}
	var env map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON 404 body %q: %v", rec.Body.String(), err)
	}
	if env["path"] != "/missing" {
		t.Fatalf("unexpected 404 envelope: %+v", env)
	}

	// 2. Wrong method -> mux emits Allow header + text/plain 405 -> converted to JSON 405 with Allow intact
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/ok", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("405 code = %d, want 405", rec.Code)
	}
	if rec.Header().Get("Allow") == "" {
		t.Fatal("expected Allow header to be preserved on 405")
	}
	if !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("expected JSON content-type on 405, got %q", rec.Header().Get("Content-Type"))
	}

	// 3. Handler returning its own JSON 404 must pass through untouched
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/domain-404", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "custom json 404") {
		t.Fatalf("handler JSON 404 altered: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// 4. Normal 200 route passes through
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ok", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("200 route altered: code=%d body=%s", rec.Code, rec.Body.String())
	}
}

type mockHijackFlushRW struct {
	http.ResponseWriter
	hijacked bool
	flushed  bool
}

func (m *mockHijackFlushRW) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	m.hijacked = true
	return nil, nil, nil
}

func (m *mockHijackFlushRW) Flush() {
	m.flushed = true
}

// unwrapOnlyRW mimics a middleware recorder (like HTTPAccessLog) that implements Unwrap() without Hijack()/Flush().
type unwrapOnlyRW struct {
	http.ResponseWriter
}

func (u *unwrapOnlyRW) Unwrap() http.ResponseWriter {
	return u.ResponseWriter
}

func TestJSONFallbackWriterHijackAndFlushThroughUnwrapChain(t *testing.T) {
	base := &mockHijackFlushRW{ResponseWriter: httptest.NewRecorder()}

	var wsHijackedDirect, rcHijacked, rcFlushed bool
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Simulate coder/websocket stopping on first http.Hijacker wrapper (jsonFallbackWriter).
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Fatal("expected w to implement http.Hijacker")
		}
		if _, _, err := hj.Hijack(); err != nil {
			t.Fatalf("direct Hijack() failed through Unwrap wrapper: %v", err)
		}
		wsHijackedDirect = true

		rc := http.NewResponseController(w)
		if err := rc.Flush(); err != nil {
			t.Fatalf("ResponseController.Flush() failed: %v", err)
		}
		rcFlushed = true
		if _, _, err := rc.Hijack(); err != nil {
			t.Fatalf("ResponseController.Hijack() failed: %v", err)
		}
		rcHijacked = true
	})

	unwrapMW := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(&unwrapOnlyRW{ResponseWriter: w}, r)
		})
	}

	// Outer chain wraps base in two Unwrap()-only layers (unwrapOnlyRW + AccessLogMiddleware) OUTSIDE JSONFallbackMiddleware.
	h := unwrapMW(AccessLogMiddleware(JSONFallbackMiddleware(nil)(inner)))
	h.ServeHTTP(base, httptest.NewRequest(http.MethodGet, "/ws", nil))

	if !wsHijackedDirect || !rcHijacked || !rcFlushed || !base.hijacked || !base.flushed {
		t.Fatalf("expected all Hijack/Flush calls to succeed through Unwrap chain: direct=%v rcH=%v rcF=%v baseH=%v baseF=%v",
			wsHijackedDirect, rcHijacked, rcFlushed, base.hijacked, base.flushed)
	}
}
