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

	"github.com/BawNer/gwan/pkg/compiler"
	"github.com/BawNer/gwan/pkg/dev"
	"github.com/BawNer/gwan/runtime/gwanrt"
)

const version = "0.6.0"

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
	case "graph":
		err = runGraph(args)
	case "migrate":
		err = runMigrate(args)
	case "eject":
		err = runEject(args)
	case "version", "-v", "--version":
		fmt.Printf("gwan %s (gwanc Clean Architecture SFC compiler)\n", version)
		return
	case "-h", "--help", "help":
		printUsage()
		return
	default:
		printUsage()
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "gwan %s error: %v\n", sub, err)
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
	fmt.Printf("gwanc compiled %s (%d written, %d unchanged, %d removed)\n",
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
	for _, feat := range proj.Features {
		for _, st := range feat.Stores {
			fmt.Printf("    - port %s -> memstore (%s, key=%s) [%s]\n", st.Port, st.Entity, st.Key, feat.RelPath)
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
	fmt.Println("You may now remove .gwan files and gwan.json and continue developing purely in Go.")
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
		return fmt.Errorf("usage: gwan migrate <create|status> [flags]")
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
			return fmt.Errorf("usage: gwan migrate create <name> [--dir .]")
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
		migs, err := gwanrt.LoadMigrationsFromDir(migDir)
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
	fmt.Println(`gwan - Vue-inspired Clean Architecture Go framework

Usage:
  gwan <command> [flags]

Commands:
  init     Scaffold a new gwan project (gwan init <name> [--dir .])
  new      Scaffold a new feature (gwan new feature <module/name> [--dir .] [--method POST] [--path /api/v1/...])
  build    Compile .gwan SFC files into Clean Architecture Go code
  test     Compile .gwan SFC files (including <test> & mocks) and run go test
  dev      Start incremental compiler + zero-downtime hot-reload proxy + DevTools UI
  graph    Display Clean Architecture dependency graph & routes
  migrate  Manage SQL migrations (create, status)
  eject    Compile and verify standalone Go sources for ejecting from gwan
  version  Print gwan version`)
}

func runInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	dir := fs.String("dir", ".", "parent directory to create project in")
	name, err := parseFlagsAndArg(fs, args)
	if err != nil {
		return err
	}
	if name == "" {
		return fmt.Errorf("usage: gwan init <project-name> [--dir .]")
	}
	cleanName := filepath.Base(filepath.Clean(name))
	targetDir := filepath.Join(*dir, cleanName)
	absTarget, err := filepath.Abs(targetDir)
	if err != nil {
		return err
	}

	files := map[string]string{
		"go.mod": fmt.Sprintf("module %s\n\ngo 1.24\n\nrequire github.com/BawNer/gwan v0.0.0\n\n// replace github.com/BawNer/gwan => /path/to/gwan\n", cleanName),
		"gwan.json": fmt.Sprintf(`{
  "module": %q,
  "addr": ":8080",
  "plugins": ["httpstd", "memstore", "openapi"]
}
`, cleanName),
		"domain/item.gwan": `<entity name="Item">
  ID        string
  Title     string
  CreatedAt time.Time
</entity>

<errors>
  ErrItemNotFound = "item not found" @http(404)
</errors>

<domain>
  import "sync/atomic"

  var itemSeq atomic.Int64

  func NewItem(title string) *Item {
    seq := itemSeq.Add(1)
    return &Item{
      ID:        fmt.Sprintf("item-%d-%d", time.Now().UnixNano(), seq),
      Title:     title,
      CreatedAt: time.Now().UTC(),
    }
  }
</domain>
`,
		"features/items/create.gwan": `<route method="POST" path="/api/v1/items" status="201" />

<store port="ItemsRepo" entity="domain.Item" key="ID" />

<contract>
  input {
    Title string @validate("required")
  }
  output {
    Item *domain.Item
  }
</contract>

<usecase>
  items := inject[ports.ItemsRepo]()

  @tx
  @trace("items.create")
  async func Execute(in Input) (Output, error) {
    item := domain.NewItem(in.Title)
    items.Save(ctx, item)?
    return Output{Item: item}, nil
  }
</usecase>
`,
		"features/items/list.gwan": `<route method="GET" path="/api/v1/items" status="200" />

<contract>
  input {}
  output {
    Items []*domain.Item
    Count int
  }
</contract>

<usecase>
  items := inject[ports.ItemsRepo]()

  @trace("items.list")
  async func Execute(in Input) (Output, error) {
    all := items.List(ctx)?
    return Output{
      Items: all,
      Count: len(all),
    }, nil
  }
</usecase>
`,
	}

	for rel, content := range files {
		p := filepath.Join(absTarget, filepath.FromSlash(rel))
		if _, err := os.Stat(p); err == nil {
			return fmt.Errorf("%s already exists", p)
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			return err
		}
	}

	fmt.Printf("Scaffolded gwan project %q in %s\n", cleanName, absTarget)
	fmt.Println("Next steps:")
	fmt.Printf("  cd %s\n  gwan dev\n", targetDir)
	return nil
}

func runNew(args []string) error {
	if len(args) == 0 || args[0] != "feature" {
		return fmt.Errorf("usage: gwan new feature <module/name> [--dir .] [--method POST] [--path /api/v1/...]")
	}
	fs := flag.NewFlagSet("new feature", flag.ContinueOnError)
	dir := fs.String("dir", ".", "project root directory")
	method := fs.String("method", "POST", "HTTP method")
	routePath := fs.String("path", "", "HTTP route path (defaults to /api/v1/<module>/<name>)")
	target, err := parseFlagsAndArg(fs, args[1:])
	if err != nil {
		return err
	}
	if target == "" {
		return fmt.Errorf("usage: gwan new feature <module/name> [--dir .] [--method POST] [--path /api/v1/...]")
	}

	cleanTarget := strings.TrimSuffix(filepath.ToSlash(filepath.Clean(target)), ".gwan")
	if strings.HasPrefix(cleanTarget, "/") || strings.HasPrefix(cleanTarget, "..") {
		return fmt.Errorf("invalid feature path %q", target)
	}
	absDir, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	outPath := filepath.Join(absDir, "features", filepath.FromSlash(cleanTarget+".gwan"))
	if _, err := os.Stat(outPath); err == nil {
		return fmt.Errorf("feature file %s already exists", outPath)
	}

	m := strings.ToUpper(strings.TrimSpace(*method))
	p := strings.TrimSpace(*routePath)
	if p == "" {
		p = "/api/v1/" + cleanTarget
	}
	status := 200
	if m == "POST" {
		status = 201
	}

	content := fmt.Sprintf(`<route method=%q path=%q status="%d" />

<contract>
  input {
    Name string @validate("required")
  }
  output {
    OK bool
  }
</contract>

<usecase>
  @trace("%s")
  async func Execute(in Input) (Output, error) {
    _ = in
    return Output{OK: true}, nil
  }
</usecase>
`, m, p, status, strings.ReplaceAll(cleanTarget, "/", "."))

	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(outPath, []byte(content), 0o644); err != nil {
		return err
	}
	fmt.Printf("Created feature %s\n", outPath)
	return nil
}

// parseFlagsAndArg allows flags either before or after a single positional argument.
func parseFlagsAndArg(fs *flag.FlagSet, args []string) (string, error) {
	var flagArgs []string
	var posArgs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			flagArgs = append(flagArgs, a)
			if !strings.Contains(a, "=") && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				flagArgs = append(flagArgs, args[i+1])
				i++
			}
		} else {
			posArgs = append(posArgs, a)
		}
	}
	if err := fs.Parse(flagArgs); err != nil {
		return "", err
	}
	if len(posArgs) > 0 {
		return posArgs[0], nil
	}
	return "", nil
}
