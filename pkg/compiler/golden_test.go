package compiler

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGoldenCleanArchitectureAndEditionToggles(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}

	// 1. Standard 2026 edition with HTTP + RPC + Metrics + Memstore
	tmp := t.TempDir()
	writeTestFile(t, filepath.Join(tmp, "go.mod"), "module goldenapp\n\ngo 1.24\n\nrequire github.com/BawNer/welsip v0.0.0\n\nreplace github.com/BawNer/welsip => "+filepath.ToSlash(repoRoot)+"\n")
	writeTestFile(t, filepath.Join(tmp, "welsip.json"), `{
  "module": "goldenapp",
  "edition": "2026",
  "plugins": ["httpstd", "rpc", "memstore", "metrics", "openapi"]
}`)
	writeTestFile(t, filepath.Join(tmp, "domain/task.wsp"), `
<entity name="Task">
  ID    string
  Title string
</entity>
`)
	writeTestFile(t, filepath.Join(tmp, "features/tasks/create.wsp"), `
<route method="POST" path="/tasks" status="201" />
<rpc service="TasksService" method="CreateTask" />
<store port="TasksRepo" entity="domain.Task" key="ID" />
<contract>
  input {
    Title string @validate("required")
  }
  output {
    TaskID string
  }
</contract>
<usecase>
  tasks := inject[ports.TasksRepo]()

  @trace("tasks.create")
  async func Execute(in Input) (Output, error) {
    task := &domain.Task{ID: "t-1", Title: in.Title}
    tasks.Save(task)?
    return Output{TaskID: task.ID}, nil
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

	// Verify Clean Architecture invariants & //line directives
	expectedFiles := []string{
		"internal/gen/domain/task.go",
		"internal/gen/ports/usecases.go",
		"internal/gen/ports/tasks_repo.go",
		"internal/gen/mocks/mocks_gen.go",
		"internal/gen/usecase/tasks_create/usecase.go",
		"internal/gen/adapters/httpstd/handlers.go",
		"internal/gen/adapters/rpc/handlers.go",
		"internal/gen/di/wire_gen.go",
		"internal/gen/cmd/server/main.go",
		"api/proto/goldenapp.proto",
		"docs/openapi.yaml",
	}
	for _, rel := range expectedFiles {
		if _, ok := byPath[rel]; !ok {
			t.Fatalf("missing expected generated artifact %s", rel)
		}
	}

	if !strings.Contains(byPath["internal/gen/usecase/tasks_create/usecase.go"], "//line features/tasks/create.wsp:") {
		t.Fatalf("expected //line directive in generated usecase")
	}
	if !strings.Contains(byPath["internal/gen/di/wire_gen.go"], "func BuildApp(opts ...AppOption) *App") ||
		!strings.Contains(byPath["internal/gen/di/wire_gen.go"], `rootMux.Handle("/rpc/"`) {
		t.Fatalf("expected multi-transport DI wiring in wire_gen.go:\n%s", byPath["internal/gen/di/wire_gen.go"])
	}

	buildCmd := exec.Command("go", "build", "-o", filepath.Join(tmp, "golden-srv"), "./internal/gen/cmd/server")
	buildCmd.Dir = tmp
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, string(out))
	}

	// 2. Verify "pure-go" edition compiles valid standard Go without sugar rewrites
	pureDir := t.TempDir()
	writeTestFile(t, filepath.Join(pureDir, "go.mod"), "module pureapp\n\ngo 1.24\n\nrequire github.com/BawNer/welsip v0.0.0\n\nreplace github.com/BawNer/welsip => "+filepath.ToSlash(repoRoot)+"\n")
	writeTestFile(t, filepath.Join(pureDir, "welsip.json"), `{
  "module": "pureapp",
  "edition": "pure-go",
  "plugins": ["httpstd"]
}`)
	writeTestFile(t, filepath.Join(pureDir, "features/ping/get.wsp"), `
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
	if _, err := Compile(pureDir); err != nil {
		t.Fatalf("pure-go Compile failed: %v", err)
	}
	pureCmd := exec.Command("go", "build", "-o", filepath.Join(pureDir, "pure-srv"), "./internal/gen/cmd/server")
	pureCmd.Dir = pureDir
	if out, err := pureCmd.CombinedOutput(); err != nil {
		t.Fatalf("pure-go build failed: %v\n%s", err, string(out))
	}
}
