package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/BawNer/welsip/pkg/compiler"
	"github.com/BawNer/welsip/pkg/dev"
	"github.com/BawNer/welsip/pkg/fmtwsp"
	"github.com/BawNer/welsip/pkg/ir"
	"github.com/BawNer/welsip/pkg/lint"
	"github.com/BawNer/welsip/runtime/welsiprt"
)

const version = "1.10.0"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	sub := os.Args[1]
	args := os.Args[2:]

	var err error
	switch sub {
	case "init":
		err = runInit(args)
	case "new":
		err = runNew(args)
	case "build":
		err = runBuild(args)
	case "test":
		err = runTest(args)
	case "dev":
		err = runDev(args)
	case "fmt":
		err = runFmt(args)
	case "lint":
		err = runLint(args)
	case "doctor":
		err = runDoctor(args)
	case "graph":
		err = runGraph(args)
	case "migrate":
		err = runMigrate(args)
	case "eject":
		err = runEject(args)
	case "completion":
		err = runCompletion(args)
	case "version", "-v", "--version":
		fmt.Printf("welsip %s (welsipc Clean Architecture SFC compiler)\n", version)
		return
	case "-h", "--help", "help":
		printUsage()
		return
	default:
		printUsage()
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "welsip %s error: %v\n", sub, err)
		os.Exit(1)
	}
}

func runBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	dir := fs.String("dir", ".", "project root directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	abs, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	res, err := compiler.Compile(abs)
	if err != nil {
		return err
	}
	fmt.Printf("welsipc compiled %s (%d written, %d unchanged, %d removed)\n",
		res.Project.ModulePath, res.Stats.Written, res.Stats.Unchanged, res.Stats.Removed)
	return nil
}

func runDev(args []string) error {
	fs := flag.NewFlagSet("dev", flag.ContinueOnError)
	dir := fs.String("dir", ".", "project root directory")
	addr := fs.String("addr", "", "override dev proxy listen address (e.g. :8080)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	abs, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return dev.Run(ctx, dev.Options{
		ProjectDir: abs,
		Addr:       *addr,
	})
}

func runFmt(args []string) error {
	fs := flag.NewFlagSet("fmt", flag.ContinueOnError)
	dir := fs.String("dir", ".", "project root directory")
	check := fs.Bool("check", false, "exit non-zero if any .wsp file is unformatted")
	if err := fs.Parse(args); err != nil {
		return err
	}
	abs, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	res, err := fmtwsp.FormatDir(abs, *check)
	if err != nil {
		return err
	}
	if *check {
		if len(res.Unformatted) > 0 {
			for _, f := range res.Unformatted {
				fmt.Fprintf(os.Stderr, "unformatted: %s\n", f)
			}
			return fmt.Errorf("%d of %d .wsp file(s) need formatting", len(res.Unformatted), res.Checked)
		}
		fmt.Printf("welsip fmt --check: %d file(s) formatted cleanly\n", res.Checked)
		return nil
	}
	fmt.Printf("welsip fmt: checked %d file(s), updated %d\n", res.Checked, res.Changed)
	return nil
}

func runLint(args []string) error {
	fs := flag.NewFlagSet("lint", flag.ContinueOnError)
	dir := fs.String("dir", ".", "project root directory")
	strict := fs.Bool("strict", false, "treat warnings as errors")
	openapiSpec := fs.String("openapi", "", "path to openapi.yaml/json to verify routes against")
	if err := fs.Parse(args); err != nil {
		return err
	}
	abs, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	issues, err := lint.LintProjectWithOptions(abs, lint.Options{OpenAPI: *openapiSpec})
	if err != nil {
		return err
	}
	var errCount, warnCount int
	for _, iss := range issues {
		fmt.Println(iss.String())
		if iss.Severity == "error" {
			errCount++
		} else {
			warnCount++
		}
	}
	if errCount > 0 || (*strict && warnCount > 0) {
		return fmt.Errorf("lint failed: %d error(s), %d warning(s)", errCount, warnCount)
	}
	fmt.Printf("welsip lint: 0 errors, %d warning(s)\n", warnCount)
	return nil
}

func runDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	dir := fs.String("dir", ".", "project root directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	abs, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}

	fmt.Printf("welsip doctor (%s)\n", version)
	hasFail := false

	if out, err := exec.Command("go", "version").CombinedOutput(); err == nil {
		fmt.Printf("  ✓ Go toolchain: %s\n", strings.TrimSpace(string(out)))
	} else {
		fmt.Printf("  ✗ Go toolchain not found: %v\n", err)
		hasFail = true
	}

	if p, err := exec.LookPath("welsip-ls"); err == nil {
		fmt.Printf("  ✓ welsip-ls: %s\n", p)
	} else {
		fmt.Println("  ! welsip-ls: not on PATH (install: go install github.com/BawNer/welsip/cmd/welsip-ls@latest)")
	}
	if p, err := exec.LookPath("gopls"); err == nil {
		fmt.Printf("  ✓ gopls: %s\n", p)
	} else {
		fmt.Println("  ! gopls: not on PATH (optional for welsip-ls Go hover bridge)")
	}

	if _, err := os.Stat(filepath.Join(abs, "go.mod")); err == nil {
		fmt.Println("  ✓ go.mod: present")
	} else {
		fmt.Println("  ✗ go.mod: missing in project root")
		hasFail = true
	}

	cfg, cfgErr := compiler.LoadConfig(abs)
	if cfgErr != nil {
		fmt.Printf("  ✗ welsip.json: %v\n", cfgErr)
		hasFail = true
	} else {
		fmt.Printf("  ✓ welsip.json: module=%s edition=%s plugins=%v\n", cfg.Module, cfg.Edition, cfg.Plugins)
	}

	if cfgErr == nil {
		issues, lintErr := lint.LintProject(abs)
		if lintErr != nil {
			fmt.Printf("  ✗ project parse: %v\n", lintErr)
			hasFail = true
		} else {
			var errCount, warnCount int
			for _, iss := range issues {
				if iss.Severity == "error" {
					errCount++
				} else {
					warnCount++
				}
			}
			if errCount > 0 {
				fmt.Printf("  ✗ lint: %d error(s), %d warning(s) (run `welsip lint`)\n", errCount, warnCount)
				hasFail = true
			} else {
				fmt.Printf("  ✓ architecture & lint: 0 errors, %d warning(s)\n", warnCount)
			}
		}
	}

	if hasFail {
		return fmt.Errorf("doctor found blocking issues")
	}
	return nil
}

func runGraph(args []string) error {
	fs := flag.NewFlagSet("graph", flag.ContinueOnError)
	dir := fs.String("dir", ".", "project root directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	abs, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	proj, _, domainImps, ucImps, err := compiler.LoadProject(abs)
	if err != nil {
		return err
	}
	if err := compiler.CheckArchitecture(proj, domainImps, ucImps); err != nil {
		return err
	}

	fmt.Printf("Project: %s (outDir=%s, plugins=%v)\n", proj.ModulePath, proj.OutDir, proj.Plugins)
	fmt.Println("Clean Architecture Layers:")
	fmt.Println("  [Domain]")
	for _, df := range proj.Domain {
		for _, ent := range df.Entities {
			fmt.Printf("    - entity %s (%d fields) [%s]\n", ent.Name, len(ent.Fields), df.RelPath)
		}
		for _, de := range df.Errors {
			fmt.Printf("    - error %s (@http %d) [%s]\n", de.Name, de.HTTPStatus, df.RelPath)
		}
	}
	fmt.Println("  [Ports & Adapters]")
	for _, unit := range append(append([]ir.Feature(nil), proj.Components...), proj.Features...) {
		for _, st := range unit.Stores {
			fmt.Printf("    - port %s -> memstore (%s, key=%s) [%s]\n", st.Port, st.Entity, st.Key, unit.RelPath)
		}
	}
	if len(proj.Components) > 0 {
		fmt.Println("  [Components]")
		for _, comp := range proj.Components {
			fmt.Printf("    - %s (%s)\n", comp.Name, comp.RelPath)
			for _, dep := range comp.Injects {
				fmt.Printf("        inject %s: %s\n", dep.VarName, dep.Type)
			}
			for _, dec := range comp.Decorators {
				fmt.Printf("        decorator @%s(%s)\n", dec.Name, dec.Arg)
			}
		}
	}
	fmt.Println("  [Features / UseCases / Routes]")
	for _, feat := range proj.Features {
		routeDesc := "no route"
		if feat.Route != nil {
			routeDesc = fmt.Sprintf("%s %s -> %d", feat.Route.Method, feat.Route.Path, feat.Route.Status)
		}
		fmt.Printf("    - %s (%s)\n", feat.Name, routeDesc)
		for _, dep := range feat.Injects {
			fmt.Printf("        inject %s: %s\n", dep.VarName, dep.Type)
		}
		for _, dec := range feat.Decorators {
			fmt.Printf("        decorator @%s(%s)\n", dec.Name, dec.Arg)
		}
	}
	return nil
}

func runEject(args []string) error {
	fs := flag.NewFlagSet("eject", flag.ContinueOnError)
	dir := fs.String("dir", ".", "project root directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	abs, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	res, err := compiler.Compile(abs)
	if err != nil {
		return err
	}
	cmd := exec.Command("go", "build", "./"+filepath.ToSlash(filepath.Join(res.Project.OutDir, "cmd/server")))
	cmd.Dir = abs
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("generated Go verification failed: %w\n%s", err, string(out))
	}
	fmt.Printf("Eject verification passed for %s!\n", res.Project.ModulePath)
	fmt.Printf("All standalone Go Clean Architecture sources are in %s/\n", filepath.Join(abs, res.Project.OutDir))
	fmt.Println("You may now remove .wsp files and welsip.json and continue developing purely in Go.")
	return nil
}

func runTest(args []string) error {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	dir := fs.String("dir", ".", "project root directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	abs, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	res, err := compiler.Compile(abs)
	if err != nil {
		return err
	}
	target := "./" + filepath.ToSlash(res.Project.OutDir) + "/..."
	cmd := exec.Command("go", "test", "-v", target)
	cmd.Dir = abs
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func runMigrate(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: welsip migrate <create|status> [flags]")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "create":
		fs := flag.NewFlagSet("migrate create", flag.ContinueOnError)
		dir := fs.String("dir", ".", "project root directory")
		name, err := parseFlagsAndArg(fs, rest)
		if err != nil {
			return err
		}
		if name == "" {
			return fmt.Errorf("usage: welsip migrate create <name> [--dir .]")
		}
		abs, err := filepath.Abs(*dir)
		if err != nil {
			return err
		}
		migDir := filepath.Join(abs, "migrations")
		if err := os.MkdirAll(migDir, 0o755); err != nil {
			return err
		}
		ts := time.Now().UTC().Format("20060102150405")
		safe := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(name)), " ", "_")
		fileName := fmt.Sprintf("%s_%s.sql", ts, safe)
		outPath := filepath.Join(migDir, fileName)
		tpl := fmt.Sprintf("-- Migration: %s\n-- Created at: %s\n\n", safe, time.Now().UTC().Format(time.RFC3339))
		if err := os.WriteFile(outPath, []byte(tpl), 0o644); err != nil {
			return err
		}
		fmt.Printf("Created migration %s\n", outPath)
		return nil

	case "status":
		fs := flag.NewFlagSet("migrate status", flag.ContinueOnError)
		dir := fs.String("dir", ".", "project root directory")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		abs, err := filepath.Abs(*dir)
		if err != nil {
			return err
		}
		migDir := filepath.Join(abs, "migrations")
		migs, err := welsiprt.LoadMigrationsFromDir(migDir)
		if err != nil {
			return err
		}
		if len(migs) == 0 {
			fmt.Printf("No migrations found in %s\n", migDir)
			return nil
		}
		fmt.Printf("Migrations in %s (%d):\n", migDir, len(migs))
		for _, m := range migs {
			fmt.Printf("  - %s (%s)\n", m.Version, m.Name)
		}
		return nil

	default:
		return fmt.Errorf("unknown migrate subcommand %q (expected create or status)", sub)
	}
}

func printUsage() {
	fmt.Println(`welsip - Vue-inspired Clean Architecture Go framework

Usage:
  welsip <command> [flags]

Commands:
  init        Scaffold a new welsip project (welsip init <name> [--yes])
  new         Scaffold feature, component, domain, worker, or sql (welsip new <kind> <name>)
  build       Compile .wsp SFC files into Clean Architecture Go code
  test        Compile .wsp SFC files (including <test> & mocks) and run go test
  dev         Start incremental compiler + zero-downtime hot-reload proxy + DevTools UI
  fmt         Format .wsp SFC files (use --check in CI)
  lint        Check Clean Architecture rules, duplicate routes, and style
  doctor      Inspect Go toolchain, LSP, config, and project health
  graph       Display Clean Architecture dependency graph & routes
  migrate     Manage SQL migrations (create, status)
  eject       Compile and verify standalone Go sources for ejecting from welsip
  completion  Generate shell completion scripts (zsh, bash, fish)
  version     Print welsip version`)
}
