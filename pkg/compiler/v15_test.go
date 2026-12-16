package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestV15BodyLimitsDirectSliceOutputAndOptimizations(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}

	tmp := t.TempDir()
	writeTestFile(t, filepath.Join(tmp, "go.mod"), "module v15app\n\ngo 1.24\n\nrequire github.com/BawNer/welsip v0.0.0\n\nreplace github.com/BawNer/welsip => "+filepath.ToSlash(repoRoot)+"\n")
	writeTestFile(t, filepath.Join(tmp, "welsip.json"), `{
  "module": "v15app",
  "edition": "2026",
  "plugins": ["httpstd", "openapi"]
}`)

	writeTestFile(t, filepath.Join(tmp, "pkg/guild/types.go"), `package guild

type Guild struct {
	ID   string `+"`"+`json:"id"`+"`"+`
	Name string `+"`"+`json:"name"`+"`"+`
}
`)

	// 1. Authorized JSON route WITHOUT @normalize -> validates 1 WithContext & static omission of Normalize()
	writeTestFile(t, filepath.Join(tmp, "features/guilds/list.wsp"), `
<route method="GET" path="/guilds" auth="user" />
<contract>
  import "v15app/pkg/guild"

  input {
    UserID string @from("auth.sub")
    Empty  string @from("query.empty")
  }
  output []guild.Guild
</contract>
<usecase>
  import "v15app/pkg/guild"

  @cache(ttl="10s", key="in.UserID+in.Empty")
  func Execute(ctx context.Context, in Input) (Output, error) {
    if in.Empty == "1" {
      return nil, nil
    }
    return []guild.Guild{{ID: "g1", Name: "Pilots (" + in.UserID + ")"}}, nil
  }
</usecase>
`)

	// 2. Direct single Go DTO output WITHOUT field duplication + global JSON body limit
	writeTestFile(t, filepath.Join(tmp, "features/guilds/create.wsp"), `
<route method="POST" path="/guilds" status="201" />
<contract>
  import "v15app/pkg/guild"

  input {
    Name string @required("нужно имя") @normalize("trim")
  }
  output guild.Guild
</contract>
<usecase>
  import "v15app/pkg/guild"

  func Execute(ctx context.Context, in Input) (Output, error) {
    return guild.Guild{ID: "g-new", Name: in.Name}, nil
  }
</usecase>
`)

	// 3. Per-route maxBody="512B" JSON route overriding small global WithMaxBodyBytes(64)
	writeTestFile(t, filepath.Join(tmp, "features/guilds/bulk.wsp"), `
<route method="POST" path="/guilds/bulk" status="200" maxBody="512B" />
<contract>
  input {
    Payload string @required
  }
  output {
    Len int
  }
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) {
    return Output{Len: len(in.Payload)}, nil
  }
</usecase>
`)

	// 4. Multipart route exempt from JSON WithMaxBodyBytes(64), bounded instead by WithMaxMultipartBytes
	writeTestFile(t, filepath.Join(tmp, "features/guilds/icon.wsp"), `
<route method="POST" path="/guilds/icon" status="201" content="multipart" maxMemory="2MB" />
<contract>
  input {
    Icon *welsiprt.UploadedFile @from("file.icon") @required
  }
  output {
    Size int64
  }
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) {
    b, err := in.Icon.ReadAll()
    if err != nil {
      return Output{}, err
    }
    return Output{Size: int64(len(b))}, nil
  }
</usecase>
`)

	res, err := Compile(tmp)
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}

	handlersBytes, err := os.ReadFile(filepath.Join(tmp, "internal/gen/adapters/httpstd/handlers.go"))
	if err != nil {
		t.Fatal(err)
	}
	handlersSrc := string(handlersBytes)

	// Verify single WithContext on stateful auth route and zero RequestState/r.WithContext on stateless routes.
	if got := strings.Count(handlersSrc, "r.WithContext("); got != 1 {
		t.Fatalf("expected exactly 1 r.WithContext call (only on auth route) across 4 routes, got %d:\n%s", got, handlersSrc)
	}
	if strings.Contains(handlersSrc, "WithResponseMeta(") || strings.Contains(handlersSrc, "WithClaims(") {
		t.Fatalf("expected no separate WithResponseMeta/WithClaims calls in handlers.go")
	}
	if strings.Contains(handlersSrc, "interface{ Normalize() }") {
		t.Fatalf("expected no runtime interface{ Normalize() } assertion in handlers.go")
	}
	// Only 1 route has @normalize ("in.Normalize()" should appear exactly once)
	if got := strings.Count(handlersSrc, "in.Normalize()"); got != 1 {
		t.Fatalf("expected exactly 1 static in.Normalize() call, got %d", got)
	}

	var openAPI string
	for _, f := range res.Files {
		if f.RelPath == "docs/openapi.yaml" {
			openAPI = f.Content
			break
		}
	}
	if !strings.Contains(openAPI, "type: array") || !strings.Contains(openAPI, "#/components/schemas/Guild") {
		t.Fatalf("expected array + Guild schema refs in OpenAPI:\n%s", openAPI)
	}

	// Verify clean gofmt -l
	gofmtCmd := exec.Command("gofmt", "-l", filepath.Join(tmp, "internal/gen"))
	if out, err := gofmtCmd.CombinedOutput(); err != nil {
		t.Fatalf("gofmt -l failed: %v\n%s", err, string(out))
	} else if strings.TrimSpace(string(out)) != "" {
		t.Fatalf("unformatted generated files:\n%s", string(out))
	}

	writeTestFile(t, filepath.Join(tmp, "v15_integration_test.go"), `package main

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/BawNer/welsip/runtime/welsiprt"
	"v15app/internal/gen/di"
)

func TestV15RuntimeLimitsSliceOutputAndSingleContext(t *testing.T) {
	app := di.BuildApp(
		di.WithoutDefaultMiddleware(),
		di.WithoutInternalRoutes(),
		di.WithAuthenticator(welsiprt.NewBearerAuthenticator("secret")),
		di.WithMaxBodyBytes(64),
		di.WithMaxMultipartBytes(4096),
	)

	tok := welsiprt.SignToken("secret", welsiprt.Claims{Subject: "u-77"})

	// 1. Top-level array output: nil slice serializes as "[]" (not null!), non-empty as "[{...}]"
	reqNil := httptest.NewRequest(http.MethodGet, "/guilds?empty=1", nil)
	reqNil.Header.Set("Authorization", "Bearer "+tok)
	wNil := httptest.NewRecorder()
	app.Handler.ServeHTTP(wNil, reqNil)
	if wNil.Code != 200 || strings.TrimSpace(wNil.Body.String()) != "[]" {
		t.Fatalf("expected 200 [], got code=%d body=%q", wNil.Code, wNil.Body.String())
	}

	reqList := httptest.NewRequest(http.MethodGet, "/guilds", nil)
	reqList.Header.Set("Authorization", "Bearer "+tok)
	wList := httptest.NewRecorder()
	app.Handler.ServeHTTP(wList, reqList)
	if wList.Code != 200 || !strings.HasPrefix(strings.TrimSpace(wList.Body.String()), "[{\"id\":\"g1\",\"name\":\"Pilots (u-77)\"}]") {
		t.Fatalf("expected 200 JSON array with auth claims, got code=%d body=%q", wList.Code, wList.Body.String())
	}

	// 2. Direct single Go DTO output
	reqCreate := httptest.NewRequest(http.MethodPost, "/guilds", strings.NewReader("{\"name\":\"  Alpha  \"}"))
	wCreate := httptest.NewRecorder()
	app.Handler.ServeHTTP(wCreate, reqCreate)
	if wCreate.Code != 201 || strings.TrimSpace(wCreate.Body.String()) != "{\"id\":\"g-new\",\"name\":\"Alpha\"}" {
		t.Fatalf("expected 201 direct DTO JSON, got %d %q", wCreate.Code, wCreate.Body.String())
	}

	// 3. Global JSON limit (64B) rejects >64B on /guilds -> 413
	reqBigJSON := httptest.NewRequest(http.MethodPost, "/guilds", strings.NewReader("{\"name\":\""+strings.Repeat("a", 120)+"\"}"))
	wBigJSON := httptest.NewRecorder()
	app.Handler.ServeHTTP(wBigJSON, reqBigJSON)
	if wBigJSON.Code != 413 {
		t.Fatalf("expected 413 for >64B JSON, got %d: %s", wBigJSON.Code, wBigJSON.Body.String())
	}

	// 4. Per-route maxBody="512B" allows 200B JSON on /guilds/bulk and rejects >512B with 413
	reqBulkOK := httptest.NewRequest(http.MethodPost, "/guilds/bulk", strings.NewReader("{\"payload\":\""+strings.Repeat("x", 200)+"\"}"))
	wBulkOK := httptest.NewRecorder()
	app.Handler.ServeHTTP(wBulkOK, reqBulkOK)
	if wBulkOK.Code != 200 || !strings.Contains(wBulkOK.Body.String(), "\"len\":200") {
		t.Fatalf("expected 200 for 200B on maxBody=512B route, got %d: %s", wBulkOK.Code, wBulkOK.Body.String())
	}

	reqBulk413 := httptest.NewRequest(http.MethodPost, "/guilds/bulk", strings.NewReader("{\"payload\":\""+strings.Repeat("x", 600)+"\"}"))
	wBulk413 := httptest.NewRecorder()
	app.Handler.ServeHTTP(wBulk413, reqBulk413)
	if wBulk413.Code != 413 {
		t.Fatalf("expected 413 for >512B on maxBody=512B route, got %d: %s", wBulk413.Code, wBulk413.Body.String())
	}

	// 5. Multipart 300B upload succeeds despite JSON MaxBodyBytes=64, because MaxMultipartBytes=4096
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	fw, _ := mw.CreateFormFile("icon", "logo.png")
	_, _ = io.WriteString(fw, strings.Repeat("Z", 300))
	_ = mw.Close()
	reqMP := httptest.NewRequest(http.MethodPost, "/guilds/icon", &mp)
	reqMP.Header.Set("Content-Type", mw.FormDataContentType())
	wMP := httptest.NewRecorder()
	app.Handler.ServeHTTP(wMP, reqMP)
	if wMP.Code != 201 || !strings.Contains(wMP.Body.String(), "\"size\":300") {
		t.Fatalf("expected 201 for 300B multipart upload, got %d: %s", wMP.Code, wMP.Body.String())
	}
}
`)

	testCmd := exec.Command("go", "test", "-race", "-v", "./...")
	testCmd.Dir = tmp
	if out, err := testCmd.CombinedOutput(); err != nil {
		t.Fatalf("generated v15 project go test -race failed: %v\n%s", err, string(out))
	}
}
