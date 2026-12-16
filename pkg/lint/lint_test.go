package lint

import (
	"os"
	"path/filepath"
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
	writeFile(t, filepath.Join(tmp, "gwan.json"), `{"module":"lintapp"}`)
	writeFile(t, filepath.Join(tmp, "domain/item.gwan"), `
<entity name="Item">
  ID string
</entity>
`)
	writeFile(t, filepath.Join(tmp, "features/items/a.gwan"), `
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
	writeFile(t, filepath.Join(tmp, "features/items/b.gwan"), `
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
	writeFile(t, filepath.Join(tmp, "gwan.json"), `{"module":"cleanapp"}`)
	writeFile(t, filepath.Join(tmp, "features/ping/get.gwan"), `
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
	writeFile(t, filepath.Join(tmp, "gwan.json"), `{"module":"lintdisable","lint":{"disable":["missing-test","path-param-validate"]}}`)
	writeFile(t, filepath.Join(tmp, "features/ping/get.gwan"), `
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
