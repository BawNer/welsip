package compiler

import (
	"bytes"
	"go/format"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestV12MigrationFeedbackEndToEnd(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}

	tmp := t.TempDir()
	writeTestFile(t, filepath.Join(tmp, "go.mod"), "module v12app\n\ngo 1.24\n\nrequire github.com/BawNer/welsip v0.0.0\n\nreplace github.com/BawNer/welsip => "+filepath.ToSlash(repoRoot)+"\n")
	writeTestFile(t, filepath.Join(tmp, "welsip.json"), `{
  "module": "v12app",
  "edition": "2026",
  "plugins": ["httpstd"],
  "lint": {
    "disable": ["missing-test"]
  }
}`)

	// External DTO package referenced directly inside <contract>
	writeTestFile(t, filepath.Join(tmp, "pkg/dto/types.go"), `package dto

type PatchSummary struct {
	Updated bool `+"`"+`json:"updated"`+"`"+`
	Email   string `+"`"+`json:"email"`+"`"+`
}
`)

	// Feature 1: @from("auth.sub") ActorUserID @json("-") default + body UserID + real field named "body"
	writeTestFile(t, filepath.Join(tmp, "features/posts/create.wsp"), `
<route method="POST" path="/users/{user_id}/posts" status="201" auth="user" />
<contract>
  input {
    ActorUserID string @from("auth.sub")
    UserID      string @from("path.user_id") @validate("required")
    TargetUser  string @json("user_id") @validate("required")
    Body        string @validate("required")
  }
  output {
    Actor  string
    PathID string
    Target string
    Body   string
  }
</contract>
<usecase>
  @trace("posts.create")
  func Execute(ctx context.Context, in Input) (Output, error) {
    return Output{
      Actor:  in.ActorUserID,
      PathID: in.UserID,
      Target: in.TargetUser,
      Body:   in.Body,
    }, nil
  }
</usecase>
`)

	// Feature 2: PATCH with empty body == {}, Nullable[string], @normalize("trim,lower"), and external <contract> import
	writeTestFile(t, filepath.Join(tmp, "features/users/patch.wsp"), `
<route method="PATCH" path="/users/{id}" />
<contract>
  import "v12app/pkg/dto"

  input {
    ID    string                  @from("path.id") @validate("required")
    Email welsiprt.Nullable[string] @normalize("trim,lower")
    Bio   welsiprt.Nullable[string] @normalize("trim")
  }
  output {
    Summary   dto.PatchSummary
    BioSet    bool
    BioValid  bool
    BioValue  string
  }
</contract>
<usecase>
  import "v12app/pkg/dto"

  func Execute(ctx context.Context, in Input) (Output, error) {
    return Output{
      Summary:  dto.PatchSummary{Updated: in.Email.Set || in.Bio.Set, Email: in.Email.Value},
      BioSet:   in.Bio.Set,
      BioValid: in.Bio.Valid,
      BioValue: in.Bio.Value,
    }, nil
  }
</usecase>
`)

	// Compile & verify gofmt idempotency on EVERY generated Go file
	res, err := Compile(tmp)
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	for _, f := range res.Files {
		if !f.IsGo {
			continue
		}
		abs := filepath.Join(tmp, filepath.FromSlash(f.RelPath))
		onDisk, err := os.ReadFile(abs)
		if err != nil {
			t.Fatalf("read %s: %v", f.RelPath, err)
		}
		again, err := format.Source(onDisk)
		if err != nil {
			t.Fatalf("format.Source(%s): %v", f.RelPath, err)
		}
		if !bytes.Equal(onDisk, again) {
			t.Fatalf("generated file %s is not gofmt-idempotent", f.RelPath)
		}
	}

	// Write runtime integration tests inside tmp module exercising all v1.2.0 fixes
	writeTestFile(t, filepath.Join(tmp, "v12_integration_test.go"), `package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/BawNer/welsip/runtime/welsiprt"
	"v12app/internal/gen/di"
)

func TestV12RuntimeFixes(t *testing.T) {
	var sawPattern string
	var sawCSRFOnInnerMW bool

	mw1 := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Outer-MW", "1")
			next.ServeHTTP(w, r)
			sawPattern = r.Pattern
		})
	}
	mw2 := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Outer-MW2", "2")
			next.ServeHTTP(w, r)
			if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
				sawCSRFOnInnerMW = true
			}
		})
	}

	app := di.BuildApp(
		di.WithoutDefaultMiddleware(),
		di.WithoutInternalRoutes(),
		di.WithBasePath("/api/v2"),
		di.WithAuthenticator(welsiprt.NewBearerAuthenticator("secret")),
		di.WithErrorWriter(func(w http.ResponseWriter, r *http.Request, err error) {
			code := "ERR"
			if errors.Is(err, welsiprt.ErrInvalidJSON) {
				code = "TYPED_INVALID_JSON"
			} else if errors.Is(err, welsiprt.ErrBodyTooLarge) {
				code = "TYPED_BODY_TOO_LARGE"
			} else if de, ok := err.(*welsiprt.ValidationError); ok {
				code = "FIELD_VALIDATION:" + de.Field
			}
			welsiprt.WriteJSON(w, welsiprt.HTTPStatusOf(err), map[string]string{"kind": code})
		}),
		di.WithMiddleware(mw1, mw2),
		di.WithCSRF(welsiprt.CSRFConfig{TrustedOrigins: []string{"https://app.example"}}),
	)

	tok := welsiprt.SignToken("secret", welsiprt.Claims{Subject: "actor-1"})

	// 1. @from fields get json:"-" so body field "user_id" decodes cleanly without tag collision,
	// and r.Pattern is preserved through WithBasePath + custom middlewares.
	req := httptest.NewRequest(http.MethodPost, "/api/v2/users/path-u/posts", strings.NewReader("{\"user_id\":\"target-u\",\"body\":\"hello world\"}"))
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	app.Handler.ServeHTTP(w, req)
	if w.Code != 201 {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var res1 struct {
		Actor  string `+"`"+`json:"actor"`+"`"+`
		PathID string `+"`"+`json:"path_id"`+"`"+`
		Target string `+"`"+`json:"target"`+"`"+`
		Body   string `+"`"+`json:"body"`+"`"+`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &res1)
	if res1.Actor != "actor-1" || res1.PathID != "path-u" || res1.Target != "target-u" || res1.Body != "hello world" {
		t.Fatalf("unexpected decoded response (possible json tag collision): %+v", res1)
	}
	if sawPattern != "POST /users/{user_id}/posts" {
		t.Fatalf("expected preserved r.Pattern 'POST /users/{user_id}/posts', got %q", sawPattern)
	}

	// 2. Real field validation on "body" is cleanly distinguished from ErrInvalidJSON
	reqValBody := httptest.NewRequest(http.MethodPost, "/api/v2/users/path-u/posts", strings.NewReader("{\"user_id\":\"target-u\"}"))
	reqValBody.Header.Set("Authorization", "Bearer "+tok)
	wValBody := httptest.NewRecorder()
	app.Handler.ServeHTTP(wValBody, reqValBody)
	if wValBody.Code != 400 || !strings.Contains(wValBody.Body.String(), "FIELD_VALIDATION:body") {
		t.Fatalf("expected FIELD_VALIDATION:body, got %d %s", wValBody.Code, wValBody.Body.String())
	}

	reqBadJSON := httptest.NewRequest(http.MethodPost, "/api/v2/users/path-u/posts", strings.NewReader("{bad"))
	reqBadJSON.Header.Set("Authorization", "Bearer "+tok)
	wBadJSON := httptest.NewRecorder()
	app.Handler.ServeHTTP(wBadJSON, reqBadJSON)
	if wBadJSON.Code != 400 || !strings.Contains(wBadJSON.Body.String(), "TYPED_INVALID_JSON") {
		t.Fatalf("expected TYPED_INVALID_JSON, got %d %s", wBadJSON.Code, wBadJSON.Body.String())
	}

	// 3. CSRF runs INSIDE custom middlewares (WithMiddleware wraps CSRF even when WithoutDefaultMiddleware is active)
	reqCSRF := httptest.NewRequest(http.MethodPatch, "/api/v2/users/u1", nil)
	reqCSRF.Header.Set("Sec-Fetch-Site", "cross-site")
	reqCSRF.Header.Set("Origin", "https://evil.example")
	wCSRF := httptest.NewRecorder()
	app.Handler.ServeHTTP(wCSRF, reqCSRF)
	if wCSRF.Code != 403 || wCSRF.Header().Get("X-Outer-MW") != "1" || !sawCSRFOnInnerMW {
		t.Fatalf("expected 403 wrapped by custom middlewares, got code=%d hdr=%q saw=%v", wCSRF.Code, wCSRF.Header().Get("X-Outer-MW"), sawCSRFOnInnerMW)
	}

	// 4. PATCH empty body == {} and tri-state Nullable[string] + @normalize("trim,lower") + external contract import
	reqEmptyPatch := httptest.NewRequest(http.MethodPatch, "/api/v2/users/u1", nil)
	wEmpty := httptest.NewRecorder()
	app.Handler.ServeHTTP(wEmpty, reqEmptyPatch)
	if wEmpty.Code != 200 || !strings.Contains(wEmpty.Body.String(), "\"updated\":false") {
		t.Fatalf("expected empty PATCH 200 with updated:false, got %d %s", wEmpty.Code, wEmpty.Body.String())
	}

	reqPatch := httptest.NewRequest(http.MethodPatch, "/api/v2/users/u1", strings.NewReader("{\"email\":\"  Alice@EXAMPLE.com  \",\"bio\":null}"))
	wPatch := httptest.NewRecorder()
	app.Handler.ServeHTTP(wPatch, reqPatch)
	if wPatch.Code != 200 || !strings.Contains(wPatch.Body.String(), "\"email\":\"alice@example.com\"") || !strings.Contains(wPatch.Body.String(), "\"bio_set\":true") || !strings.Contains(wPatch.Body.String(), "\"bio_valid\":false") {
		t.Fatalf("unexpected PATCH Nullable/Normalize response: %d %s", wPatch.Code, wPatch.Body.String())
	}
}
`)

	testCmd := exec.Command("go", "test", "-v", "./...")
	testCmd.Dir = tmp
	if out, err := testCmd.CombinedOutput(); err != nil {
		t.Fatalf("generated v12 project go test failed: %v\n%s", err, string(out))
	}
}
