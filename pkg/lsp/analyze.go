package lsp

import (
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/BawNer/welsip/pkg/compiler"
	"github.com/BawNer/welsip/pkg/ir"
	"github.com/BawNer/welsip/pkg/sfc"
	"github.com/BawNer/welsip/pkg/sugar"
)

var fileLineMsgRe = regexp.MustCompile(`^[^:\s][^:]*:(\d+):\s*(.+)$`)

// AnalyzeDocument parses a .wsp document, enforces Clean Architecture rules,
// and checks DSL & Go+ sugar syntax, returning LSP diagnostics.
func AnalyzeDocument(uri, content string) []Diagnostic {
	fileName := uriToPath(uri)
	doc, err := sfc.Parse(fileName, content)
	if err != nil {
		return []Diagnostic{diagFromError(fileName, content, err.Error())}
	}

	var diags []Diagnostic
	proj := &ir.Project{}
	df := ir.DomainFile{RelPath: fileName}
	_, isComponentDoc := componentSubRel(fileName)
	feat := ir.Feature{RelPath: fileName, IsComponent: isComponentDoc}
	domainImps := map[string][]string{}
	ucImps := map[string][]string{}
	isDomainDoc := false

	for _, blk := range doc.Blocks {
		if isComponentDoc {
			switch blk.Type {
			case "route", "rpc", "cron", "subscribe", "entity", "errors", "domain":
				diags = append(diags, Diagnostic{
					Range:    lineRange(content, blk.TagLine),
					Severity: 1,
					Source:   "welsipc-arch",
					Message:  fmt.Sprintf("<%s> block is not allowed in components/ (components are internal reusable units; define entrypoints in features/ and entities in domain/)", blk.Type),
				})
				continue
			}
		}
		switch blk.Type {
		case "entity":
			isDomainDoc = true
			ent, err := ir.ParseEntity(fileName, blk)
			if err != nil {
				diags = append(diags, diagFromError(fileName, content, err.Error()))
				continue
			}
			df.Entities = append(df.Entities, ent)
		case "errors":
			isDomainDoc = true
			errs, err := ir.ParseErrors(fileName, blk)
			if err != nil {
				diags = append(diags, diagFromError(fileName, content, err.Error()))
				continue
			}
			df.Errors = append(df.Errors, errs...)
		case "domain":
			isDomainDoc = true
			cleaned, imps := compiler.ExtractImports(blk.Content)
			domainImps[fileName] = append(domainImps[fileName], imps...)
			if _, err := sugar.Transform(cleaned, fileName, blk.StartLine); err != nil {
				diags = append(diags, diagFromError(fileName, content, err.Error()))
			}
		case "route":
			rt, err := ir.ParseRoute(fileName, blk)
			if err != nil {
				diags = append(diags, diagFromError(fileName, content, err.Error()))
				continue
			}
			feat.Route = rt
		case "cron":
			if _, err := ir.ParseCron(fileName, blk); err != nil {
				diags = append(diags, diagFromError(fileName, content, err.Error()))
			}
		case "subscribe":
			if _, err := ir.ParseSubscribe(fileName, blk); err != nil {
				diags = append(diags, diagFromError(fileName, content, err.Error()))
			}
		case "contract":
			ct, err := ir.ParseContract(fileName, blk)
			if err != nil {
				diags = append(diags, diagFromError(fileName, content, err.Error()))
				continue
			}
			if isComponentDoc {
				for _, fld := range ct.Input {
					if fld.From != "" {
						diags = append(diags, Diagnostic{
							Range:    lineRange(content, fld.Line),
							Severity: 1,
							Source:   "welsipc-arch",
							Message:  fmt.Sprintf("@from(%q) is not allowed in components/ (components must be transport-agnostic)", fld.From),
						})
					}
				}
			}
			feat.Contract = ct
		case "store":
			st, err := ir.ParseStore(fileName, blk)
			if err != nil {
				diags = append(diags, diagFromError(fileName, content, err.Error()))
				continue
			}
			feat.Stores = append(feat.Stores, st)
		case "usecase":
			cleaned, imps := compiler.ExtractImports(blk.Content)
			ucImps[fileName] = append(ucImps[fileName], imps...)
			// Use local TypeEnv when available; only report syntax errors unrelated to cross-file types.
			if _, err := sugar.Transform(cleaned, fileName, blk.StartLine); err != nil {
				msg := err.Error()
				if !strings.Contains(msg, "TypeEnv") && !strings.Contains(msg, "cannot be inferred") {
					diags = append(diags, diagFromError(fileName, content, msg))
				}
			}
		case "test":
			cleaned, _ := compiler.ExtractImports(blk.Content)
			if _, err := sugar.Transform(cleaned, fileName, blk.StartLine); err != nil {
				diags = append(diags, diagFromError(fileName, content, err.Error()))
			}
		}
	}

	if isDomainDoc {
		proj.Domain = append(proj.Domain, df)
	}
	if isComponentDoc {
		proj.Components = append(proj.Components, feat)
	} else {
		proj.Features = append(proj.Features, feat)
	}

	if archErr := compiler.CheckArchitecture(proj, domainImps, ucImps); archErr != nil {
		line := findForbiddenImportLine(content, archErr.Error())
		diags = append(diags, Diagnostic{
			Range:    lineRange(content, line),
			Severity: 1,
			Source:   "welsipc-arch",
			Message:  archErr.Error(),
		})
	}

	if len(diags) == 0 {
		if vdoc, err := ProjectToGo(uri, content); err == nil && len(vdoc.Diagnostics) > 0 {
			diags = append(diags, vdoc.Diagnostics...)
		}
	}

	return diags
}

// Complete returns context-aware LSP completion items for a .wsp file.
func Complete(content string, line, col int) []CompletionItem {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	curLine := ""
	if line >= 0 && line < len(lines) {
		curLine = lines[line]
	}
	trimmed := strings.TrimSpace(curLine)

	if strings.HasPrefix(trimmed, "@") {
		return []CompletionItem{
			{Label: "@tx", Kind: 14, Detail: "Wrap usecase in TxManager transaction", InsertText: "tx"},
			{Label: "@memo", Kind: 14, Detail: "Zero-serde in-process L1 typed memoization", InsertText: `memo(ttl="${1:1m}", key="${2:in.ID}")`, InsertTextFormat: 2},
			{Label: "@cache", Kind: 14, Detail: "Cache-aside TTL wrapper", InsertText: `cache(ttl="${1:30s}", key="${2:in.ID}")`, InsertTextFormat: 2},
			{Label: "@trace", Kind: 14, Detail: "OpenTelemetry/slog span trace", InsertText: `trace("${1:feature.op}")`, InsertTextFormat: 2},
			{Label: "@retry", Kind: 14, Detail: "Retry transient errors with backoff", InsertText: `retry(${1:3})`, InsertTextFormat: 2},
			{Label: "@validate", Kind: 14, Detail: "Zero-reflection field validation", InsertText: `validate("${1:required}")`, InsertTextFormat: 2},
			{Label: "@from", Kind: 14, Detail: "Bind path/query/header/auth claim", InsertText: `from("${1|path,query,header,auth|}.${2:id}")`, InsertTextFormat: 2},
			{Label: "@json", Kind: 14, Detail: "Custom JSON field tag", InsertText: `json("${1:name}")`, InsertTextFormat: 2},
			{Label: "@http", Kind: 14, Detail: "Map DomainError to HTTP status", InsertText: `http(${1:404})`, InsertTextFormat: 2},
		}
	}

	block := enclosingBlock(lines, line)
	switch block {
	case "usecase", "domain", "test":
		return []CompletionItem{
			{Label: "inject", Kind: 15, Detail: "Compile-time DI macro", InsertText: `${1:repo} := inject[${2:ports.Repo}]()`, InsertTextFormat: 2},
			{Label: "await.all", Kind: 15, Detail: "Parallel errgroup execution", InsertText: `${1:a}, ${2:b} := await.all(${3:call1()}, ${4:call2()})?`, InsertTextFormat: 2},
			{Label: "welsip.Map", Kind: 15, Detail: "Compile-time struct mapper", InsertText: `welsip.Map[${1:Output}](${2:entity})`, InsertTextFormat: 2},
			{Label: "func Execute", Kind: 15, Detail: "UseCase entrypoint (pure Go)", InsertText: "func Execute(ctx context.Context, in Input) (Output, error) {\n\t$0\n\treturn Output{}, nil\n}", InsertTextFormat: 2},
		}
	default:
		return []CompletionItem{
			{Label: "<route>", Kind: 15, Detail: "HTTP route block", InsertText: `<route method="${1|GET,POST,PUT,DELETE|}" path="${2:/api/v1/resource}" status="${3:200}" />`, InsertTextFormat: 2},
			{Label: "<contract>", Kind: 15, Detail: "Input/Output DTOs", InsertText: "<contract>\n  input {\n    $1\n  }\n  output {\n    $2\n  }\n</contract>", InsertTextFormat: 2},
			{Label: "<usecase>", Kind: 15, Detail: "Feature business logic", InsertText: "<usecase>\n  func Execute(ctx context.Context, in Input) (Output, error) {\n    $0\n    return Output{}, nil\n  }\n</usecase>", InsertTextFormat: 2},
			{Label: "<store>", Kind: 15, Detail: "In-memory repository port", InsertText: `<store port="${1:ItemsRepo}" entity="${2:domain.Item}" key="ID" />`, InsertTextFormat: 2},
			{Label: "<sql>", Kind: 15, Detail: "database/sql repository port", InsertText: "<sql port=\"${1:ItemsSQLRepo}\">\n  -- name: Save(o *domain.Item) error\n  $0\n</sql>", InsertTextFormat: 2},
			{Label: "<test>", Kind: 15, Detail: "Unit test block with auto-mocks", InsertText: "<test>\n  func Test${1:Feature}(t *testing.T) {\n    $0\n  }\n</test>", InsertTextFormat: 2},
			{Label: "<cron>", Kind: 15, Detail: "Periodic background worker", InsertText: `<cron every="${1:1m}" />`, InsertTextFormat: 2},
			{Label: "<subscribe>", Kind: 15, Detail: "EventBus topic subscriber", InsertText: `<subscribe topic="${1:order.created}" />`, InsertTextFormat: 2},
			{Label: "<entity>", Kind: 15, Detail: "Domain entity struct", InsertText: "<entity name=\"${1:Entity}\">\n  ID string\n</entity>", InsertTextFormat: 2},
			{Label: "<errors>", Kind: 15, Detail: "Typed DomainErrors", InsertText: "<errors>\n  ErrNotFound = \"not found\" @http(404)\n</errors>", InsertTextFormat: 2},
		}
	}
}

// HoverAt provides hover documentation for welsip SFC tags, decorators, and macros.
func HoverAt(content string, line, col int) *Hover {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	if line < 0 || line >= len(lines) {
		return nil
	}
	word := wordAt(lines[line], col)
	docs := map[string]string{
		"@tx":           "**@tx** — Wraps `Execute` in `welsiprt.TxManager.WithinTx`.",
		"@memo":         "**@memo(ttl=\"1m\", key=\"in.ID\", swr=\"5m\", invalidateOn=\"topic\")** — Zero-serde L1 typed in-process cache (`welsiprt.MemoCache[Output]`, lock-free `atomic.Pointer` when unkeyed, `@memo(\"static\")` for infinite static caching).",
		"@cache":        "**@cache(ttl=\"30s\", key=\"in.ID\")** — Compile-time cache-aside wrapper using `welsiprt.CacheStore` (zero-reflection when `AppendJSON`/`UnmarshalJSONBytes` are generated).",
		"invalidateOn":  "**invalidateOn=\"topic1,topic2\"** — Auto-subscribes the route or `@memo` cache to `EventBus` topics for automatic invalidation.",
		"vary":          "**vary=\"query,auth,header:X-Locale\"** — Cache key components for `<route cache=\"...\">`. Required to include `auth` on authenticated cached routes.",
		"@trace":     "**@trace(\"span\")** — Records execution span timing via `welsiprt.Trace`.",
		"@retry":     "**@retry(3)** — Retries transient errors with exponential backoff.",
		"inject":     "**inject[T]()** — Compile-time DI macro that wires port `T` into the UseCase struct and constructor.",
		"await.all":  "**await.all(c1, c2)?** — Runs calls concurrently via `welsiprt.NewGroup(ctx)` and cancels on first error.",
		"welsip.Map": "**welsip.Map[Target](src)** — Compile-time zero-reflection struct mapper.",
		"<route>":    "**<route>** — Declares HTTP method, path, status, optional `auth`, `rateLimit`, and edge caching (`cache`, `swr`, `vary`, `invalidateOn`).",
		"<contract>": "**<contract>** — Declares validated `input` and `output` DTO structs.",
		"<store>":    "**<store>** — Generates a `ports.*` interface and thread-safe `memstore` adapter.",
		"<sql>":      "**<sql>** — Generates a `ports.*` interface, `database/sql` adapter, and `SQLTxManager`.",
		"<test>":     "**<test>** — Compiled to `usecase_test.go` with auto-generated `mocks.Mock*` types.",
	}
	for k, doc := range docs {
		if word == k || strings.Contains(word, strings.Trim(k, "<>")) {
			return &Hover{Contents: MarkupContent{Kind: "markdown", Value: doc}}
		}
	}
	return nil
}

func enclosingBlock(lines []string, line int) string {
	cur := ""
	for i := 0; i <= line && i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		for _, tag := range []string{"usecase", "domain", "test", "contract", "entity", "errors", "sql"} {
			if strings.HasPrefix(t, "<"+tag) && !strings.Contains(t, "/>") {
				cur = tag
			} else if strings.HasPrefix(t, "</"+tag+">") {
				cur = ""
			}
		}
	}
	return cur
}

func wordAt(line string, col int) string {
	if col < 0 {
		col = 0
	}
	if col >= len(line) {
		col = len(line) - 1
	}
	if col < 0 {
		return ""
	}
	isW := func(b byte) bool {
		return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') ||
			b == '_' || b == '@' || b == '.' || b == '<' || b == '>'
	}
	l, r := col, col
	for l > 0 && isW(line[l-1]) {
		l--
	}
	for r < len(line) && isW(line[r]) {
		r++
	}
	return line[l:r]
}

func diagFromError(fileName, content, msg string) Diagnostic {
	line := 1
	cleanMsg := msg
	if m := fileLineMsgRe.FindStringSubmatch(msg); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			line = n
		}
		cleanMsg = m[2]
	}
	return Diagnostic{
		Range:    lineRange(content, line),
		Severity: 1,
		Source:   "welsipc",
		Message:  cleanMsg,
	}
}

func findForbiddenImportLine(content, errMsg string) int {
	// Extract quoted import path from errMsg and locate it in content.
	q1 := strings.IndexByte(errMsg, '"')
	q2 := strings.LastIndexByte(errMsg, '"')
	if q1 >= 0 && q2 > q1 {
		pkg := errMsg[q1 : q2+1]
		for idx, l := range strings.Split(content, "\n") {
			if strings.Contains(l, pkg) {
				return idx + 1
			}
		}
	}
	return 1
}

func lineRange(content string, oneBasedLine int) Range {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	if oneBasedLine < 1 {
		oneBasedLine = 1
	}
	if oneBasedLine > len(lines) {
		oneBasedLine = len(lines)
	}
	idx := oneBasedLine - 1
	endChar := len(lines[idx])
	if endChar == 0 {
		endChar = 1
	}
	return Range{
		Start: Position{Line: idx, Character: 0},
		End:   Position{Line: idx, Character: endChar},
	}
}

func uriToPath(uri string) string {
	u, err := url.Parse(uri)
	if err == nil && u.Scheme == "file" {
		return filepath.ToSlash(u.Path)
	}
	return uri
}
