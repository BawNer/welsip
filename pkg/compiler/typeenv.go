package compiler

import (
	"regexp"
	"strings"

	"github.com/BawNer/welsip/pkg/ir"
	"github.com/BawNer/welsip/pkg/sugar"
)

var (
	domainFuncSigRe = regexp.MustCompile(`(?m)\bfunc\s+([A-Za-z_][A-Za-z0-9_]*)\s*\(([^)]*)\)\s*\(?([^){\n]+)`)
	sqlSigRe        = regexp.MustCompile(`(?m)^--\s*name:\s*([A-Za-z_][A-Za-z0-9_]*)\s*\(([^)]*)\)\s*(.+)$`)
)

// buildFeatureTypeEnv constructs a TypeEnv for a single feature using project domain entities,
// ports (<store>, <sql>, welsiprt), and the feature's contract and inject[] dependencies.
func buildFeatureTypeEnv(proj *ir.Project, feat ir.Feature, rawUseCase string) *sugar.TypeEnv {
	env := sugar.NewTypeEnv()

	// 1. Domain entities and functions
	for _, df := range proj.Domain {
		for _, ent := range df.Entities {
			fMap := make(map[string]string, len(ent.Fields))
			var order []string
			for _, f := range ent.Fields {
				fMap[f.Name] = f.Type
				order = append(order, f.Name)
			}
			env.StructFields[ent.Name] = fMap
			env.StructFields["domain."+ent.Name] = fMap
			env.StructOrder[ent.Name] = order
			env.StructOrder["domain."+ent.Name] = order
		}
		if df.CodeBlock != nil {
			for _, m := range domainFuncSigRe.FindAllStringSubmatch(df.CodeBlock.Raw, -1) {
				fnName := m[1]
				params := splitSimpleArgs(m[2])
				if len(params) > 0 && strings.Contains(params[0], "context.Context") {
					env.CtxFuncs["domain."+fnName] = len(params)
				}
				ret := strings.TrimSpace(m[3])
				ret = strings.TrimSuffix(ret, ")")
				if idx := strings.IndexByte(ret, ','); idx >= 0 {
					ret = strings.TrimSpace(ret[:idx])
				}
				if ret != "" && ret != "error" {
					if !strings.Contains(ret, ".") {
						base := strings.TrimPrefix(ret, "*")
						if _, isEnt := env.StructFields[base]; isEnt {
							if strings.HasPrefix(ret, "*") {
								ret = "*domain." + base
							} else {
								ret = "domain." + base
							}
						}
					}
					env.FuncReturns["domain."+fnName] = ret
				}
			}
		}
	}

	// 2. Feature contract DTOs (Input / Output)
	if feat.Contract != nil {
		inMap := make(map[string]string, len(feat.Contract.Input))
		var inOrder []string
		for _, f := range feat.Contract.Input {
			inMap[f.Name] = f.Type
			inOrder = append(inOrder, f.Name)
		}
		env.StructFields["Input"] = inMap
		env.StructOrder["Input"] = inOrder
		env.VarTypes["in"] = "Input"

		outMap := make(map[string]string, len(feat.Contract.Output))
		var outOrder []string
		for _, f := range feat.Contract.Output {
			outMap[f.Name] = f.Type
			outOrder = append(outOrder, f.Name)
		}
		env.StructFields["Output"] = outMap
		env.StructOrder["Output"] = outOrder
	}

	// 3. Index port methods across all <store>, <sql>, and component blocks
	type methodSig struct {
		totalParamsWithCtx int
		primaryReturn      string
	}
	portMethods := map[string]map[string]methodSig{}

	indexStoresAndSQL := func(units []ir.Feature) {
		for _, f := range units {
			for _, st := range f.Stores {
				ent := st.Entity
				if !strings.Contains(ent, ".") {
					ent = "domain." + ent
				}
				portMethods["ports."+st.Port] = map[string]methodSig{
					"Save":    {totalParamsWithCtx: 2},
					"GetByID": {totalParamsWithCtx: 2, primaryReturn: "*" + ent},
					"List":    {totalParamsWithCtx: 1, primaryReturn: "[]*" + ent},
					"Delete":  {totalParamsWithCtx: 2},
				}
			}
			for _, blk := range f.ExtraBlocks {
				if blk.Type != "sql" {
					continue
				}
				portName := strings.TrimSpace(blk.Attrs["port"])
				if portName == "" {
					continue
				}
				mMap := map[string]methodSig{}
				for _, m := range sqlSigRe.FindAllStringSubmatch(blk.Content, -1) {
					mName := m[1]
					params := splitSimpleArgs(m[2])
					ret := strings.TrimSpace(strings.TrimPrefix(strings.TrimSuffix(strings.TrimSpace(m[3]), ")"), "("))
					if idx := strings.IndexByte(ret, ','); idx >= 0 {
						ret = strings.TrimSpace(ret[:idx])
					}
					if ret == "error" {
						ret = ""
					}
					mMap[mName] = methodSig{
						totalParamsWithCtx: len(params) + 1,
						primaryReturn:      ret,
					}
				}
				portMethods["ports."+portName] = mMap
			}
		}
	}
	indexStoresAndSQL(proj.Components)
	indexStoresAndSQL(proj.Features)

	for _, comp := range proj.Components {
		outType := "ports." + comp.Name + "Output"
		portMethods["ports."+comp.Name+"Component"] = map[string]methodSig{
			"Execute": {totalParamsWithCtx: 2, primaryReturn: outType},
		}
		if comp.Contract != nil && comp.Contract.OutputType == "" {
			cOutMap := make(map[string]string, len(comp.Contract.Output))
			var cOutOrder []string
			for _, f := range comp.Contract.Output {
				cOutMap[f.Name] = f.Type
				cOutOrder = append(cOutOrder, f.Name)
			}
			env.StructFields[outType] = cOutMap
			env.StructOrder[outType] = cOutOrder
		}
	}

	// Built-in welsiprt port methods
	portMethods["welsiprt.EventBus"] = map[string]methodSig{
		"Publish": {totalParamsWithCtx: 3},
	}
	portMethods["welsiprt.CacheStore"] = map[string]methodSig{
		"Get": {totalParamsWithCtx: 2},
		"Set": {totalParamsWithCtx: 4},
	}

	// 4. Bind injected variables in rawUseCase to their CtxFuncs and FuncReturns
	_, deps := sugar.ExtractInjects(rawUseCase, 1)
	for _, dep := range deps {
		if methods, ok := portMethods[dep.Type]; ok {
			for mName, sig := range methods {
				callName := dep.VarName + "." + mName
				env.CtxFuncs[callName] = sig.totalParamsWithCtx
				if sig.primaryReturn != "" {
					env.FuncReturns[callName] = sig.primaryReturn
				}
			}
		}
	}

	return env
}

func splitSimpleArgs(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
