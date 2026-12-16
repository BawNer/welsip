package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestV17OptimizationsAndAsyncRuntime(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}

	tmp := t.TempDir()
	writeTestFile(t, filepath.Join(tmp, "go.mod"), "module v17app\n\ngo 1.24\n\nrequire github.com/BawNer/welsip v0.0.0\n\nreplace github.com/BawNer/welsip => "+filepath.ToSlash(repoRoot)+"\n")
	writeTestFile(t, filepath.Join(tmp, "welsip.json"), `{
  "module": "v17app",
  "edition": "2026",
  "plugins": ["httpstd"],
  "lint": {
    "disable": ["missing-test"]
  }
}`)

	writeTestFile(t, filepath.Join(tmp, "domain/item.wsp"), `
<entity name="Item">
  ID    string
  Price int64
  Qty   int
</entity>

<errors>
  ErrBadItem = "bad item" @http(400)
</errors>
`)

	// Stateless GET route -> dead-RequestState elimination + AppendJSON
	writeTestFile(t, filepath.Join(tmp, "features/items/get.wsp"), `
<route method="GET" path="/items/{id}" />
<contract>
  input {
    ID string @from("path.id") @validate("required,min=2,max=16")
  }
  output {
    Item *domain.Item
    Tag  string
  }
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) {
    return Output{
      Item: &domain.Item{ID: in.ID, Price: 150, Qty: 2},
      Tag:  "fast",
    }, nil
  }
</usecase>
`)

	// Auth + After hook + EventBus publish + Validation CSE
	writeTestFile(t, filepath.Join(tmp, "features/items/create.wsp"), `
<route method="POST" path="/items" status="201" auth="user" />
<contract>
  input {
    UserID string @from("auth.sub")
    Name   string @validate("required,min=3,max=32")
    Email  string @validate("required,email")
  }
  output {
    ID     string
    UserID string
  }
</contract>
<usecase>
  bus := inject[welsiprt.EventBus]()
  async func Execute(in Input) (Output, error) {
    if in.Name == "fail-hook" {
      welsiprt.After(ctx, func(bg context.Context) error {
        return nil
      })
      return Output{}, domain.ErrBadItem
    }
    welsiprt.After(ctx, func(bg context.Context) error {
      return bus.Publish(bg, "item.created", map[string]string{"id": "itm-1", "name": in.Name})
    })
    return Output{ID: "itm-1", UserID: in.UserID}, nil
  }
</usecase>
`)

	// Async subscribe handler
	writeTestFile(t, filepath.Join(tmp, "features/items/on_created.wsp"), `
<subscribe topic="item.created" async="true" />
<contract>
  input {
    ID   string
    Name string
  }
  output {}
</contract>
<usecase>
  async func Execute(in Input) (Output, error) {
    return Output{}, nil
  }
</usecase>
`)

	// SWR @cache route
	writeTestFile(t, filepath.Join(tmp, "features/items/cached.wsp"), `
<route method="GET" path="/cached/{id}" />
<contract>
  input {
    ID string @from("path.id") @validate("required")
  }
  output {
    Value string
  }
</contract>
<usecase>
  @cache(ttl="30ms", key="in.ID", swr="2s")
  async func Execute(in Input) (Output, error) {
    return Output{Value: "fresh:" + in.ID}, nil
  }
</usecase>
`)

	if _, err := Compile(tmp); err != nil {
		t.Fatalf("Compile failed: %v", err)
	}

	// Verify AppendJSON + CSE Validate in ports/usecases.go and domain/item.go
	portsBytes, err := os.ReadFile(filepath.Join(tmp, "internal/gen/ports/usecases.go"))
	if err != nil {
		t.Fatal(err)
	}
	portsStr := string(portsBytes)
	if !strings.Contains(portsStr, "AppendJSON(dst []byte) []byte") {
		t.Fatalf("expected AppendJSON method generated on Outputs in ports/usecases.go")
	}
	if !strings.Contains(portsStr, "if _s := strings.TrimSpace(in.Name); _s == \"\"") ||
		!strings.Contains(portsStr, "else if _n := utf8.RuneCountInString(_s); _n < 3") {
		t.Fatalf("expected CSE hoisted _s and _n in Validate(), got:\n%s", portsStr)
	}

	// Verify dead-RequestState elimination & direct _claims.Subject in handlers.go
	httpBytes, err := os.ReadFile(filepath.Join(tmp, "internal/gen/adapters/httpstd/handlers.go"))
	if err != nil {
		t.Fatal(err)
	}
	httpStr := string(httpBytes)
	if !strings.Contains(httpStr, "in.UserID = _claims.Subject") || strings.Contains(httpStr, "ClaimField(r.Context()") {
		t.Fatalf("expected direct _claims.Subject binding without ClaimField lookup, got:\n%s", httpStr)
	}
	// Out of 3 HTTP routes (/items/{id}, /items, /cached/{id}), /items/{id} must NOT call NewRequestStateForConfig
	if got := strings.Count(httpStr, "NewRequestStateForConfig("); got != 2 {
		t.Fatalf("expected 2 NewRequestStateForConfig calls (stateless /items/{id} eliminated), got %d:\n%s", got, httpStr)
	}

	// Verify CachedSWR emitted in items_cached/usecase.go
	cachedUC, err := os.ReadFile(filepath.Join(tmp, "internal/gen/usecase/items_cached/usecase.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cachedUC), "welsiprt.CachedSWR[Output]") {
		t.Fatalf("expected CachedSWR call in items_cached/usecase.go, got:\n%s", string(cachedUC))
	}

	// Verify gofmt -l is completely clean
	gofmtCmd := exec.Command("gofmt", "-l", filepath.Join(tmp, "internal/gen"))
	if out, err := gofmtCmd.CombinedOutput(); err != nil {
		t.Fatalf("gofmt -l failed: %v\n%s", err, string(out))
	} else if trimmed := strings.TrimSpace(string(out)); trimmed != "" {
		t.Fatalf("expected clean gofmt -l, got:\n%s", trimmed)
	}

	writeTestFile(t, filepath.Join(tmp, "v17_integration_test.go"), `package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BawNer/welsip/runtime/welsiprt"
	"v17app/internal/gen/di"
	"v17app/internal/gen/domain"
	"v17app/internal/gen/ports"
)

type stubAuth struct{}

func (stubAuth) Authenticate(r *http.Request) (*welsiprt.Claims, error) {
	return &welsiprt.Claims{Subject: "usr-99", Roles: []string{"user"}}, nil
}

type trackingBus struct {
	inner     *welsiprt.MemoryEventBus
	published atomic.Int32
}

func (b *trackingBus) Subscribe(topic string, fn func(context.Context, []byte) error) {
	b.inner.Subscribe(topic, func(ctx context.Context, payload []byte) error {
		b.published.Add(1)
		return fn(ctx, payload)
	})
}

func (b *trackingBus) Publish(ctx context.Context, topic string, payload any) error {
	return b.inner.Publish(ctx, topic, payload)
}

func TestV17RuntimeEndToEnd(t *testing.T) {
	bus := &trackingBus{inner: welsiprt.NewMemoryEventBus()}
	app := di.BuildApp(
		di.WithoutDefaultMiddleware(),
		di.WithoutInternalRoutes(),
		di.WithAuthenticator(stubAuth{}),
		di.WithEventBus(bus),
	)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app.StartWorkers(ctx)

	// 1. Stateless GET + AppendJSON byte-for-byte parity vs encoding/json
	rec := httptest.NewRecorder()
	app.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/items/abc", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /items/abc status = %d: %s", rec.Code, rec.Body.String())
	}
	wantStruct := ports.ItemsGetOutput{
		Item: &domain.Item{ID: "abc", Price: 150, Qty: 2},
		Tag:  "fast",
	}
	wantJSON, _ := json.Marshal(wantStruct)
	if !bytes.Equal(bytes.TrimSpace(rec.Body.Bytes()), wantJSON) {
		t.Fatalf("AppendJSON mismatch:\n got: %s\nwant: %s", rec.Body.String(), wantJSON)
	}

	// 2. Failing POST must NOT run After hook
	req := httptest.NewRequest(http.MethodPost, "/items", strings.NewReader("{\"name\":\"fail-hook\",\"email\":\"a@example.com\"}"))
	rec = httptest.NewRecorder()
	app.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on ErrBadItem, got %d", rec.Code)
	}

	// 3. Successful POST triggers After hook -> publishes to async <subscribe>
	req = httptest.NewRequest(http.MethodPost, "/items", strings.NewReader("{\"name\":\"widget\",\"email\":\"a@example.com\"}"))
	rec = httptest.NewRecorder()
	app.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "\"user_id\":\"usr-99\"") {
		t.Fatalf("expected direct claim usr-99 in response, got %s", rec.Body.String())
	}

	// Graceful Close drains both After hook and async subscriber!
	if err := app.Close(context.Background()); err != nil {
		t.Fatalf("app.Close failed: %v", err)
	}
	if bus.published.Load() != 1 {
		t.Fatalf("expected async subscriber fired exactly once (not on failed POST), got %d", bus.published.Load())
	}

	// 4. SWR @cache endpoint responds with expected payload
	rec = httptest.NewRecorder()
	app.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/cached/z1", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "fresh:z1") {
		t.Fatalf("cached route = %d: %s", rec.Code, rec.Body.String())
	}
	_ = time.Second
}
`)

	testCmd := exec.Command("go", "test", "-race", "./...")
	testCmd.Dir = tmp
	if out, err := testCmd.CombinedOutput(); err != nil {
		t.Fatalf("go test -race ./... in compiled v17 project failed: %v\n%s", err, string(out))
	}
}
