package compiler

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestV14GofmtMaxBodyBytesAndLocalizedValidation(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}

	tmp := t.TempDir()
	writeTestFile(t, filepath.Join(tmp, "go.mod"), "module v14app\n\ngo 1.24\n\nrequire github.com/BawNer/welsip v0.0.0\n\nreplace github.com/BawNer/welsip => "+filepath.ToSlash(repoRoot)+"\n")
	writeTestFile(t, filepath.Join(tmp, "welsip.json"), `{
  "module": "v14app",
  "edition": "2026",
  "plugins": ["httpstd"]
}`)

	// Regression fixture: import (...) followed immediately by // doc comment above first declaration
	writeTestFile(t, filepath.Join(tmp, "domain/common.wsp"), `
<domain>
  import (
    "time"
  )

  // Stamp — aliased timestamp with doc comment right after import block
  type Stamp = time.Time

  // NowStamp returns the current UTC time.
  func NowStamp() Stamp {
    return time.Now().UTC()
  }
</domain>
`)

	writeTestFile(t, filepath.Join(tmp, "features/users/register.wsp"), `
<route method="POST" path="/users" status="201" />
<contract>
  input {
    Name     string                  @required("обязательное поле") @min(2, "от 2 символов") @max(5, "не более 5 символов") @normalize("trim")
    Handle   string                  @validate("min=2,max=10") @msg("2–10 символов (латиница/цифры)")
    Email    string                  @required("нужен email") @email("не похоже на e-mail") @normalize("trim,lower")
    AltEmail welsiprt.Nullable[string] @email("запасной email невалиден") @normalize("trim,lower")
    Bio      string                  @validate("required,min=3")
  }
  output {
    Name  string
    Email string
  }
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) {
    return Output{Name: in.Name, Email: in.Email}, nil
  }
</usecase>
`)

	if _, err := Compile(tmp); err != nil {
		t.Fatalf("Compile failed: %v", err)
	}

	// Verify real `gofmt -l` reports ZERO unformatted files on generated tree
	gofmtCmd := exec.Command("gofmt", "-l", filepath.Join(tmp, "internal/gen"))
	if out, err := gofmtCmd.CombinedOutput(); err != nil {
		t.Fatalf("gofmt -l failed: %v\n%s", err, string(out))
	} else if trimmed := strings.TrimSpace(string(out)); trimmed != "" {
		t.Fatalf("expected empty gofmt -l output, got:\n%s", trimmed)
	}

	writeTestFile(t, filepath.Join(tmp, "v14_integration_test.go"), `package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/BawNer/welsip/runtime/welsiprt"
	"v14app/internal/gen/di"
)

func TestV14MaxBodyBytesCSRFOrderAndLocalizedValidation(t *testing.T) {
	app := di.BuildApp(
		di.WithoutDefaultMiddleware(),
		di.WithoutInternalRoutes(),
		di.WithMaxBodyBytes(120),
		di.WithErrorWriter(func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, welsiprt.ErrBodyTooLarge) {
				welsiprt.WriteJSON(w, 413, map[string]string{"code": "TOO_LARGE"})
				return
			}
			if ve, ok := err.(*welsiprt.ValidationError); ok {
				out := map[string]string{}
				for _, iss := range ve.Issues {
					if _, exists := out[iss.Field]; exists {
						continue
					}
					// Global translation fallback for fields using default messages (like Bio)
					if iss.Field == "bio" && iss.Rule == "min" {
						out[iss.Field] = "минимум " + iss.Param + " симв."
					} else {
						out[iss.Field] = iss.Message
					}
				}
				welsiprt.WriteJSON(w, 400, map[string]any{"fields": out})
				return
			}
			welsiprt.DefaultErrorWriter(w, r, err)
		}),
		di.WithCSRF(welsiprt.CSRFConfig{TrustedOrigins: []string{"https://app.example"}}),
	)

	// 1. CSRF triggers BEFORE reading body even when payload exceeds MaxBodyBytes (120B)
	hugeCrossSite := strings.NewReader("{\"name\":\"" + strings.Repeat("x", 200) + "\"}")
	reqCSRF := httptest.NewRequest(http.MethodPost, "/users", hugeCrossSite)
	reqCSRF.Header.Set("Sec-Fetch-Site", "cross-site")
	reqCSRF.Header.Set("Origin", "https://evil.example")
	wCSRF := httptest.NewRecorder()
	app.Handler.ServeHTTP(wCSRF, reqCSRF)
	if wCSRF.Code != 403 {
		t.Fatalf("expected CSRF 403 before body limit check, got %d: %s", wCSRF.Code, wCSRF.Body.String())
	}

	// 2. Oversized same-origin payload -> 413 ErrBodyTooLarge (NOT 400 ErrInvalidJSON)
	hugeSameOrigin := strings.NewReader("{\"name\":\"" + strings.Repeat("a", 200) + "\"}")
	reqLarge := httptest.NewRequest(http.MethodPost, "/users", hugeSameOrigin)
	wLarge := httptest.NewRecorder()
	app.Handler.ServeHTTP(wLarge, reqLarge)
	if wLarge.Code != 413 || !strings.Contains(wLarge.Body.String(), "TOO_LARGE") {
		t.Fatalf("expected 413 TOO_LARGE, got %d: %s", wLarge.Code, wLarge.Body.String())
	}

	// 3. Localized custom field messages + @msg(...) + rune-aware Unicode length + Issues fallback
	badPayload := "{\"name\":\"я\",\"handle\":\"x\",\"email\":\"bad-addr\",\"alt_email\":\"nope\",\"bio\":\"ab\"}"
	reqBad := httptest.NewRequest(http.MethodPost, "/users", strings.NewReader(badPayload))
	wBad := httptest.NewRecorder()
	app.Handler.ServeHTTP(wBad, reqBad)
	if wBad.Code != 400 {
		t.Fatalf("expected 400 validation error, got %d: %s", wBad.Code, wBad.Body.String())
	}
	var errRes struct {
		Fields map[string]string `+"`"+`json:"fields"`+"`"+`
	}
	if err := json.Unmarshal(wBad.Body.Bytes(), &errRes); err != nil {
		t.Fatal(err)
	}
	if errRes.Fields["name"] != "от 2 символов" ||
		errRes.Fields["handle"] != "2–10 символов (латиница/цифры)" ||
		errRes.Fields["email"] != "не похоже на e-mail" ||
		errRes.Fields["alt_email"] != "запасной email невалиден" ||
		errRes.Fields["bio"] != "минимум 3 симв." {
		t.Fatalf("unexpected localized validation fields: %+v", errRes.Fields)
	}

	// 4. Valid 5-rune Cyrillic name (10 UTF-8 bytes) passes @max(5) and normalized email succeeds
	okPayload := "{\"name\":\" Иван \",\"handle\":\"ivan99\",\"email\":\" IVAN@Example.COM \",\"alt_email\":null,\"bio\":\"abc\"}"
	reqOK := httptest.NewRequest(http.MethodPost, "/users", strings.NewReader(okPayload))
	wOK := httptest.NewRecorder()
	app.Handler.ServeHTTP(wOK, reqOK)
	if wOK.Code != 201 || !strings.Contains(wOK.Body.String(), "\"name\":\"Иван\"") || !strings.Contains(wOK.Body.String(), "\"email\":\"ivan@example.com\"") {
		t.Fatalf("expected 201 with trimmed Cyrillic & lowered email, got %d: %s", wOK.Code, wOK.Body.String())
	}
}
`)

	testCmd := exec.Command("go", "test", "-v", "./...")
	testCmd.Dir = tmp
	if out, err := testCmd.CombinedOutput(); err != nil {
		t.Fatalf("generated v14 project go test failed: %v\n%s", err, string(out))
	}
}
