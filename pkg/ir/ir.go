package ir

import "github.com/BawNer/welsip/pkg/sfc"

// Project holds the complete parsed and analyzed intermediate representation of a welsip app.
type Project struct {
	RootDir           string
	ModulePath        string
	OutDir            string
	Addr              string
	Edition           string
	Plugins           []string
	CustomProviders   []CustomProvider
	CustomMiddlewares []CustomMiddleware
	LintDisable       []string
	LintOpenAPI       string
	LintOpenAPIIgnore []string
	UseCaseLayout     string // "per-feature" (default) or "grouped"
	Domain            []DomainFile
	Components        []Feature
	Features          []Feature
}

// CustomProvider configures an escape-hatch Go dependency in welsip.json.
type CustomProvider struct {
	Port     string `json:"port"`
	Import   string `json:"import"`
	Alias    string `json:"alias,omitempty"`
	Expr     string `json:"expr"`
	External bool   `json:"external,omitempty"`
}

// CustomMiddleware configures an escape-hatch HTTP middleware in welsip.json.
type CustomMiddleware struct {
	Import string `json:"import"`
	Alias  string `json:"alias,omitempty"`
	Expr   string `json:"expr"`
}

// DomainFile represents a parsed domain/*.wsp file.
type DomainFile struct {
	FilePath  string
	RelPath   string
	Entities  []Entity
	Errors    []DomainError
	CodeBlock *CodeSection
}

// Entity represents an <entity name="..."> declaration.
type Entity struct {
	Name    string
	Fields  []Field
	Imports []string
	Line    int
	File    string
}

// ValidationRule holds a parsed contract validation rule and optional custom error message.
type ValidationRule struct {
	Rule    string // "required", "min", "max", "email"
	Param   string // e.g. "2" for min=2
	Message string // custom localized error message, if specified
}

// Field represents a struct field inside <entity> or <contract>.
type Field struct {
	Name            string
	Type            string
	JSONName        string           // logical API/validation/OpenAPI field name
	JSONTag         string           // Go struct json tag (e.g. "-" for @from fields)
	Validate        []string         // canonical rules, e.g. ["required", "min=1"]
	ValidationRules []ValidationRule // structured validation rules with optional custom messages
	Normalize       []string         // e.g. ["trim", "lower"]
	From            string           // e.g. "path.id", "query.status", "header.x-req-id"
	Annotations     []Annotation
	Line            int
}

// EffectiveJSONTag returns the json struct tag value for Go codegen.
func (f Field) EffectiveJSONTag() string {
	if f.JSONTag != "" {
		return f.JSONTag
	}
	return f.JSONName
}

// Annotation represents an @name("arg") tag on a field or error.
type Annotation struct {
	Name string
	Arg  string
}

// DomainError represents an error entry inside <errors>.
type DomainError struct {
	Name       string
	Message    string
	HTTPStatus int
	Line       int
}

// CodeSection holds a Go+ code block (<domain> or <usecase>) with its coordinates.
type CodeSection struct {
	Raw       string
	StartLine int
	FilePath  string
	RelPath   string
}

// Feature represents a parsed features/**/*.wsp or components/**/*.wsp SFC.
type Feature struct {
	Name          string // e.g. "CreateOrder" or "OrdersCreate"
	PackageAlias  string
	FilePath      string
	RelPath       string
	IsComponent   bool
	Route         *Route
	RPC           *RPCDef
	Cron          *CronDef
	Subscribe     *SubscribeDef
	Contract      *Contract
	Stores        []StoreDef
	UseCase       *CodeSection
	TestBlock     *CodeSection
	ExtraBlocks   []sfc.Block
	Injects       []InjectedDep
	Decorators    []Decorator
	DesugaredUC   string
	DesugaredTest string
	TestImports   []string
	UsesRuntime   bool
	UsesFmt       bool
}

// Route represents <route method="..." path="..." status="..." auth="..." rateLimit="..." />.
type Route struct {
	Method         string
	Path           string
	Status         int
	Auth           string
	RateLimit      string
	RateLimitBy    string
	Content        string
	MaxMemory      string
	MaxBody        string
	Response       string
	Meta           string // "", "auto", "none", "always"
	AllowEmptyBody bool
	Cache          string   // "", "static", or Go duration string
	CacheSWR       string   // optional Go duration string
	CacheVary      []string // "query", "auth", "header:<Name>"
	InvalidateOn   []string // EventBus topics
	Line           int
}

// CronDef represents <cron every="1m" />.
type CronDef struct {
	Every string
	Line  int
}

// SubscribeDef represents <subscribe topic="order.created" async="true" />.
type SubscribeDef struct {
	Topic string
	Async bool
	Line  int
}

// RPCDef represents <rpc service="OrdersService" method="CreateOrder" />.
type RPCDef struct {
	Service string
	Method  string
	Line    int
}

// ContractImport represents an explicit Go import inside a <contract> block.
type ContractImport struct {
	Alias string
	Path  string
}

// Contract represents <contract> with input and output DTO fields (or a direct OutputType alias).
type Contract struct {
	Input           []Field
	Output          []Field
	OutputType      string // optional direct Go type alias (e.g. "[]guild.Guild" or "guild.Guild")
	Imports         []string
	ExplicitImports []ContractImport
}

// HasNormalize reports whether any input field triggers generated Input.Normalize().
func (c *Contract) HasNormalize() bool {
	if c == nil {
		return false
	}
	for _, fld := range c.Input {
		if len(fld.Normalize) > 0 && (fld.Type == "string" || fld.Type == "*string" || fld.Type == "welsiprt.Nullable[string]") {
			return true
		}
	}
	return false
}

// HasValidation reports whether any input field triggers generated Input.Validate() rules.
func (c *Contract) HasValidation() bool {
	if c == nil {
		return false
	}
	for _, fld := range c.Input {
		if len(fld.Validate) > 0 || len(fld.ValidationRules) > 0 {
			return true
		}
	}
	return false
}

// StoreDef represents <store port="..." entity="..." key="..." />.
type StoreDef struct {
	Port   string
	Entity string
	Key    string
	Line   int
}

// InjectedDep represents a compile-time `name := inject[Type]()` dependency.
type InjectedDep struct {
	VarName string
	Type    string
	Line    int
}

// Decorator represents a compile-time AOP annotation such as @tx, @trace("..."), @retry(3).
type Decorator struct {
	Name string
	Arg  string
	Line int
}
