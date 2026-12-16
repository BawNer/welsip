package compiler

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BawNer/welsip/pkg/ir"
	"github.com/BawNer/welsip/pkg/sugar"
)

// SugarConfig allows per-feature overrides of syntactic sugar passes in welsip.json.
type SugarConfig struct {
	TryOp       *bool `json:"tryOp,omitempty"`
	Async       *bool `json:"async,omitempty"`
	Arrow       *bool `json:"arrow,omitempty"`
	Nullish     *bool `json:"nullish,omitempty"`
	ImplicitCtx *bool `json:"implicitCtx,omitempty"`
	Mapper      *bool `json:"mapper,omitempty"`
}

// LintConfig configures linter rule suppression and OpenAPI drift verification in welsip.json.
type LintConfig struct {
	Disable       []string `json:"disable,omitempty"`
	OpenAPI       string   `json:"openapi,omitempty"`
	OpenAPIIgnore []string `json:"openapiIgnore,omitempty"`
}

// CodegenConfig configures code generation layout options in welsip.json.
type CodegenConfig struct {
	UseCaseLayout string `json:"usecaseLayout,omitempty"` // "per-feature" (default) or "grouped"
}

// Config represents welsip.json at the root of a welsip project.
type Config struct {
	Module      string                `json:"module"`
	OutDir      string                `json:"outDir"`
	Addr        string                `json:"addr"`
	Edition     string                `json:"edition"`
	Sugar       SugarConfig           `json:"sugar"`
	Plugins     []string              `json:"plugins"`
	Providers   []ir.CustomProvider   `json:"providers"`
	Middlewares []ir.CustomMiddleware `json:"middleware"`
	Lint        LintConfig            `json:"lint,omitempty"`
	Codegen     CodegenConfig         `json:"codegen,omitempty"`
}

// ResolveSugarOptions computes final sugar.Options from Config.Edition and Config.Sugar overrides.
func (c Config) ResolveSugarOptions() (sugar.Options, error) {
	opts, err := sugar.OptionsForEdition(c.Edition)
	if err != nil {
		return opts, err
	}
	if c.Sugar.TryOp != nil {
		opts.TryOp = *c.Sugar.TryOp
	}
	if c.Sugar.Async != nil {
		opts.Async = *c.Sugar.Async
	}
	if c.Sugar.Arrow != nil {
		opts.Arrow = *c.Sugar.Arrow
	}
	if c.Sugar.Nullish != nil {
		opts.Nullish = *c.Sugar.Nullish
	}
	if c.Sugar.ImplicitCtx != nil {
		opts.ImplicitCtx = *c.Sugar.ImplicitCtx
	}
	if c.Sugar.Mapper != nil {
		opts.Mapper = *c.Sugar.Mapper
	}
	return opts, nil
}

// LoadConfig reads welsip.json from projectDir and applies defaults.
func LoadConfig(projectDir string) (Config, error) {
	cfgPath := filepath.Join(projectDir, "welsip.json")
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return Config{}, fmt.Errorf("read %s: %w", cfgPath, err)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse %s: %w", cfgPath, err)
	}
	if strings.TrimSpace(cfg.Module) == "" {
		return Config{}, fmt.Errorf("%s: \"module\" is required", cfgPath)
	}
	if strings.TrimSpace(cfg.OutDir) == "" {
		cfg.OutDir = "internal/gen"
	}
	cfg.OutDir = filepath.ToSlash(filepath.Clean(cfg.OutDir))
	if strings.TrimSpace(cfg.Addr) == "" {
		cfg.Addr = ":8080"
	}
	if strings.TrimSpace(cfg.Edition) == "" {
		cfg.Edition = "pure-go"
	}
	if _, err := cfg.ResolveSugarOptions(); err != nil {
		return Config{}, fmt.Errorf("%s: %w", cfgPath, err)
	}
	if len(cfg.Plugins) == 0 {
		cfg.Plugins = []string{"httpstd", "memstore", "openapi"}
	}
	layout := strings.TrimSpace(cfg.Codegen.UseCaseLayout)
	switch layout {
	case "", "per-feature":
		cfg.Codegen.UseCaseLayout = "per-feature"
	case "grouped":
		cfg.Codegen.UseCaseLayout = "grouped"
	default:
		return Config{}, fmt.Errorf("%s: invalid codegen.usecaseLayout %q (want \"per-feature\" or \"grouped\")", cfgPath, cfg.Codegen.UseCaseLayout)
	}
	return cfg, nil
}
