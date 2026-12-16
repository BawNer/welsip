package compiler

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestV19ZeroReflectStaticRouterAndDecode(t *testing.T) {
	// 1. Verify runtime/welsiprt contains zero "reflect" imports anywhere.
	rtDir := filepath.Clean("../../runtime/welsiprt")
	err := filepath.WalkDir(rtDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		raw, rErr := os.ReadFile(p)
		if rErr != nil {
			return rErr
		}
		if strings.Contains(string(raw), `"reflect"`) {
			t.Fatalf("forbidden \"reflect\" import found in %s", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}

	tmp := t.TempDir()
	writeTestFile(t, filepath.Join(tmp, "go.mod"), "module v19app\n\ngo 1.24\n\nrequire github.com/BawNer/welsip v0.0.0\n\nreplace github.com/BawNer/welsip => "+filepath.ToSlash(repoRoot)+"\n")
	writeTestFile(t, filepath.Join(tmp, "welsip.json"), `{
  "module": "v19app",
  "edition": "2026",
  "plugins": ["httpstd", "metrics"],
  "lint": {
    "disable": ["missing-test"]
  }
}`)

	writeTestFile(t, filepath.Join(tmp, "domain/item.wsp"), `
<entity name="Item">
  SKU   string
  Qty   int
  Price int64
</entity>

<errors>
  ErrItemMissing = "item missing" @http(404)
</errors>
`)

	// Exact static GET + trailing param GET + multi-param GET + stateless auth GET + POST with nested entity slice + Nullable + time.Time fallback
	writeTestFile(t, filepath.Join(tmp, "features/items/list.wsp"), `
<route method="GET" path="/items" status="200" />
<contract>
  input {}
  output {
    Count int
  }
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) {
    return Output{Count: 2}, nil
  }
</usecase>
`)
	writeTestFile(t, filepath.Join(tmp, "features/items/get.wsp"), `
<route method="GET" path="/items/{id}" status="200" />
<contract>
  input {
    ID string @from("path.id") @validate("required")
  }
  output {
    ID string
  }
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) {
    if in.ID == "404" {
      return Output{}, domain.ErrItemMissing
    }
    return Output{ID: in.ID}, nil
  }
</usecase>
`)
	writeTestFile(t, filepath.Join(tmp, "features/guilds/channel_get.wsp"), `
<route method="GET" path="/guilds/{guild_id}/channels/{channel_id}" status="200" auth="guild:read" />
<contract>
  input {
    GuildID   string @from("path.guild_id")   @validate("required")
    ChannelID string @from("path.channel_id") @validate("required")
    Subject   string @from("auth.sub")
  }
  output {
    GuildID   string
    ChannelID string
    Subject   string
  }
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) {
    return Output{GuildID: in.GuildID, ChannelID: in.ChannelID, Subject: in.Subject}, nil
  }
</usecase>
`)
	writeTestFile(t, filepath.Join(tmp, "features/orders/create.wsp"), `
<route method="POST" path="/orders" status="201" maxBody="512B" />
<contract>
  import "time"
  input {
    IgnoreMe string                   @from("auth.sub")
    Name     string                   @normalize("trim") @validate("required,min=2")
    Note     welsiprt.Nullable[string]
    At       *time.Time
    Items    []domain.Item            @validate("min=1")
  }
  output {
    Name  string
    Total int64
    Note  string
  }
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) {
    var total int64
    for _, it := range in.Items {
      total += int64(it.Qty) * it.Price
    }
    note := ""
    if in.Note.Valid {
      note = in.Note.Value
    }
    return Output{Name: in.Name, Total: total, Note: note}, nil
  }
</usecase>
`)

	res, err := Compile(tmp)
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	byPath := map[string]string{}
	for _, f := range res.Files {
		byPath[f.RelPath] = f.Content
	}

	handlers := byPath["internal/gen/adapters/httpstd/handlers.go"]
	if strings.Contains(handlers, "NewServeMux()") {
		t.Fatalf("expected compile-time static router instead of http.NewServeMux()")
	}
	if strings.Contains(handlers, "NewRequestStateForConfig") {
		t.Fatalf("expected stateless auth route to skip RequestState allocation:\n%s", handlers)
	}
	if !strings.Contains(handlers, "r.SetPathValue(\"guild_id\"") {
		t.Fatalf("expected custom Authorizer compatibility r.SetPathValue fallback")
	}

	wire := byPath["internal/gen/di/wire_gen.go"]
	if strings.Contains(wire, "NewBackgroundPool") {
		t.Fatalf("expected wire_gen.go to skip BackgroundPool when no async features exist")
	}

	portsCode := byPath["internal/gen/ports/usecases.go"]
	if !strings.Contains(portsCode, "func (v *OrdersCreateInput) UnmarshalJSONBytes(") ||
		!strings.Contains(portsCode, "var _issBuf [") {
		t.Fatalf("expected UnmarshalJSONBytes and stack _issBuf in ports/usecases.go")
	}

	writeTestFile(t, filepath.Join(tmp, "v19_runtime_test.go"), `package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/BawNer/welsip/runtime/welsiprt"
	"v19app/internal/gen/di"
)

type pathCheckAuth struct{}

func (pathCheckAuth) Authorize(ctx context.Context, claims *welsiprt.Claims, rule string, r *http.Request) error {
	if rule == "guild:read" && r.PathValue("guild_id") == "blocked" {
		return welsiprt.ErrNotFound
	}
	return nil
}

type okAuth struct{}

func (okAuth) Authenticate(r *http.Request) (*welsiprt.Claims, error) {
	return &welsiprt.Claims{Subject: "u-77"}, nil
}

func TestV19StaticRouterDecodeAndAuth(t *testing.T) {
	extraHit := false
	app := di.BuildApp(
		di.WithoutDefaultMiddleware(),
		di.WithJSONFallback(),
		di.WithAuthenticator(okAuth{}),
		di.WithAuthorizer(pathCheckAuth{}),
		di.WithRoute("GET /extra/ping", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			extraHit = true
			w.WriteHeader(http.StatusOK)
		})),
	)

	// 1. Exact static route + HEAD support
	rec := httptest.NewRecorder()
	app.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/items", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "\"count\":2") {
		t.Fatalf("GET /items = %d: %s", rec.Code, rec.Body.String())
	}
	recHead := httptest.NewRecorder()
	app.Handler.ServeHTTP(recHead, httptest.NewRequest(http.MethodHead, "/items", nil))
	if recHead.Code != http.StatusOK {
		t.Fatalf("HEAD /items = %d", recHead.Code)
	}

	// 2. Trailing param fast path + preencoded 404
	recGet := httptest.NewRecorder()
	app.Handler.ServeHTTP(recGet, httptest.NewRequest(http.MethodGet, "/items/abc", nil))
	if recGet.Code != http.StatusOK || !strings.Contains(recGet.Body.String(), "\"id\":\"abc\"") {
		t.Fatalf("GET /items/abc = %d: %s", recGet.Code, recGet.Body.String())
	}
	rec404 := httptest.NewRecorder()
	app.Handler.ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/items/404", nil))
	if rec404.Code != http.StatusNotFound || !strings.Contains(rec404.Body.String(), "ErrItemMissing") {
		t.Fatalf("GET /items/404 = %d: %s", rec404.Code, rec404.Body.String())
	}

	// 3. Multi-param stateless auth route + custom Authorizer reading r.PathValue
	recMulti := httptest.NewRecorder()
	reqMulti := httptest.NewRequest(http.MethodGet, "/guilds/g9/channels/c3", nil)
	app.Handler.ServeHTTP(recMulti, reqMulti)
	if recMulti.Code != http.StatusOK ||
		!strings.Contains(recMulti.Body.String(), "\"guild_id\":\"g9\"") ||
		!strings.Contains(recMulti.Body.String(), "\"channel_id\":\"c3\"") ||
		!strings.Contains(recMulti.Body.String(), "\"subject\":\"u-77\"") {
		t.Fatalf("GET multi-param = %d: %s", recMulti.Code, recMulti.Body.String())
	}
	recBlocked := httptest.NewRecorder()
	app.Handler.ServeHTTP(recBlocked, httptest.NewRequest(http.MethodGet, "/guilds/blocked/channels/c3", nil))
	if recBlocked.Code != http.StatusNotFound {
		t.Fatalf("expected custom authorizer 404 via PathValue, got %d", recBlocked.Code)
	}

	// 4. 405 with Allow + JSONFallback and 404 JSONFallback
	rec405 := httptest.NewRecorder()
	app.Handler.ServeHTTP(rec405, httptest.NewRequest(http.MethodDelete, "/items/abc", nil))
	if rec405.Code != http.StatusMethodNotAllowed || rec405.Header().Get("Allow") != "GET, HEAD" ||
		!strings.Contains(rec405.Body.String(), "METHOD_NOT_ALLOWED") {
		t.Fatalf("405 mismatch: code=%d allow=%q body=%s", rec405.Code, rec405.Header().Get("Allow"), rec405.Body.String())
	}
	recMiss := httptest.NewRecorder()
	app.Handler.ServeHTTP(recMiss, httptest.NewRequest(http.MethodGet, "/no/such/route", nil))
	if recMiss.Code != http.StatusNotFound || !strings.Contains(recMiss.Body.String(), "NOT_FOUND") {
		t.Fatalf("404 JSONFallback mismatch: code=%d body=%s", recMiss.Code, recMiss.Body.String())
	}

	// 5. POST DecodeJSON with nested entity slice + Nullable + time.Time fallback + maxBody 413
	recPost := httptest.NewRecorder()
	body := "{\"name\":\"  Ada \",\"note\":\"vip\",\"at\":\"2026-12-16T10:00:00Z\",\"items\":[{\"sku\":\"S1\",\"qty\":2,\"price\":350}]}"
	app.Handler.ServeHTTP(recPost, httptest.NewRequest(http.MethodPost, "/orders", strings.NewReader(body)))
	if recPost.Code != http.StatusCreated || !strings.Contains(recPost.Body.String(), "\"total\":700") || !strings.Contains(recPost.Body.String(), "\"note\":\"vip\"") {
		t.Fatalf("POST /orders = %d: %s", recPost.Code, recPost.Body.String())
	}
	rec413 := httptest.NewRecorder()
	tooBig := "{\"name\":\"" + strings.Repeat("x", 600) + "\",\"items\":[{\"sku\":\"S1\",\"qty\":1,\"price\":1}]}"
	app.Handler.ServeHTTP(rec413, httptest.NewRequest(http.MethodPost, "/orders", strings.NewReader(tooBig)))
	if rec413.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 on oversized POST, got %d: %s", rec413.Code, rec413.Body.String())
	}

	// 6. Extra route escape hatch
	recExtra := httptest.NewRecorder()
	app.Handler.ServeHTTP(recExtra, httptest.NewRequest(http.MethodGet, "/extra/ping", nil))
	if !extraHit || recExtra.Code != http.StatusOK {
		t.Fatalf("expected WithRoute extra handler hit, code=%d hit=%v", recExtra.Code, extraHit)
	}
}
`)

	testCmd := exec.Command("go", "test", "-race", "./...")
	testCmd.Dir = tmp
	if out, err := testCmd.CombinedOutput(); err != nil {
		t.Fatalf("go test -race ./... in compiled v19 project failed: %v\n%s", err, string(out))
	}
}
