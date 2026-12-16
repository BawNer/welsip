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
	writeFile(t, filepath.Join(tmp, "welsip.json"), `{"module":"lintapp","edition":"2026"}`)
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
	writeFile(t, filepath.Join(tmp, "welsip.json"), `{"module":"cleanapp","edition":"2026"}`)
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

func TestLintOpenAPIDrift(t *testing.T) {
	tmp := t.TempDir()
	writeFile(t, filepath.Join(tmp, "welsip.json"), `{
  "module": "oaapp",
  "lint": {
    "disable": ["missing-test"],
    "openapi": "openapi.yaml",
    "openapiIgnore": ["GET /healthz"]
  }
}`)
	writeFile(t, filepath.Join(tmp, "features/guilds/get.wsp"), `
<route method="GET" path="/api/v1/guilds/{guild_id}" />
<contract>
  input {
    GuildID string @from("path.guild_id") @validate("required")
  }
  output {}
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) { return Output{}, nil }
</usecase>
`)
	writeFile(t, filepath.Join(tmp, "features/guilds/undocumented.wsp"), `
<route method="POST" path="/api/v1/guilds/{id}/secret" />
<contract>
  input {
    ID string @from("path.id") @validate("required")
  }
  output {}
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) { return Output{}, nil }
</usecase>
`)
	writeFile(t, filepath.Join(tmp, "openapi.yaml"), `openapi: 3.1.0
info:
  title: Test
  version: 1.0.0
paths:
  /healthz:
    get:
      summary: Ignored health check
      responses:
        '200':
          description: ok
  '/api/v1/guilds/{id}': # matches {guild_id} after param normalization
    get:
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                type: object
                properties:
                  get:
                    type: string # nested key named 'get' inside schema must NOT be treated as HTTP method
  /api/v1/unmigrated:
    delete:
      responses:
        '204':
          description: deleted
`)

	issues, err := LintProject(tmp)
	if err != nil {
		t.Fatal(err)
	}

	var foundUndocErr, foundUnmigratedWarn bool
	for _, iss := range issues {
		if iss.Rule != "openapi-drift" {
			t.Fatalf("unexpected non-openapi issue: %+v", iss)
		}
		if iss.Severity == "error" && strings.Contains(iss.Message, "/api/v1/guilds/{id}/secret") {
			foundUndocErr = true
		}
		if iss.Severity == "warning" && strings.Contains(iss.Message, "/api/v1/unmigrated") {
			foundUnmigratedWarn = true
		}
		if strings.Contains(iss.Message, "/healthz") {
			t.Fatalf("ignored route /healthz should not trigger drift: %+v", iss)
		}
	}
	if !foundUndocErr || !foundUnmigratedWarn {
		t.Fatalf("expected undocumented error and unmigrated warning, got %+v", issues)
	}
	if len(issues) != 2 {
		t.Fatalf("expected exactly 2 openapi-drift issues, got %d: %+v", len(issues), issues)
	}

	// JSON OpenAPI via explicit Options.OpenAPI override
	writeFile(t, filepath.Join(tmp, "spec.json"), `{
  "paths": {
    "/api/v1/guilds/{guild_id}": {"get": {}},
    "/api/v1/guilds/{guild_id}/secret": {"post": {}}
  }
}`)
	issuesJSON, err := LintProjectWithOptions(tmp, Options{OpenAPI: "spec.json"})
	if err != nil {
		t.Fatal(err)
	}
	if len(issuesJSON) != 0 {
		t.Fatalf("expected 0 drift issues against matching JSON spec, got %+v", issuesJSON)
	}
}

func TestLintComponentsRules(t *testing.T) {
	tmp := t.TempDir()
	writeFile(t, filepath.Join(tmp, "welsip.json"), `{"module":"lintcomp"}`)

	// Root-level unused component without <test> and >150 logic lines + unused inject
	var longLines strings.Builder
	longLines.WriteString("  unusedDep := inject[welsiprt.EventBus]()\n")
	longLines.WriteString("  func Execute(ctx context.Context, in Input) (Output, error) {\n")
	for i := 0; i < 155; i++ {
		longLines.WriteString(fmt.Sprintf("    _ = %d\n", i))
	}
	longLines.WriteString("    return Output{}, nil\n  }\n")

	writeFile(t, filepath.Join(tmp, "components/loose.wsp"), "<contract>\n  input {}\n  output {}\n</contract>\n<usecase>\n"+longLines.String()+"</usecase>\n")

	issues, err := LintProject(tmp)
	if err != nil {
		t.Fatalf("LintProject failed: %v", err)
	}

	rules := map[string]bool{}
	for _, iss := range issues {
		rules[iss.Rule] = true
	}
	for _, want := range []string{"component-layout", "unused-component", "missing-test", "unused-inject", "fat-usecase"} {
		if !rules[want] {
			t.Fatalf("expected rule %q in component lint issues, got %+v", want, issues)
		}
	}

	// Suppress unused-component via welsip.json and check properly nested + used component produces 0 issues.
	tmp2 := t.TempDir()
	writeFile(t, filepath.Join(tmp2, "welsip.json"), `{"module":"lintcomp2","lint":{"disable":["unused-component"]}}`)
	writeFile(t, filepath.Join(tmp2, "components/orders/step.wsp"), `
<contract>
  input {}
  output {}
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) { return Output{}, nil }
</usecase>
<test>
  func TestStep(t *testing.T) {}
</test>
`)
	issues2, err := LintProject(tmp2)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues2) != 0 {
		t.Fatalf("expected 0 issues when unused-component is disabled, got %+v", issues2)
	}
}

func TestLintTxRules(t *testing.T) {
	tmp := t.TempDir()
	writeFile(t, filepath.Join(tmp, "welsip.json"), `{"module":"txlint","edition":"2026","lint":{"disable":["missing-test"]}}`)
	writeFile(t, filepath.Join(tmp, "features/orders/create.wsp"), `
<route method="POST" path="/orders" />
<contract>
  input {}
  output {}
</contract>
<usecase>
  func work(ctx context.Context) (int, error) { return 1, nil }

  @tx
  async func Execute(in Input) (Output, error) {
    _, _ = await.all(work(ctx), work(ctx))?
    return Output{}, nil
  }
</usecase>
`)
	issues, err := LintProject(tmp)
	if err != nil {
		t.Fatal(err)
	}
	rules := map[string]bool{}
	for _, iss := range issues {
		rules[iss.Rule] = true
	}
	if !rules["tx-concurrent-await"] {
		t.Fatalf("expected tx-concurrent-await error, got %+v", issues)
	}
	if !rules["tx-noop-manager"] {
		t.Fatalf("expected tx-noop-manager warning, got %+v", issues)
	}
}
