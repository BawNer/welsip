package lint

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/BawNer/welsip/pkg/compiler"
	"github.com/BawNer/welsip/pkg/ir"
)

const maxUseCaseLines = 150

// Issue represents a lint diagnostic found in a welsip project.
type Issue struct {
	File     string
	Line     int
	Severity string // "error" or "warning"
	Rule     string
	Message  string
}

func (i Issue) String() string {
	return fmt.Sprintf("%s:%d: [%s/%s] %s", i.File, i.Line, i.Severity, i.Rule, i.Message)
}

// Options configures extra lint checks such as OpenAPI route drift verification.
type Options struct {
	OpenAPI string
}

// LintProject analyzes a welsip project for architectural, routing, and style issues.
func LintProject(projectDir string) ([]Issue, error) {
	return LintProjectWithOptions(projectDir, Options{})
}

// LintProjectWithOptions analyzes a welsip project with optional overrides from CLI flags.
func LintProjectWithOptions(projectDir string, opts Options) ([]Issue, error) {
	proj, _, domainImps, ucImps, err := compiler.LoadProject(projectDir)
	if err != nil {
		return nil, err
	}

	disabled := map[string]bool{}
	for _, r := range proj.LintDisable {
		disabled[strings.TrimSpace(r)] = true
	}

	var issues []Issue

	// 1. Clean Architecture boundary check (always enforced)
	if archErr := compiler.CheckArchitecture(proj, domainImps, ucImps); archErr != nil {
		issues = append(issues, Issue{
			File:     "welsip.json",
			Line:     1,
			Severity: "error",
			Rule:     "clean-arch",
			Message:  archErr.Error(),
		})
	}

	// 2. Route uniqueness, path conventions, and component usage tracking
	seenRoutes := map[string]string{}
	seenRPCs := map[string]string{}
	usedComponents := map[string]bool{}
	trackUsedComponents := func(u ir.Feature) {
		for _, dep := range u.Injects {
			if strings.HasPrefix(dep.Type, "ports.") && strings.HasSuffix(dep.Type, "Component") {
				usedComponents[dep.Type] = true
			}
		}
	}
	for _, c := range proj.Components {
		trackUsedComponents(c)
	}
	for _, feat := range proj.Features {
		trackUsedComponents(feat)
	}

	usesTxAny := false

	lintUnitBody := func(unit ir.Feature, kind string) {
		if unit.UseCase != nil {
			unitHasTx := false
			txLine := unit.UseCase.StartLine
			for _, d := range unit.Decorators {
				if d.Name == "tx" {
					unitHasTx = true
					txLine = d.Line
					usesTxAny = true
					break
				}
			}
			if unitHasTx && !disabled["tx-concurrent-await"] &&
				(strings.Contains(unit.UseCase.Raw, "await.all(") || strings.Contains(unit.DesugaredUC, "welsiprt.NewGroup(")) {
				issues = append(issues, Issue{
					File:     unit.RelPath,
					Line:     txLine,
					Severity: "error",
					Rule:     "tx-concurrent-await",
					Message:  fmt.Sprintf("%s %s combines @tx with await.all/NewGroup; concurrent queries on a single SQL transaction connection fail or deadlock", kind, unit.Name),
				})
			}

			bodyWithoutInjects := stripInjectLines(unit.UseCase.Raw)
			if !disabled["unused-inject"] {
				for _, dep := range unit.Injects {
					re := regexp.MustCompile(`\b` + regexp.QuoteMeta(dep.VarName) + `\b`)
					if !re.MatchString(bodyWithoutInjects) {
						issues = append(issues, Issue{
							File:     unit.RelPath,
							Line:     dep.Line,
							Severity: "warning",
							Rule:     "unused-inject",
							Message:  fmt.Sprintf("injected dependency %q (%s) is never used in <usecase>", dep.VarName, dep.Type),
						})
					}
				}
			}
			if !disabled["missing-test"] && unit.TestBlock == nil {
				issues = append(issues, Issue{
					File:     unit.RelPath,
					Line:     unit.UseCase.StartLine,
					Severity: "warning",
					Rule:     "missing-test",
					Message:  fmt.Sprintf("%s %s has no <test> block", kind, unit.Name),
				})
			}
			if !disabled["fat-usecase"] {
				if n := countLogicLines(unit.UseCase.Raw); n > maxUseCaseLines {
					advice := "extract invariants into domain/*.wsp or reusable steps into components/<context>/<name>.wsp"
					if kind == "component" {
						advice = "extract pure invariants into domain/*.wsp or split into smaller components"
					}
					issues = append(issues, Issue{
						File:     unit.RelPath,
						Line:     unit.UseCase.StartLine,
						Severity: "warning",
						Rule:     "fat-usecase",
						Message:  fmt.Sprintf("%s %s has %d logic lines (recommended <= %d); %s", kind, unit.Name, n, maxUseCaseLines, advice),
					})
				}
			}
		}
	}

	for _, comp := range proj.Components {
		lintUnitBody(comp, "component")
		if !disabled["component-layout"] {
			sub := strings.TrimPrefix(comp.RelPath, "components/")
			if !strings.Contains(sub, "/") {
				issues = append(issues, Issue{
					File:     comp.RelPath,
					Line:     1,
					Severity: "warning",
					Rule:     "component-layout",
					Message:  fmt.Sprintf("component %q should live under a bounded-context directory (e.g. components/<context>/<action>.wsp)", comp.RelPath),
				})
			}
		}
		if !disabled["unused-component"] && !usedComponents["ports."+comp.Name+"Component"] {
			line := 1
			if comp.UseCase != nil {
				line = comp.UseCase.StartLine
			}
			issues = append(issues, Issue{
				File:     comp.RelPath,
				Line:     line,
				Severity: "warning",
				Rule:     "unused-component",
				Message:  fmt.Sprintf("component %s (ports.%sComponent) is never injected by any feature or component", comp.Name, comp.Name),
			})
		}
	}

	for _, feat := range proj.Features {
		if feat.Route != nil {
			key := feat.Route.Method + " " + feat.Route.Path
			if prev, exists := seenRoutes[key]; exists {
				issues = append(issues, Issue{
					File:     feat.RelPath,
					Line:     feat.Route.Line,
					Severity: "error",
					Rule:     "duplicate-route",
					Message:  fmt.Sprintf("duplicate route %s (already defined in %s)", key, prev),
				})
			} else {
				seenRoutes[key] = feat.RelPath
			}

			if !disabled["route-path"] && len(feat.Route.Path) > 1 && strings.HasSuffix(feat.Route.Path, "/") {
				issues = append(issues, Issue{
					File:     feat.RelPath,
					Line:     feat.Route.Line,
					Severity: "warning",
					Rule:     "route-path",
					Message:  fmt.Sprintf("route path %q should not have a trailing slash", feat.Route.Path),
				})
			}
			if !disabled["route-path"] && hasUppercaseOutsideBraces(feat.Route.Path) {
				issues = append(issues, Issue{
					File:     feat.RelPath,
					Line:     feat.Route.Line,
					Severity: "warning",
					Rule:     "route-path",
					Message:  fmt.Sprintf("route path %q should use lowercase outside {params}", feat.Route.Path),
				})
			}
		}

		if feat.RPC != nil {
			rpcKey := feat.RPC.Service + "." + feat.RPC.Method
			if prev, exists := seenRPCs[rpcKey]; exists {
				issues = append(issues, Issue{
					File:     feat.RelPath,
					Line:     feat.RPC.Line,
					Severity: "error",
					Rule:     "duplicate-rpc",
					Message:  fmt.Sprintf("duplicate RPC %s (already defined in %s)", rpcKey, prev),
				})
			} else {
				seenRPCs[rpcKey] = feat.RelPath
			}
		}

		// 3. @from("path.*") validation check
		if !disabled["path-param-validate"] && feat.Contract != nil {
			for _, fld := range feat.Contract.Input {
				if strings.HasPrefix(fld.From, "path.") && !hasRule(fld.Validate, "required") {
					issues = append(issues, Issue{
						File:     feat.RelPath,
						Line:     fld.Line,
						Severity: "warning",
						Rule:     "path-param-validate",
						Message:  fmt.Sprintf("path parameter %s should include @validate(\"required\")", fld.Name),
					})
				}
			}
		}

		// 4. Unused inject[...], missing <test>, and fat usecase
		lintUnitBody(feat, "usecase")

		// 5. Bounded-context feature directory layout
		if !disabled["feature-layout"] {
			sub := strings.TrimPrefix(feat.RelPath, "features/")
			if !strings.Contains(sub, "/") {
				issues = append(issues, Issue{
					File:     feat.RelPath,
					Line:     1,
					Severity: "warning",
					Rule:     "feature-layout",
					Message:  fmt.Sprintf("feature %q should live under a bounded-context directory (e.g. features/<context>/<action>.wsp)", feat.RelPath),
				})
			}
		}
	}

	if usesTxAny && !disabled["tx-noop-manager"] {
		hasTxProvider := false
		for _, p := range proj.Plugins {
			if p == "sqlstore" {
				hasTxProvider = true
				break
			}
		}
		if !hasTxProvider {
			for _, cp := range proj.CustomProviders {
				if cp.Port == "welsiprt.TxManager" {
					hasTxProvider = true
					break
				}
			}
		}
		if !hasTxProvider {
			issues = append(issues, Issue{
				File:     "welsip.json",
				Line:     1,
				Severity: "warning",
				Rule:     "tx-noop-manager",
				Message:  "@tx is used without sqlstore or a welsiprt.TxManager provider in welsip.json; pass di.WithTxManager(...) at runtime or @tx will run NoopTxManager",
			})
		}
	}

	specPath := strings.TrimSpace(opts.OpenAPI)
	if specPath == "" {
		specPath = strings.TrimSpace(proj.LintOpenAPI)
	}
	if specPath != "" && !disabled["openapi-drift"] {
		driftIssues, err := checkOpenAPIDrift(projectDir, proj, specPath, proj.LintOpenAPIIgnore)
		if err != nil {
			return nil, err
		}
		issues = append(issues, driftIssues...)
	}

	return issues, nil
}

func countLogicLines(src string) int {
	n := 0
	for _, raw := range strings.Split(src, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		n++
	}
	return n
}

func stripInjectLines(src string) string {
	var out []string
	for _, l := range strings.Split(src, "\n") {
		if strings.Contains(l, "inject[") {
			continue
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

func hasRule(rules []string, target string) bool {
	for _, r := range rules {
		if r == target {
			return true
		}
	}
	return false
}

func hasUppercaseOutsideBraces(path string) bool {
	inBrace := false
	for _, r := range path {
		if r == '{' {
			inBrace = true
			continue
		}
		if r == '}' {
			inBrace = false
			continue
		}
		if !inBrace && unicode.IsUpper(r) {
			return true
		}
	}
	return false
}
