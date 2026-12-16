package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestV16GroupedUseCasesTextUnmarshalerMetaAndJSONFallback(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}

	tmp := t.TempDir()
	writeTestFile(t, filepath.Join(tmp, "go.mod"), "module v16app\n\ngo 1.24\n\nrequire github.com/BawNer/welsip v0.0.0\n\nreplace github.com/BawNer/welsip => "+filepath.ToSlash(repoRoot)+"\n")
	writeTestFile(t, filepath.Join(tmp, "welsip.json"), `{
  "module": "v16app",
  "edition": "2026",
  "plugins": ["httpstd", "openapi"],
  "codegen": {
    "usecaseLayout": "grouped"
  },
  "lint": {
    "disable": ["missing-test"]
  }
}`)

	// Custom typed ID implementing TextUnmarshaler + IsZero
	writeTestFile(t, filepath.Join(tmp, "pkg/ids/id.go"), `package ids

import (
	"errors"
	"strings"
)

type GuildID string

func (g *GuildID) UnmarshalText(b []byte) error {
	s := string(b)
	if !strings.HasPrefix(s, "g-") || len(s) < 4 {
		return errors.New("invalid guild id")
	}
	*g = GuildID(s)
	return nil
}

func (g GuildID) IsZero() bool {
	return g == ""
}
`)

	writeTestFile(t, filepath.Join(tmp, "features/guilds/inspect.wsp"), `
<route method="GET" path="/api/v1/guilds/{guild_id}" auth="user" />

<contract>
  import (
    "time"
    "v16app/pkg/ids"
  )

  input {
    TargetGuildID ids.GuildID @from("path.guild_id") @validate("required")
    Since         *time.Time  @from("query.since")
    ActorID       ids.GuildID @from("auth.sub")
  }

  output {
    GuildID string
    ActorID string
    Since   string
    IP      string
    UA      string
    Host    string
    Scheme  string
    Tag     string
  }
</contract>

<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) {
    sinceStr := ""
    if in.Since != nil {
      sinceStr = in.Since.UTC().Format(time.RFC3339)
    }
    tag, _ := welsiprt.ClaimsData[string](ctx)
    return Output{
      GuildID: string(in.TargetGuildID),
      ActorID: string(in.ActorID),
      Since:   sinceStr,
      IP:      welsiprt.RequestClientIP(ctx),
      UA:      welsiprt.RequestUserAgent(ctx),
      Host:    welsiprt.RequestHost(ctx),
      Scheme:  welsiprt.RequestScheme(ctx),
      Tag:     tag,
    }, nil
  }
</usecase>

<test>
  func TestGuildInspect(t *testing.T) {
    uc := New()
    out, err := uc.Execute(context.Background(), Input{TargetGuildID: "g-123"})
    if err != nil || out.GuildID != "g-123" {
      t.Fatalf("unexpected (%+v, %v)", out, err)
    }
  }
</test>
`)

	writeTestFile(t, filepath.Join(tmp, "features/guilds/create.wsp"), `
<route method="POST" path="/api/v1/guilds" status="201" />

<contract>
  input {
    Name  string @validate("required,min=2,max=16") @normalize("trim")
    Email string @validate("required,email") @normalize("trim,lower")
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

	writeTestFile(t, filepath.Join(tmp, "features/ping.wsp"), `
<route method="GET" path="/ping" />
<contract>
  input {}
  output {
    OK bool
  }
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) {
    return Output{OK: true}, nil
  }
</usecase>
`)

	res, err := Compile(tmp)
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	if res.Project.UseCaseLayout != "grouped" {
		t.Fatalf("expected UseCaseLayout=grouped, got %q", res.Project.UseCaseLayout)
	}

	// Verify grouped files exist and per-feature dirs do NOT exist
	for _, wantRel := range []string{
		"internal/gen/usecase/guilds/guilds_inspect.go",
		"internal/gen/usecase/guilds/guilds_inspect_test.go",
		"internal/gen/usecase/guilds/guilds_create.go",
		"internal/gen/usecase/app/ping.go",
	} {
		if _, err := os.Stat(filepath.Join(tmp, filepath.FromSlash(wantRel))); err != nil {
			t.Fatalf("expected grouped file %s: %v", wantRel, err)
		}
	}

	// Verify decorator-free Execute has no closure `run := func`
	createBytes, err := os.ReadFile(filepath.Join(tmp, "internal/gen/usecase/guilds/guilds_create.go"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(createBytes), "run := func") {
		t.Fatalf("expected decorator-free Execute without run closure, got:\n%s", string(createBytes))
	}

	// Verify zero-map Validate() in ports/usecases.go
	portsBytes, err := os.ReadFile(filepath.Join(tmp, "internal/gen/ports/usecases.go"))
	if err != nil {
		t.Fatal(err)
	}
	portsStr := string(portsBytes)
	if strings.Contains(portsStr, "_seen") || strings.Contains(portsStr, "_addErr") {
		t.Fatalf("expected zero-map Validate without _seen/_addErr, got:\n%s", portsStr)
	}

	// Verify MuxDeps & NewMuxWithDeps in httpstd/handlers.go
	httpBytes, err := os.ReadFile(filepath.Join(tmp, "internal/gen/adapters/httpstd/handlers.go"))
	if err != nil {
		t.Fatal(err)
	}
	httpStr := string(httpBytes)
	if !strings.Contains(httpStr, "type MuxDeps struct") || !strings.Contains(httpStr, "func NewMuxWithDeps(") {
		t.Fatalf("expected MuxDeps and NewMuxWithDeps in handlers.go, got:\n%s", httpStr)
	}

	// Verify real gofmt -l is empty across generated tree
	gofmtCmd := exec.Command("gofmt", "-l", filepath.Join(tmp, "internal/gen"))
	if out, err := gofmtCmd.CombinedOutput(); err != nil {
		t.Fatalf("gofmt -l failed: %v\n%s", err, string(out))
	} else if trimmed := strings.TrimSpace(string(out)); trimmed != "" {
		t.Fatalf("expected clean gofmt -l, got:\n%s", trimmed)
	}

	writeTestFile(t, filepath.Join(tmp, "v16_integration_test.go"), `package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/BawNer/welsip/runtime/welsiprt"
	"v16app/internal/gen/di"
)

type testAuth struct{}

func (testAuth) Authenticate(r *http.Request) (*welsiprt.Claims, error) {
	sub := r.Header.Get("X-Sub")
	if sub == "" {
		sub = "g-auth1"
	}
	return &welsiprt.Claims{
		Subject: sub,
		Roles:   []string{"user"},
		Data:    "vip-tag",
	}, nil
}

func TestV16FeaturesEndToEnd(t *testing.T) {
	app := di.BuildApp(
		di.WithoutDefaultMiddleware(),
		di.WithoutInternalRoutes(),
		di.WithAuthenticator(testAuth{}),
		di.WithTrustedProxies("10.0.0.0/8"),
		di.WithPathParamError(func(field, raw string, err error) error {
			return welsiprt.ErrNotFound.WithMessage("bad path " + field)
		}),
		di.WithJSONFallback(),
	)

	// 1. Valid typed path TextUnmarshaler + query *time.Time + auth TextUnmarshaler + RequestState meta + ClaimsData
	req := httptest.NewRequest(http.MethodGet, "/api/v1/guilds/g-101?since=2026-12-16T08:00:00Z", nil)
	req.RemoteAddr = "10.0.0.5:9000"
	req.Host = "internal.svc"
	req.Header.Set("X-Forwarded-For", "198.51.100.42")
	req.Header.Set("X-Forwarded-Host", "pub.example.com")
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("User-Agent", "pilote-web/1.0")
	req.Header.Set("X-Sub", "g-actor9")

	rec := httptest.NewRecorder()
	app.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET valid status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got["guild_id"] != "g-101" || got["actor_id"] != "g-actor9" || got["since"] != "2026-12-16T08:00:00Z" ||
		got["ip"] != "198.51.100.42" || got["ua"] != "pilote-web/1.0" || got["host"] != "pub.example.com" ||
		got["scheme"] != "https" || got["tag"] != "vip-tag" {
		t.Fatalf("unexpected response payload: %+v", got)
	}

	// 2. Invalid path TextUnmarshaler -> mapped to 404 via WithPathParamError
	rec = httptest.NewRecorder()
	app.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/guilds/bad-id", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "bad path guild_id") {
		t.Fatalf("bad path expected 404 mapped error, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. Invalid query *time.Time -> 400 validation error
	rec = httptest.NewRecorder()
	app.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/guilds/g-101?since=not-a-time", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad query expected 400, got %d: %s", rec.Code, rec.Body.String())
	}

	// 4. Invalid auth TextUnmarshaler -> 401 unauthorized
	badAuthReq := httptest.NewRequest(http.MethodGet, "/api/v1/guilds/g-101", nil)
	badAuthReq.Header.Set("X-Sub", "invalid")
	rec = httptest.NewRecorder()
	app.Handler.ServeHTTP(rec, badAuthReq)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad auth TextUnmarshaler expected 401, got %d: %s", rec.Code, rec.Body.String())
	}

	// 5. JSON fallback for 404 unknown route and 405 wrong method
	rec = httptest.NewRecorder()
	app.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/does-not-exist", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Header().Get("Content-Type"), "application/json") || !strings.Contains(rec.Body.String(), "NOT_FOUND") {
		t.Fatalf("expected JSON 404 fallback, got %d (%s): %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}

	rec = httptest.NewRecorder()
	app.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/ping", nil))
	if rec.Code != http.StatusMethodNotAllowed || !strings.Contains(rec.Header().Get("Content-Type"), "application/json") || !strings.Contains(rec.Body.String(), "METHOD_NOT_ALLOWED") {
		t.Fatalf("expected JSON 405 fallback, got %d (%s): %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}

	// 6. Zero-map Validate() collects errors for multiple invalid fields with 1 issue per field
	badCreate := strings.NewReader("{\"name\":\"\",\"email\":\"bad\"}")
	req = httptest.NewRequest(http.MethodPost, "/api/v1/guilds", badCreate)
	rec = httptest.NewRecorder()
	app.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid create expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
	var errEnv struct {
		Fields map[string]string `+"`json:\"fields\"`"+`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &errEnv); err != nil {
		t.Fatal(err)
	}
	if errEnv.Fields["name"] == "" || errEnv.Fields["email"] == "" {
		t.Fatalf("expected both name and email errors, got %+v", errEnv.Fields)
	}
	_ = errors.New
}
`)

	testCmd := exec.Command("go", "test", "-race", "./...")
	testCmd.Dir = tmp
	if out, err := testCmd.CombinedOutput(); err != nil {
		t.Fatalf("go test -race ./... in compiled v16 project failed: %v\n%s", err, string(out))
	}
}
