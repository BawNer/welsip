package compiler

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestV11ProductionFeaturesEndToEnd(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}

	tmp := t.TempDir()
	writeTestFile(t, filepath.Join(tmp, "go.mod"), "module v11app\n\ngo 1.24\n\nrequire github.com/BawNer/welsip v0.0.0\n\nreplace github.com/BawNer/welsip => "+filepath.ToSlash(repoRoot)+"\n")

	// External runtime port (no memstore/sqlstore), mimicking pgxpool + sqlc wiring
	writeTestFile(t, filepath.Join(tmp, "welsip.json"), `{
  "module": "v11app",
  "edition": "2026",
  "plugins": ["httpstd", "openapi"],
  "providers": [
    {
      "port": "ports.MessageStore",
      "external": true
    }
  ]
}`)

	// External port interface living inside internal/gen/ports or custom pkg:
	// Custom pkg port also works, or user defines externalport package imported in features.
	writeTestFile(t, filepath.Join(tmp, "pkg/store/store.go"), `package store

import "context"

type MessageRepo interface {
	SaveMessage(ctx context.Context, guildID, nonce, body string) (id string, replayed bool, err error)
}
`)
	// Update welsip.json to use store.MessageRepo with external: true!
	writeTestFile(t, filepath.Join(tmp, "welsip.json"), `{
  "module": "v11app",
  "edition": "2026",
  "plugins": ["httpstd", "openapi"],
  "providers": [
    {
      "port": "store.MessageRepo",
      "import": "v11app/pkg/store",
      "external": true
    }
  ]
}`)

	writeTestFile(t, filepath.Join(tmp, "domain/message.wsp"), `
<errors>
  ErrMessageConflict = "conflict creating message" @http(409)
</errors>
`)

	// Feature 1+2+3+4+5: POST /guilds/{guild_id}/messages with auth="guild:admin", rateLimitBy="user_or_ip",
	// dynamic status (201 vs 200), custom header, cookie, and @tx decorator
	writeTestFile(t, filepath.Join(tmp, "features/messages/create.wsp"), `
<route method="POST" path="/guilds/{guild_id}/messages" status="201" auth="guild:admin" rateLimit="3/m" rateLimitBy="user_or_ip" />
<contract>
  input {
    GuildID string @from("path.guild_id") @validate("required")
    UserID  string @from("auth.sub")
    Nonce   string @validate("required")
    Body    string @validate("required,min=2")
  }
  output {
    ID       string
    Replayed bool
  }
</contract>
<usecase>
  import "v11app/pkg/store"
  repo := inject[store.MessageRepo]()

  @tx
  func Execute(ctx context.Context, in Input) (Output, error) {
    if in.Nonce == "dup-conflict" {
      return Output{}, domain.ErrMessageConflict.WithFields(map[string]string{
        "nonce": "already used with different payload",
        "body":  "mismatch",
      })
    }
    id, replayed, err := repo.SaveMessage(ctx, in.GuildID, in.Nonce, in.Body)
    if err != nil {
      return Output{}, err
    }
    if replayed {
      welsiprt.SetStatus(ctx, 200)
      welsiprt.SetHeader(ctx, "X-Idempotency-Replayed", "true")
    } else {
      welsiprt.SetCookie(ctx, welsiprt.Cookie{Name: "last_msg", Value: id, HttpOnly: true})
    }
    return Output{ID: id, Replayed: replayed}, nil
  }
</usecase>
`)

	// Feature 2: multipart upload
	writeTestFile(t, filepath.Join(tmp, "features/media/upload.wsp"), `
<route method="POST" path="/media/avatar" status="201" content="multipart" maxMemory="8MB" />
<contract>
  input {
    Avatar  *welsiprt.UploadedFile @from("file.avatar") @validate("required")
    Caption string               @from("form.caption")
  }
  output {
    Filename string
    Size     int64
    Caption  string
  }
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) {
    data, err := in.Avatar.ReadAll()
    if err != nil {
      return Output{}, err
    }
    return Output{
      Filename: in.Avatar.Filename,
      Size:     int64(len(data)),
      Caption:  in.Caption,
    }, nil
  }
</usecase>
`)

	// Feature 2+6: binary stream response
	writeTestFile(t, filepath.Join(tmp, "features/guilds/export.wsp"), `
<route method="GET" path="/guilds/{guild_id}/export" response="stream" />
<contract>
  input {
    GuildID string @from("path.guild_id") @validate("required")
  }
  output {}
</contract>
<usecase>
  import "strings"

  func Execute(ctx context.Context, in Input) (Output, error) {
    welsiprt.SetStream(ctx, "text/csv", in.GuildID+".csv", strings.NewReader("id,name\n1,"+in.GuildID+"\n"))
    return Output{}, nil
  }
</usecase>
`)

	// Write comprehensive integration test inside tmp module exercising DI, http handlers, embedded mux, CSRF, etc.
	writeTestFile(t, filepath.Join(tmp, "app_integration_test.go"), `package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BawNer/welsip/runtime/welsiprt"
	"v11app/internal/gen/di"
)

type memMessageRepo struct {
	mu   sync.Mutex
	seen map[string]string
}

func (m *memMessageRepo) SaveMessage(_ context.Context, guildID, nonce, body string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.seen == nil {
		m.seen = map[string]string{}
	}
	k := guildID + ":" + nonce
	if id, ok := m.seen[k]; ok {
		return id, true, nil
	}
	id := "msg-" + nonce
	m.seen[k] = id
	return id, false, nil
}

type fakeTx struct{ calls int }

func (f *fakeTx) WithinTx(ctx context.Context, fn func(context.Context) error) error {
	f.calls++
	return fn(ctx)
}

type countingRateStore struct {
	mu   sync.Mutex
	hits map[string]int
}

func (c *countingRateStore) Allow(_ context.Context, key string, limit int, window time.Duration) (bool, int, time.Time, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.hits == nil {
		c.hits = map[string]int{}
	}
	c.hits[key]++
	if c.hits[key] > limit {
		return false, 0, time.Now().Add(window), nil
	}
	return true, limit - c.hits[key], time.Now().Add(window), nil
}

func TestAllV11ProductionFeatures(t *testing.T) {
	repo := &memMessageRepo{}
	tx := &fakeTx{}
	rl := &countingRateStore{}

	// 1. Missing external dependency panics loudly on BuildApp()
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("expected BuildApp without WithMessageRepo to panic")
			}
		}()
		di.BuildApp()
	}()

	// 2. Full app with custom ErrorWriter, AuthErrorHandler (clears stale cookie on 401),
	// resource Authorizer, RateLimitStore, TrustedProxies, CSRF, and runtime DI deps.
	customErrWriter := func(w http.ResponseWriter, r *http.Request, err error) {
		status := welsiprt.HTTPStatusOf(err)
		payload := map[string]any{
			"ok":     false,
			"error":  err.Error(),
			"status": status,
		}
		var ve *welsiprt.ValidationError
		if err != nil {
			if target, ok := err.(*welsiprt.ValidationError); ok {
				ve = target
			}
		}
		if ve != nil && len(ve.Fields) > 0 {
			payload["fields"] = ve.Fields
		}
		if de, ok := err.(*welsiprt.DomainError); ok && len(de.Fields) > 0 {
			payload["fields"] = de.Fields
		}
		welsiprt.WriteJSON(w, status, payload)
	}

	app := di.BuildApp(
		di.WithMessageRepo(repo),
		di.WithTxManager(tx),
		di.WithRateLimitStore(rl),
		di.WithTrustedProxies("127.0.0.1"),
		di.WithAuthenticator(welsiprt.NewBearerAuthenticator("secret")),
		di.WithAuthorizer(welsiprt.AuthorizerFunc(func(_ context.Context, c *welsiprt.Claims, rule string, r *http.Request) error {
			if rule == "guild:admin" && r.PathValue("guild_id") == "forbidden-guild" {
				return welsiprt.ErrForbidden
			}
			return nil
		})),
		di.WithErrorWriter(customErrWriter),
		di.WithAuthErrorHandler(func(w http.ResponseWriter, r *http.Request, err error) {
			http.SetCookie(w, &http.Cookie{Name: "session", MaxAge: -1, Path: "/"})
			customErrWriter(w, r, err)
		}),
		di.WithCSRF(welsiprt.CSRFConfig{TrustedOrigins: []string{"https://web.elpilote.example"}}),
	)

	tok := welsiprt.SignToken("secret", welsiprt.Claims{Subject: "usr-99", Roles: []string{"member"}})

	// 2a. 401 clears session cookie + uses custom error writer
	req401 := httptest.NewRequest(http.MethodPost, "/guilds/g-1/messages", strings.NewReader("{\"nonce\":\"n1\",\"body\":\"hi\"}"))
	w401 := httptest.NewRecorder()
	app.Handler.ServeHTTP(w401, req401)
	if w401.Code != 401 || !strings.Contains(w401.Header().Get("Set-Cookie"), "Max-Age=0") && !strings.Contains(w401.Header().Get("Set-Cookie"), "Max-Age=-1") {
		// Go net/http formats MaxAge<0 as Max-Age=0 + Expires in past
		if w401.Code != 401 || !strings.Contains(w401.Header().Get("Set-Cookie"), "session=;") {
			t.Fatalf("expected 401 with cleared session cookie, got %d cookie=%q", w401.Code, w401.Header().Get("Set-Cookie"))
		}
	}

	// 2b. Resource-scoped 403 on forbidden-guild
	req403 := httptest.NewRequest(http.MethodPost, "/guilds/forbidden-guild/messages", strings.NewReader("{\"nonce\":\"n1\",\"body\":\"hi\"}"))
	req403.Header.Set("Authorization", "Bearer "+tok)
	w403 := httptest.NewRecorder()
	app.Handler.ServeHTTP(w403, req403)
	if w403.Code != 403 {
		t.Fatalf("expected resource-scoped 403, got %d: %s", w403.Code, w403.Body.String())
	}

	// 2c. Multi-field ValidationError (both nonce and body missing)
	reqVal := httptest.NewRequest(http.MethodPost, "/guilds/g-2/messages", strings.NewReader("{}"))
	reqVal.Header.Set("Authorization", "Bearer "+tok)
	wVal := httptest.NewRecorder()
	app.Handler.ServeHTTP(wVal, reqVal)
	if wVal.Code != 400 {
		t.Fatalf("expected 400 validation error, got %d: %s", wVal.Code, wVal.Body.String())
	}
	var valBody struct {
		OK     bool              ` + "`" + `json:"ok"` + "`" + `
		Fields map[string]string ` + "`" + `json:"fields"` + "`" + `
	}
	_ = json.Unmarshal(wVal.Body.Bytes(), &valBody)
	if valBody.OK || len(valBody.Fields) != 2 || valBody.Fields["nonce"] == "" || valBody.Fields["body"] == "" {
		t.Fatalf("expected multi-field custom validation payload, got %s", wVal.Body.String())
	}

	// 2d. First create -> 201 + cookie + tx called; replay with same nonce -> 200 + X-Idempotency-Replayed
	req1 := httptest.NewRequest(http.MethodPost, "/guilds/g-1/messages", strings.NewReader("{\"nonce\":\"abc\",\"body\":\"hello\"}"))
	req1.Header.Set("Authorization", "Bearer "+tok)
	w1 := httptest.NewRecorder()
	app.Handler.ServeHTTP(w1, req1)
	if w1.Code != 201 || tx.calls != 1 || !strings.Contains(w1.Header().Get("Set-Cookie"), "last_msg=msg-abc") {
		t.Fatalf("expected 201 + cookie + tx, got code=%d tx=%d cookie=%q body=%s", w1.Code, tx.calls, w1.Header().Get("Set-Cookie"), w1.Body.String())
	}

	req2 := httptest.NewRequest(http.MethodPost, "/guilds/g-1/messages", strings.NewReader("{\"nonce\":\"abc\",\"body\":\"hello\"}"))
	req2.Header.Set("Authorization", "Bearer "+tok)
	w2 := httptest.NewRecorder()
	app.Handler.ServeHTTP(w2, req2)
	if w2.Code != 200 || w2.Header().Get("X-Idempotency-Replayed") != "true" {
		t.Fatalf("expected dynamic 200 + X-Idempotency-Replayed, got code=%d hdr=%q", w2.Code, w2.Header().Get("X-Idempotency-Replayed"))
	}

	// 2e. 4th authenticated request hits rateLimit="3/m" keyed by user:usr-99 -> 429 + Retry-After
	req3 := httptest.NewRequest(http.MethodPost, "/guilds/g-1/messages", strings.NewReader("{\"nonce\":\"def\",\"body\":\"hello\"}"))
	req3.Header.Set("Authorization", "Bearer "+tok)
	w3 := httptest.NewRecorder()
	app.Handler.ServeHTTP(w3, req3)
	if w3.Code != 429 || w3.Header().Get("Retry-After") == "" {
		t.Fatalf("expected 429 + Retry-After, got %d: %s", w3.Code, w3.Body.String())
	}

	// 2f. Multipart upload
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	fw, _ := mw.CreateFormFile("avatar", "me.png")
	_, _ = io.WriteString(fw, "AVATARBYTES")
	_ = mw.WriteField("caption", "new look")
	_ = mw.Close()
	reqMP := httptest.NewRequest(http.MethodPost, "/media/avatar", &mpBuf)
	reqMP.Header.Set("Content-Type", mw.FormDataContentType())
	wMP := httptest.NewRecorder()
	app.Handler.ServeHTTP(wMP, reqMP)
	if wMP.Code != 201 || !strings.Contains(wMP.Body.String(), "\"filename\":\"me.png\"") || !strings.Contains(wMP.Body.String(), "\"size\":11") {
		t.Fatalf("multipart failed: code=%d body=%s", wMP.Code, wMP.Body.String())
	}

	// 2g2. Multi-field DomainError.WithFields (409) from separate IP
	reqDup := httptest.NewRequest(http.MethodPost, "/guilds/g-1/messages", strings.NewReader(` + "`" + `{"nonce":"dup-conflict","body":"hello"}` + "`" + `))
	reqDup.RemoteAddr = "203.0.113.77:5000"
	reqDup.Header.Set("Authorization", "Bearer "+welsiprt.SignToken("secret", welsiprt.Claims{Subject: "usr-100"}))
	wDup := httptest.NewRecorder()
	app.Handler.ServeHTTP(wDup, reqDup)
	if wDup.Code != 409 || !strings.Contains(wDup.Body.String(), "already used with different payload") {
		t.Fatalf("expected 409 WithFields conflict, got %d: %s", wDup.Code, wDup.Body.String())
	}

	// 2g. CSRF blocks cross-site browser POST unless origin trusted
	reqCSRF := httptest.NewRequest(http.MethodPost, "/media/avatar", nil)
	reqCSRF.Header.Set("Sec-Fetch-Site", "cross-site")
	reqCSRF.Header.Set("Origin", "https://attacker.bad")
	wCSRF := httptest.NewRecorder()
	app.Handler.ServeHTTP(wCSRF, reqCSRF)
	if wCSRF.Code != 403 {
		t.Fatalf("expected CSRF 403, got %d", wCSRF.Code)
	}

	// 3. Embedded mount with WithoutDefaultMiddleware + WithoutInternalRoutes + WithBasePath("/api/v2")
	embedded := di.BuildApp(
		di.WithMessageRepo(repo),
		di.WithoutDefaultMiddleware(),
		di.WithoutInternalRoutes(),
		di.WithBasePath("/api/v2"),
	)
	parentMux := http.NewServeMux()
	parentMux.HandleFunc("GET /existing", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		_, _ = w.Write([]byte("legacy gin/chi route"))
	})
	parentMux.Handle("/api/v2/", embedded.Handler)

	// 3a. Stream export under /api/v2/ works cleanly and doesn't emit X-Request-ID (default MW disabled)
	reqEmb := httptest.NewRequest(http.MethodGet, "/api/v2/guilds/g-42/export", nil)
	wEmb := httptest.NewRecorder()
	parentMux.ServeHTTP(wEmb, reqEmb)
	if wEmb.Code != 200 || wEmb.Body.String() != "id,name\n1,g-42\n" {
		t.Fatalf("embedded stream failed: code=%d body=%q", wEmb.Code, wEmb.Body.String())
	}
	if wEmb.Header().Get("X-Request-ID") != "" {
		t.Fatalf("expected WithoutDefaultMiddleware to omit X-Request-ID, got %q", wEmb.Header().Get("X-Request-ID"))
	}

	// 3b. Internal health endpoint disabled on embedded mount
	reqInt := httptest.NewRequest(http.MethodGet, "/api/v2/_welsip/health", nil)
	wInt := httptest.NewRecorder()
	parentMux.ServeHTTP(wInt, reqInt)
	if wInt.Code != 404 {
		t.Fatalf("expected 404 when WithoutInternalRoutes is set, got %d", wInt.Code)
	}
}
`)

	res, err := Compile(tmp)
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}

	var openAPI string
	for _, f := range res.Files {
		if f.RelPath == "docs/openapi.yaml" {
			openAPI = f.Content
			break
		}
	}
	if !strings.Contains(openAPI, "multipart/form-data:") || !strings.Contains(openAPI, "format: binary") || !strings.Contains(openAPI, "application/octet-stream:") {
		t.Fatalf("expected multipart and octet-stream schemas in OpenAPI output:\n%s", openAPI)
	}

	// Run go test in generated project
	testCmd := exec.Command("go", "test", "-v", "./...")
	testCmd.Dir = tmp
	if out, err := testCmd.CombinedOutput(); err != nil {
		t.Fatalf("generated project go test failed: %v\n%s", err, string(out))
	}
}
