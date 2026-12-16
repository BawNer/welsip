package plugin

import "github.com/BawNer/welsip/pkg/ir"

// Plugin defines a compile-time welsip plugin (Vite/Nuxt-inspired).
type Plugin interface {
	Name() string
	BlockTypes() []string
	Generate(ctx *Context) (*Output, error)
}

// Context provides the parsed IR and project configuration to a plugin.
type Context struct {
	Project    *ir.Project
	ModulePath string
	OutDir     string
	Config     map[string]any
}

// GeneratedFile represents a file emitted by a plugin.
type GeneratedFile struct {
	RelPath string // relative to project root
	Content string
	IsGo    bool
}

// DIProvider describes a dependency binding contributed to di/wire_gen.go.
type DIProvider struct {
	VarName     string
	PortType    string // e.g. "ports.OrdersRepo"
	ImportAlias string
	ImportPath  string
	Expr        string // e.g. "memstore.NewOrdersRepo()"
	External    bool   // true when provided at runtime via di.BuildApp(di.With<Port>(...))
}

// ServerMount describes an HTTP/transport mount contributed to di/wire_gen.go.
type ServerMount struct {
	VarName               string
	ImportAlias           string
	ImportPath            string
	RoutePrefix           string // e.g. "/" or "/rpc/"
	FeatureSelector       string // "route" (default) or "rpc"
	NeedsAuth             bool
	CallBuilder           func(usecaseVars []string) string
	CallBuilderWithConfig func(cfgVar string, usecaseVars []string) string
}

// Output aggregates everything produced by a plugin.
type Output struct {
	Files        []GeneratedFile
	DIProviders  []DIProvider
	ServerMounts []ServerMount
}
