package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BawNer/welsip/pkg/ir"
)

func runInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	dir := fs.String("dir", ".", "parent directory to create project in")
	pluginsFlag := fs.String("plugins", "httpstd,memstore,openapi,metrics", "comma-separated plugins")
	editionFlag := fs.String("edition", "pure-go", "syntax edition (pure-go or 2026)")
	yes := fs.Bool("yes", false, "skip interactive prompts")

	name, err := parseFlagsAndArg(fs, args)
	if err != nil {
		return err
	}

	if !*yes && isInteractiveTTY() {
		reader := bufio.NewReader(os.Stdin)
		if name == "" {
			fmt.Print("Project name: ")
			line, _ := reader.ReadString('\n')
			name = strings.TrimSpace(line)
		}
		fmt.Printf("Edition [%s]: ", *editionFlag)
		if line, _ := reader.ReadString('\n'); strings.TrimSpace(line) != "" {
			*editionFlag = strings.TrimSpace(line)
		}
		fmt.Printf("Plugins [%s]: ", *pluginsFlag)
		if line, _ := reader.ReadString('\n'); strings.TrimSpace(line) != "" {
			*pluginsFlag = strings.TrimSpace(line)
		}
	}

	if name == "" {
		return fmt.Errorf("usage: welsip init <project-name> [--dir .] [--plugins httpstd,memstore,openapi,metrics] [--edition pure-go] [--yes]")
	}
	cleanName := filepath.Base(filepath.Clean(name))
	targetDir := filepath.Join(*dir, cleanName)
	absTarget, err := filepath.Abs(targetDir)
	if err != nil {
		return err
	}

	var pluginsQuoted []string
	for _, p := range strings.Split(*pluginsFlag, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			pluginsQuoted = append(pluginsQuoted, fmt.Sprintf("%q", p))
		}
	}
	if len(pluginsQuoted) == 0 {
		pluginsQuoted = []string{`"httpstd"`, `"memstore"`, `"openapi"`}
	}

	files := map[string]string{
		"go.mod": fmt.Sprintf("module %s\n\ngo 1.24\n\nrequire github.com/BawNer/welsip v%s\n\n// replace github.com/BawNer/welsip => /path/to/welsip\n", cleanName, version),
		"welsip.json": fmt.Sprintf(`{
  "module": %q,
  "addr": ":8080",
  "edition": %q,
  "plugins": [%s]
}
`, cleanName, *editionFlag, strings.Join(pluginsQuoted, ", ")),
		"domain/item.wsp": `<entity name="Item">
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
		"features/items/create.wsp": `<route method="POST" path="/api/v1/items" status="201" />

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

  @trace("items.create")
  func Execute(ctx context.Context, in Input) (Output, error) {
    item := domain.NewItem(in.Title)
    if err := items.Save(ctx, item); err != nil {
      return Output{}, err
    }
    return Output{Item: item}, nil
  }
</usecase>

<test>
  func TestCreateItem(t *testing.T) {
    repo := &mocks.MockItemsRepo{}
    uc := New(repo)
    out, err := uc.Execute(context.Background(), Input{Title: "hello"})
    if err != nil || out.Item == nil || repo.SaveCalls != 1 {
      t.Fatalf("unexpected out=%+v calls=%d err=%v", out, repo.SaveCalls, err)
    }
  }
</test>
`,
		"features/items/list.wsp": `<route method="GET" path="/api/v1/items" status="200" />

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
  func Execute(ctx context.Context, in Input) (Output, error) {
    all, err := items.List(ctx)
    if err != nil {
      return Output{}, err
    }
    return Output{
      Items: all,
      Count: len(all),
    }, nil
  }
</usecase>

<test>
  func TestListItems(t *testing.T) {
    repo := &mocks.MockItemsRepo{
      ListFunc: func(ctx context.Context) ([]*domain.Item, error) {
        return []*domain.Item{{ID: "1", Title: "a"}}, nil
      },
    }
    uc := New(repo)
    out, err := uc.Execute(context.Background(), Input{})
    if err != nil || out.Count != 1 {
      t.Fatalf("unexpected out=%+v err=%v", out, err)
    }
  }
</test>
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

	fmt.Printf("Scaffolded welsip project %q in %s\n", cleanName, absTarget)
	fmt.Println("Next steps:")
	fmt.Printf("  cd %s\n  welsip dev\n", targetDir)
	return nil
}

func runNew(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: welsip new <feature|component|domain|worker|sql> <name> [flags]")
	}
	kind := args[0]
	rest := args[1:]

	switch kind {
	case "feature":
		return runNewFeature(rest)
	case "component":
		return runNewComponent(rest)
	case "domain":
		return runNewDomain(rest)
	case "worker":
		return runNewWorker(rest)
	case "sql":
		return runNewSQL(rest)
	default:
		return fmt.Errorf("unknown scaffold kind %q (expected feature, component, domain, worker, or sql)", kind)
	}
}

func runNewComponent(args []string) error {
	fs := flag.NewFlagSet("new component", flag.ContinueOnError)
	dir := fs.String("dir", ".", "project root directory")
	target, err := parseFlagsAndArg(fs, args)
	if err != nil {
		return err
	}
	if target == "" {
		return fmt.Errorf("usage: welsip new component <context/name> [--dir .]")
	}

	cleanTarget, outPath, err := resolveSubdirOutPath(*dir, "components", target)
	if err != nil {
		return err
	}

	compPascal := ir.ToPascalCase(cleanTarget)
	content := fmt.Sprintf(`<contract>
  input {
    ID string @validate("required")
  }

  output {
    OK bool
  }
</contract>

<usecase>
  @trace("%s")
  func Execute(ctx context.Context, in Input) (Output, error) {
    _ = in
    return Output{OK: true}, nil
  }
</usecase>

<test>
  func Test%s(t *testing.T) {
    comp := New()
    out, err := comp.Execute(context.Background(), Input{ID: "demo"})
    if err != nil || !out.OK {
      t.Fatalf("unexpected out=%%+v err=%%v", out, err)
    }
  }
</test>
`, strings.ReplaceAll(cleanTarget, "/", "."), compPascal)

	if err := writeNewFile(outPath, content, "component"); err != nil {
		return err
	}
	fmt.Printf("Inject it from features or other components with:\n  dep := inject[ports.%sComponent]()\n", compPascal)
	return nil
}

func runNewFeature(args []string) error {
	fs := flag.NewFlagSet("new feature", flag.ContinueOnError)
	dir := fs.String("dir", ".", "project root directory")
	method := fs.String("method", "POST", "HTTP method")
	routePath := fs.String("path", "", "HTTP route path (defaults to /api/v1/<module>/<name>)")
	target, err := parseFlagsAndArg(fs, args)
	if err != nil {
		return err
	}
	if target == "" {
		return fmt.Errorf("usage: welsip new feature <module/name> [--dir .] [--method POST] [--path /api/v1/...]")
	}

	cleanTarget, outPath, err := resolveFeatureOutPath(*dir, target)
	if err != nil {
		return err
	}

	m := strings.ToUpper(strings.TrimSpace(*method))
	p := strings.TrimSpace(*routePath)
	if p == "" {
		p = "/api/v1/" + strings.ToLower(cleanTarget)
	}
	status := 200
	if m == "POST" {
		status = 201
	}

	testName := ir.ToPascalCase(cleanTarget)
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
  func Execute(ctx context.Context, in Input) (Output, error) {
    _ = in
    return Output{OK: true}, nil
  }
</usecase>

<test>
  func Test%s(t *testing.T) {
    uc := New()
    out, err := uc.Execute(context.Background(), Input{Name: "demo"})
    if err != nil || !out.OK {
      t.Fatalf("unexpected out=%%+v err=%%v", out, err)
    }
  }
</test>
`, m, p, status, strings.ReplaceAll(cleanTarget, "/", "."), testName)

	return writeNewFile(outPath, content, "feature")
}

func runNewDomain(args []string) error {
	fs := flag.NewFlagSet("new domain", flag.ContinueOnError)
	dir := fs.String("dir", ".", "project root directory")
	target, err := parseFlagsAndArg(fs, args)
	if err != nil {
		return err
	}
	if target == "" {
		return fmt.Errorf("usage: welsip new domain <name> [--dir .]")
	}
	clean := strings.TrimSuffix(filepath.Base(filepath.Clean(target)), ".wsp")
	pascal := ir.ToPascalCase(clean)
	absDir, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	outPath := filepath.Join(absDir, "domain", ir.ToSnakeCase(clean)+".wsp")

	content := fmt.Sprintf(`<entity name=%q>
  ID        string
  CreatedAt time.Time
</entity>

<errors>
  Err%sNotFound = "%s not found" @http(404)
</errors>

<domain>
  func New%s(id string) *%s {
    return &%s{
      ID:        id,
      CreatedAt: time.Now().UTC(),
    }
  }
</domain>
`, pascal, pascal, strings.ToLower(pascal), pascal, pascal, pascal)

	return writeNewFile(outPath, content, "domain")
}

func runNewWorker(args []string) error {
	fs := flag.NewFlagSet("new worker", flag.ContinueOnError)
	dir := fs.String("dir", ".", "project root directory")
	every := fs.String("every", "1m", "cron interval (used when --topic is empty)")
	topic := fs.String("topic", "", "EventBus topic (creates <subscribe> instead of <cron>)")
	target, err := parseFlagsAndArg(fs, args)
	if err != nil {
		return err
	}
	if target == "" {
		return fmt.Errorf("usage: welsip new worker <module/name> [--dir .] [--every 1m] [--topic event.name]")
	}
	cleanTarget, outPath, err := resolveFeatureOutPath(*dir, target)
	if err != nil {
		return err
	}
	header := fmt.Sprintf(`<cron every=%q />`, *every)
	if strings.TrimSpace(*topic) != "" {
		header = fmt.Sprintf(`<subscribe topic=%q />`, strings.TrimSpace(*topic))
	}
	testName := ir.ToPascalCase(cleanTarget)

	content := fmt.Sprintf(`%s

<contract>
  input {}

  output {}
</contract>

<usecase>
  @trace("%s")
  func Execute(ctx context.Context, in Input) (Output, error) {
    _ = in
    return Output{}, nil
  }
</usecase>

<test>
  func Test%s(t *testing.T) {
    uc := New()
    if _, err := uc.Execute(context.Background(), Input{}); err != nil {
      t.Fatalf("worker failed: %%v", err)
    }
  }
</test>
`, header, strings.ReplaceAll(cleanTarget, "/", "."), testName)

	return writeNewFile(outPath, content, "worker")
}

func runNewSQL(args []string) error {
	fs := flag.NewFlagSet("new sql", flag.ContinueOnError)
	dir := fs.String("dir", ".", "project root directory")
	entity := fs.String("entity", "domain.Item", "target domain entity type")
	target, err := parseFlagsAndArg(fs, args)
	if err != nil {
		return err
	}
	if target == "" {
		return fmt.Errorf("usage: welsip new sql <PortName> [--dir .] [--entity domain.Item]")
	}
	portPascal := ir.ToPascalCase(strings.TrimSuffix(filepath.Base(target), ".wsp"))
	fileRel := "sql/" + ir.ToSnakeCase(portPascal)
	_, outPath, err := resolveFeatureOutPath(*dir, fileRel)
	if err != nil {
		return err
	}
	ent := strings.TrimSpace(*entity)
	if !strings.Contains(ent, ".") {
		ent = "domain." + ent
	}
	table := ir.ToSnakeCase(strings.TrimPrefix(ent, "domain.")) + "s"

	content := fmt.Sprintf(`<sql port=%q>
  -- name: Save(item *%s) error
  INSERT INTO %s (id) VALUES ($1);

  -- name: GetByID(id string) (*%s, error)
  SELECT id FROM %s WHERE id = $1;
</sql>
`, portPascal, ent, table, ent, table)

	return writeNewFile(outPath, content, "sql")
}

func resolveFeatureOutPath(dir, target string) (string, string, error) {
	return resolveSubdirOutPath(dir, "features", target)
}

func resolveSubdirOutPath(dir, subdir, target string) (string, string, error) {
	cleanTarget := strings.TrimSuffix(filepath.ToSlash(filepath.Clean(target)), ".wsp")
	if strings.HasPrefix(cleanTarget, "/") || strings.HasPrefix(cleanTarget, "..") {
		return "", "", fmt.Errorf("invalid target path %q", target)
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", "", err
	}
	outPath := filepath.Join(absDir, subdir, filepath.FromSlash(cleanTarget+".wsp"))
	return cleanTarget, outPath, nil
}

func writeNewFile(outPath, content, label string) error {
	if _, err := os.Stat(outPath); err == nil {
		return fmt.Errorf("%s file %s already exists", label, outPath)
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(outPath, []byte(content), 0o644); err != nil {
		return err
	}
	fmt.Printf("Created %s %s\n", label, outPath)
	return nil
}

func isInteractiveTTY() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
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
