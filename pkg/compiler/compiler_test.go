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
	writeTestFile(t, filepath.Join(tmp, "go.mod"), "module sampleapp\n\ngo 1.24\n\nrequire gwan v0.0.0\n\nreplace gwan => "+filepath.ToSlash(repoRoot)+"\n")
	writeTestFile(t, filepath.Join(tmp, "gwan.json"), `{
  "module": "sampleapp",
  "addr": ":18080",
  "plugins": ["httpstd", "memstore", "openapi"]
}`)

	writeTestFile(t, filepath.Join(tmp, "domain/item.gwan"), `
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

	writeTestFile(t, filepath.Join(tmp, "features/items/create.gwan"), `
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

func TestArchCheckRejectsHTTPInDomain(t *testing.T) {
	tmp := t.TempDir()
	writeTestFile(t, filepath.Join(tmp, "gwan.json"), `{"module":"badapp"}`)
	writeTestFile(t, filepath.Join(tmp, "domain/bad.gwan"), `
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
