package lint

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, p, c string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLintRules(t *testing.T) {
	tmp := t.TempDir()
	writeFile(t, filepath.Join(tmp, "welsip.json"), `{"module":"lintapp"}`)
	writeFile(t, filepath.Join(tmp, "domain/item.wsp"), `
<entity name="Item">
  ID string
</entity>
`)
	writeFile(t, filepath.Join(tmp, "features/items/a.wsp"), `
<route method="GET" path="/items/{id}" />
<store port="ItemsRepo" entity="domain.Item" key="ID" />
<contract>
  input {
    ID string @from("path.id")
  }
  output {}
</contract>
<usecase>
  items := inject[ports.ItemsRepo]()
  async func Execute(in Input) (Output, error) {
    return Output{}, nil
  }
</usecase>
`)
	writeFile(t, filepath.Join(tmp, "features/items/b.wsp"), `
<route method="GET" path="/items/{id}" />
<contract>
  input {}
  output {}
</contract>
<usecase>
  async func Execute(in Input) (Output, error) {
    return Output{}, nil
  }
</usecase>
<test>
  func TestB(t *testing.T) {}
</test>
`)

	issues, err := LintProject(tmp)
	if err != nil {
		t.Fatalf("LintProject failed: %v", err)
	}

	rules := map[string]bool{}
	for _, iss := range issues {
		rules[iss.Rule] = true
	}

	for _, want := range []string{"duplicate-route", "unused-inject", "missing-test", "path-param-validate"} {
		if !rules[want] {
			t.Fatalf("expected rule %q in issues, got %+v", want, issues)
		}
	}
}

func TestLintCleanProject(t *testing.T) {
	tmp := t.TempDir()
	writeFile(t, filepath.Join(tmp, "welsip.json"), `{"module":"cleanapp"}`)
	writeFile(t, filepath.Join(tmp, "features/ping/get.wsp"), `
<route method="GET" path="/ping/{id}" />
<contract>
  input {
    ID string @from("path.id") @validate("required")
  }
  output {
    OK bool
  }
</contract>
<usecase>
  async func Execute(in Input) (Output, error) {
    return Output{OK: true}, nil
  }
</usecase>
<test>
  func TestPing(t *testing.T) {}
</test>
`)

	issues, err := LintProject(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 0 {
		t.Fatalf("expected 0 issues on clean project, got %+v", issues)
	}
}

func TestLintDisableOptionInConfig(t *testing.T) {
	tmp := t.TempDir()
	writeFile(t, filepath.Join(tmp, "welsip.json"), `{"module":"lintdisable","lint":{"disable":["missing-test","path-param-validate"]}}`)
	writeFile(t, filepath.Join(tmp, "features/ping/get.wsp"), `
<route method="GET" path="/ping/{id}" />
<contract>
  input {
    ID string @from("path.id")
  }
  output {}
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) {
    return Output{}, nil
  }
</usecase>
`)

	issues, err := LintProject(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 0 {
		t.Fatalf("expected 0 issues with lint.disable, got %+v", issues)
	}
}

func TestLintStructureRules(t *testing.T) {
	tmp := t.TempDir()
	writeFile(t, filepath.Join(tmp, "welsip.json"), `{"module":"structapp"}`)

	// Root-level features/orphan.wsp triggers feature-layout, and >150 lines triggers fat-usecase.
	var body strings.Builder
	for i := 0; i < 155; i++ {
		body.WriteString(fmt.Sprintf("  _ = %d\n", i))
	}
	writeFile(t, filepath.Join(tmp, "features/orphan.wsp"), fmt.Sprintf(`
<route method="GET" path="/orphan" />
<contract>
  input {}
  output {}
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) {
%s    return Output{}, nil
  }
</usecase>
<test>
  func TestOrphan(t *testing.T) {}
</test>
`, body.String()))

	issues, err := LintProject(tmp)
	if err != nil {
		t.Fatal(err)
	}
	rules := map[string]bool{}
	for _, iss := range issues {
		rules[iss.Rule] = true
	}
	if !rules["feature-layout"] {
		t.Fatalf("expected feature-layout warning, got %+v", issues)
	}
	if !rules["fat-usecase"] {
		t.Fatalf("expected fat-usecase warning, got %+v", issues)
	}

	// Disabling both rules suppresses them cleanly.
	writeFile(t, filepath.Join(tmp, "welsip.json"), `{"module":"structapp","lint":{"disable":["feature-layout","fat-usecase","missing-test"]}}`)
	issues2, err := LintProject(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues2) != 0 {
		t.Fatalf("expected 0 issues when disabled, got %+v", issues2)
	}
}
