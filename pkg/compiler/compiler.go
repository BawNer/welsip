package compiler

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BawNer/welsip/pkg/ir"
	"github.com/BawNer/welsip/pkg/plugin"
	"github.com/BawNer/welsip/pkg/plugin/httpstd"
	"github.com/BawNer/welsip/pkg/plugin/memstore"
	"github.com/BawNer/welsip/pkg/plugin/metrics"
	"github.com/BawNer/welsip/pkg/plugin/openapi"
	"github.com/BawNer/welsip/pkg/plugin/rpc"
	"github.com/BawNer/welsip/pkg/plugin/sqlstore"
	"github.com/BawNer/welsip/pkg/sfc"
	"github.com/BawNer/welsip/pkg/sugar"
)

// CompileResult holds the IR, file write stats, and generated files for a compilation run.
type CompileResult struct {
	Project *ir.Project
	Stats   WriteStats
	Files   []plugin.GeneratedFile
}

// DefaultRegistry builds a plugin registry populated with all built-in welsip plugins.
func DefaultRegistry() *plugin.Registry {
	reg := plugin.NewRegistry()
	reg.Register(httpstd.New())
	reg.Register(memstore.New())
	reg.Register(openapi.New())
	reg.Register(metrics.New())
	reg.Register(rpc.New())
	reg.Register(sqlstore.New())
	return reg
}

// LoadProject scans domain/*.wsp and features/**/*.wsp and builds the IR without emitting files.
func LoadProject(projectDir string) (*ir.Project, map[string]string, map[string][]string, map[string][]string, error) {
	cfg, err := LoadConfig(projectDir)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	sugarOpts, err := cfg.ResolveSugarOptions()
	if err != nil {
		return nil, nil, nil, nil, err
	}

	proj := &ir.Project{
		RootDir:           projectDir,
		ModulePath:        cfg.Module,
		OutDir:            cfg.OutDir,
		Addr:              cfg.Addr,
		Edition:           cfg.Edition,
		Plugins:           cfg.Plugins,
		CustomProviders:   cfg.Providers,
		CustomMiddlewares: cfg.Middlewares,
		LintDisable:       cfg.Lint.Disable,
		LintOpenAPI:       cfg.Lint.OpenAPI,
		LintOpenAPIIgnore: cfg.Lint.OpenAPIIgnore,
		UseCaseLayout:     cfg.Codegen.UseCaseLayout,
	}

	domainBlocks := map[string]string{}
	domainImports := map[string][]string{}
	ucImports := map[string][]string{}

	// 1. Parse domain/*.wsp
	domainDir := filepath.Join(projectDir, "domain")
	domainFiles, err := collectWelsipFiles(domainDir)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	for _, abs := range domainFiles {
		rel, _ := filepath.Rel(projectDir, abs)
		rel = filepath.ToSlash(rel)

		doc, err := sfc.ParseFile(abs)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		df := ir.DomainFile{
			FilePath: abs,
			RelPath:  rel,
		}
		for _, blk := range doc.Blocks {
			switch blk.Type {
			case "entity":
				ent, err := ir.ParseEntity(rel, blk)
				if err != nil {
					return nil, nil, nil, nil, err
				}
				df.Entities = append(df.Entities, ent)
			case "errors":
				errs, err := ir.ParseErrors(rel, blk)
				if err != nil {
					return nil, nil, nil, nil, err
				}
				df.Errors = append(df.Errors, errs...)
			case "domain":
				cleaned, imps := ExtractImports(blk.Content)
				domainImports[rel] = append(domainImports[rel], imps...)
				df.CodeBlock = &ir.CodeSection{
					Raw:       cleaned,
					StartLine: blk.StartLine,
					FilePath:  abs,
					RelPath:   rel,
				}
				res, err := sugar.TransformWithOptions(cleaned, rel, blk.StartLine, nil, sugarOpts)
				if err != nil {
					return nil, nil, nil, nil, err
				}
				domainBlocks[rel] = res.Code
			default:
				return nil, nil, nil, nil, fmt.Errorf("%s:%d: unsupported block <%s> in domain file", rel, blk.TagLine, blk.Type)
			}
		}
		proj.Domain = append(proj.Domain, df)
	}

	// 2. Parse features/**/*.wsp
	featDir := filepath.Join(projectDir, "features")
	featFiles, err := collectWelsipFiles(featDir)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	for _, abs := range featFiles {
		rel, _ := filepath.Rel(projectDir, abs)
		rel = filepath.ToSlash(rel)

		doc, err := sfc.ParseFile(abs)
		if err != nil {
			return nil, nil, nil, nil, err
		}

		subRel, _ := filepath.Rel(featDir, abs)
		subRel = strings.TrimSuffix(filepath.ToSlash(subRel), ".wsp")
		featName := ir.ToPascalCase(subRel)

		feat := ir.Feature{
			Name:     featName,
			FilePath: abs,
			RelPath:  rel,
		}

		for _, blk := range doc.Blocks {
			switch blk.Type {
			case "route":
				rt, err := ir.ParseRoute(rel, blk)
				if err != nil {
					return nil, nil, nil, nil, err
				}
				feat.Route = rt
			case "rpc":
				rp, err := ir.ParseRPC(rel, blk, featName)
				if err != nil {
					return nil, nil, nil, nil, err
				}
				feat.RPC = rp
			case "cron":
				cr, err := ir.ParseCron(rel, blk)
				if err != nil {
					return nil, nil, nil, nil, err
				}
				feat.Cron = cr
			case "subscribe":
				sub, err := ir.ParseSubscribe(rel, blk)
				if err != nil {
					return nil, nil, nil, nil, err
				}
				feat.Subscribe = sub
			case "contract":
				ct, err := ir.ParseContract(rel, blk)
				if err != nil {
					return nil, nil, nil, nil, err
				}
				feat.Contract = ct
			case "store":
				st, err := ir.ParseStore(rel, blk)
				if err != nil {
					return nil, nil, nil, nil, err
				}
				feat.Stores = append(feat.Stores, st)
			case "usecase":
				cleaned, imps := ExtractImports(blk.Content)
				ucImports[rel] = append(ucImports[rel], imps...)
				feat.UseCase = &ir.CodeSection{
					Raw:       cleaned,
					StartLine: blk.StartLine,
					FilePath:  abs,
					RelPath:   rel,
				}
			case "test":
				cleaned, imps := ExtractImports(blk.Content)
				feat.TestImports = imps
				feat.TestBlock = &ir.CodeSection{
					Raw:       cleaned,
					StartLine: blk.StartLine,
					FilePath:  abs,
					RelPath:   rel,
				}
			default:
				feat.ExtraBlocks = append(feat.ExtraBlocks, blk)
			}
		}
		proj.Features = append(proj.Features, feat)
	}

	// Pass 2: Build TypeEnv per feature (now knowing all domain entities & <store>/<sql> ports)
	// and desugar <usecase> and <test> blocks.
	for i := range proj.Features {
		feat := &proj.Features[i]
		if feat.UseCase != nil {
			env := buildFeatureTypeEnv(proj, *feat, feat.UseCase.Raw)
			res, err := sugar.TransformWithOptions(feat.UseCase.Raw, feat.RelPath, feat.UseCase.StartLine, env, sugarOpts)
			if err != nil {
				return nil, nil, nil, nil, err
			}
			feat.Injects = res.Deps
			feat.Decorators = res.Decorators
			feat.DesugaredUC = res.Code
			feat.UsesRuntime = res.UsesRuntime
			feat.UsesFmt = res.UsesFmt
		}
		if feat.TestBlock != nil {
			res, err := sugar.TransformWithOptions(feat.TestBlock.Raw, feat.RelPath, feat.TestBlock.StartLine, nil, sugarOpts)
			if err != nil {
				return nil, nil, nil, nil, err
			}
			feat.DesugaredTest = res.Code
		}
	}

	return proj, domainBlocks, domainImports, ucImports, nil
}

// Compile runs the full welsipc pipeline on projectDir and writes Clean Architecture Go code.
func Compile(projectDir string) (*CompileResult, error) {
	proj, domainBlocks, domainImports, ucImports, err := LoadProject(projectDir)
	if err != nil {
		return nil, err
	}

	if err := CheckArchitecture(proj, domainImports, ucImports); err != nil {
		return nil, err
	}

	reg := DefaultRegistry()
	plugins, err := reg.Resolve(proj.Plugins)
	if err != nil {
		return nil, err
	}

	pCtx := &plugin.Context{
		Project:    proj,
		ModulePath: proj.ModulePath,
		OutDir:     proj.OutDir,
	}

	var allFiles []plugin.GeneratedFile
	var allProviders []plugin.DIProvider
	var allMounts []plugin.ServerMount

	for _, p := range plugins {
		pOut, err := p.Generate(pCtx)
		if err != nil {
			return nil, fmt.Errorf("plugin %s: %w", p.Name(), err)
		}
		if pOut == nil {
			continue
		}
		allFiles = append(allFiles, pOut.Files...)
		allProviders = append(allProviders, pOut.DIProviders...)
		allMounts = append(allMounts, pOut.ServerMounts...)
	}

	for idx, cp := range proj.CustomProviders {
		varName := fmt.Sprintf("customProv%d", idx)
		switch cp.Port {
		case "welsiprt.TxManager":
			varName = "txManager"
		case "welsiprt.CacheStore":
			varName = "cacheStore"
		case "welsiprt.EventBus":
			varName = "eventBus"
		case "welsiprt.Authenticator":
			varName = "authenticator"
		}
		allProviders = append(allProviders, plugin.DIProvider{
			VarName:     varName,
			PortType:    cp.Port,
			ImportAlias: cp.Alias,
			ImportPath:  cp.Import,
			Expr:        cp.Expr,
			External:    cp.External || strings.TrimSpace(cp.Expr) == "",
		})
	}

	coreFiles, err := generateCoreFiles(proj, domainBlocks, domainImports, ucImports, allProviders, allMounts)
	if err != nil {
		return nil, err
	}
	allFiles = append(allFiles, coreFiles...)

	mockFile, err := GenerateMocks(proj, allFiles)
	if err != nil {
		return nil, err
	}
	if mockFile != nil {
		allFiles = append(allFiles, *mockFile)
	}

	stats, err := WriteFiles(projectDir, proj.OutDir, allFiles)
	if err != nil {
		return nil, err
	}

	return &CompileResult{
		Project: proj,
		Stats:   stats,
		Files:   allFiles,
	}, nil
}

func collectWelsipFiles(dir string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if filepath.Clean(p) == filepath.Clean(dir) {
				return nil
			}
			return err
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".wsp") {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}
