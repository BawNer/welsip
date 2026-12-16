package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompileAndGoBuild(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	writeTestFile(t, filepath.Join(tmp, "go.mod"), "module sampleapp\n\ngo 1.24\n\nrequire github.com/BawNer/welsip v0.0.0\n\nreplace github.com/BawNer/welsip => "+filepath.ToSlash(repoRoot)+"\n")
	writeTestFile(t, filepath.Join(tmp, "welsip.json"), `{
  "module": "sampleapp",
  "addr": ":18080",
  "edition": "2026",
  "plugins": ["httpstd", "memstore", "openapi"]
}`)

	writeTestFile(t, filepath.Join(tmp, "domain/item.wsp"), `
<entity name="Item">
  ID   string
  Name string
  Qty  int
</entity>

<errors>
  ErrItemNotFound = "item not found" @http(404)
</errors>

<domain>
  func NewItem(id, name string, qty int) *Item {
    return &Item{ID: id, Name: name, Qty: qty}
  }
</domain>
`)

	writeTestFile(t, filepath.Join(tmp, "features/items/create.wsp"), `
<route method="POST" path="/items" status="201" />

<store port="ItemsRepo" entity="domain.Item" key="ID" />

<contract>
  input {
    ID   string @validate("required")
    Name string @validate("required")
    Qty  int    @validate("min=1")
  }
  output {
    ID string
  }
</contract>

<usecase>
  items := inject[ports.ItemsRepo]()

  @tx
  @trace("items.create")
  async func Execute(in Input) (Output, error) {
    it := domain.NewItem(in.ID, in.Name, in.Qty)
    items.Save(ctx, it)?
    return Output{ID: it.ID}, nil
  }
</usecase>
`)

	res, err := Compile(tmp)
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	if res.Stats.Written == 0 {
		t.Fatal("expected generated files to be written")
	}

	// Verify incremental build keeps unchanged files untouched
	res2, err := Compile(tmp)
	if err != nil {
		t.Fatalf("second Compile failed: %v", err)
	}
	if res2.Stats.Written != 0 || res2.Stats.Unchanged != res.Stats.Written {
		t.Fatalf("expected all files unchanged on 2nd run, got %+v", res2.Stats)
	}

	// Verify generated project compiles with `go build`
	cmd := exec.Command("go", "build", "./internal/gen/cmd/server")
	cmd.Dir = tmp
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build generated server failed: %v\n%s", err, string(out))
	}
}

func TestV03DecoratorsAuthRateLimitWorkersMocksAndTest(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	writeTestFile(t, filepath.Join(tmp, "go.mod"), "module v3app\n\ngo 1.24\n\nrequire github.com/BawNer/welsip v0.0.0\n\nreplace github.com/BawNer/welsip => "+filepath.ToSlash(repoRoot)+"\n")
	writeTestFile(t, filepath.Join(tmp, "welsip.json"), `{
  "module": "v3app",
  "addr": ":18081",
  "edition": "2026",
  "plugins": ["httpstd", "memstore", "openapi"]
}`)

	writeTestFile(t, filepath.Join(tmp, "domain/note.wsp"), `
<entity name="Note">
  ID     string
  UserID string
  Text   string
</entity>
`)

	writeTestFile(t, filepath.Join(tmp, "features/notes/get.wsp"), `
<route method="GET" path="/notes/{id}" auth="user" rateLimit="30/m" />

<store port="NotesRepo" entity="domain.Note" key="ID" />

<contract>
  input {
    ID     string @from("path.id") @validate("required")
    UserID string @from("auth.sub")
  }
  output {
    Text string
  }
</contract>

<usecase>
  notes := inject[ports.NotesRepo]()

  @cache(ttl="10s", key="in.ID")
  @trace("notes.get")
  async func Execute(in Input) (Output, error) {
    n := notes.GetByID(ctx, in.ID)?
    if n == nil {
      return Output{Text: "missing"}, nil
    }
    return Output{Text: n.Text}, nil
  }
</usecase>

<test>
  func TestGetNoteWithMockAndCache(t *testing.T) {
    repo := &mocks.MockNotesRepo{
      GetByIDFunc: func(ctx context.Context, id string) (*domain.Note, error) {
        return &domain.Note{ID: id, Text: "hello"}, nil
      },
    }
    uc := New(welsiprt.NewMemoryCache(), repo)
    out1, err := uc.Execute(context.Background(), Input{ID: "n1", UserID: "u1"})
    if err != nil || out1.Text != "hello" {
      t.Fatalf("unexpected out1=%+v err=%v", out1, err)
    }
    out2, err := uc.Execute(context.Background(), Input{ID: "n1", UserID: "u1"})
    if err != nil || out2.Text != "hello" {
      t.Fatalf("unexpected out2=%+v err=%v", out2, err)
    }
    if repo.GetByIDCalls != 1 {
      t.Fatalf("expected cache hit with 1 repo call, got %d", repo.GetByIDCalls)
    }
  }
</test>
`)

	writeTestFile(t, filepath.Join(tmp, "features/notes/cleanup.wsp"), `
<cron every="1m" />
<contract>
  input {}
  output {}
</contract>
<usecase>
  async func Execute(in Input) (Output, error) {
    return Output{}, nil
  }
</usecase>
`)

	writeTestFile(t, filepath.Join(tmp, "features/notes/audit.wsp"), `
<subscribe topic="note.created" />
<contract>
  input {
    NoteID string
  }
  output {}
</contract>
<usecase>
  async func Execute(in Input) (Output, error) {
    _ = in.NoteID
    return Output{}, nil
  }
</usecase>
`)

	if _, err := Compile(tmp); err != nil {
		t.Fatalf("Compile failed: %v", err)
	}

	buildCmd := exec.Command("go", "build", "-o", filepath.Join(tmp, "srv-bin"), "./internal/gen/cmd/server")
	buildCmd.Dir = tmp
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, string(out))
	}

	testCmd := exec.Command("go", "test", "./internal/gen/...")
	testCmd.Dir = tmp
	if out, err := testCmd.CombinedOutput(); err != nil {
		t.Fatalf("generated go test failed: %v\n%s", err, string(out))
	}
}

func TestCustomProviderEscapeHatch(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	writeTestFile(t, filepath.Join(tmp, "go.mod"), "module escapeapp\n\ngo 1.24\n\nrequire github.com/BawNer/welsip v0.0.0\n\nreplace github.com/BawNer/welsip => "+filepath.ToSlash(repoRoot)+"\n")
	writeTestFile(t, filepath.Join(tmp, "pkg/custom/greeter.go"), `package custom

type Greeter interface {
	Greet(name string) string
}

type StaticGreeter struct{}

func NewGreeter() Greeter { return StaticGreeter{} }
func (StaticGreeter) Greet(name string) string { return "hi " + name }
`)
	writeTestFile(t, filepath.Join(tmp, "welsip.json"), `{
  "module": "escapeapp",
  "edition": "2026",
  "plugins": ["httpstd"],
  "providers": [
    {
      "port": "custom.Greeter",
      "import": "escapeapp/pkg/custom",
      "expr": "custom.NewGreeter()"
    }
  ]
}`)
	writeTestFile(t, filepath.Join(tmp, "features/hello/get.wsp"), `
<route method="GET" path="/hello" />
<contract>
  input {}
  output {
    Msg string
  }
</contract>
<usecase>
  greeter := inject[custom.Greeter]()
  async func Execute(in Input) (Output, error) {
    return Output{Msg: greeter.Greet("welsip")}, nil
  }
</usecase>
`)

	if _, err := Compile(tmp); err != nil {
		t.Fatalf("Compile failed: %v", err)
	}

	buildCmd := exec.Command("go", "build", "-o", filepath.Join(tmp, "escape-srv"), "./internal/gen/cmd/server")
	buildCmd.Dir = tmp
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build escapeapp failed: %v\n%s", err, string(out))
	}
}

func TestArchCheckRejectsHTTPInDomain(t *testing.T) {
	tmp := t.TempDir()
	writeTestFile(t, filepath.Join(tmp, "welsip.json"), `{"module":"badapp"}`)
	writeTestFile(t, filepath.Join(tmp, "domain/bad.wsp"), `
<domain>
  import "net/http"
  func Bad(w http.ResponseWriter) {}
</domain>
`)
	_, err := Compile(tmp)
	if err == nil || !strings.Contains(err.Error(), "clean architecture violation") {
		t.Fatalf("expected clean architecture violation error, got %v", err)
	}
}

func writeTestFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
