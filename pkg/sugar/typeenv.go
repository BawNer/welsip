package sugar

import (
	"regexp"
	"strings"
)

var assignCallRe = regexp.MustCompile(`(?m)^\s*([A-Za-z_][A-Za-z0-9_]*)\s*:=\s*([A-Za-z_][A-Za-z0-9_.]*)\s*\(`)

// TypeEnv provides lightweight type and signature metadata for type-aware Go+ sugar passes.
type TypeEnv struct {
	CtxFuncs     map[string]int               // callable -> total param count when param 0 is context.Context
	StructFields map[string]map[string]string // struct name -> field name -> field type
	StructOrder  map[string][]string          // struct name -> ordered field names
	VarTypes     map[string]string            // variable name -> type name
	FuncReturns  map[string]string            // callable -> primary return type
}

// NewTypeEnv creates an initialized TypeEnv.
func NewTypeEnv() *TypeEnv {
	return &TypeEnv{
		CtxFuncs:     make(map[string]int),
		StructFields: make(map[string]map[string]string),
		StructOrder:  make(map[string][]string),
		VarTypes:     make(map[string]string),
		FuncReturns:  make(map[string]string),
	}
}

// ScanLocalVars inspects simple `v := callee(...)` bindings in src to supplement VarTypes.
func (e *TypeEnv) ScanLocalVars(src string) map[string]string {
	vars := make(map[string]string, len(e.VarTypes))
	for k, v := range e.VarTypes {
		vars[k] = v
	}
	for _, m := range assignCallRe.FindAllStringSubmatch(src, -1) {
		varName := m[1]
		callee := m[2]
		if retType, ok := e.FuncReturns[callee]; ok {
			vars[varName] = retType
		}
	}
	return vars
}

// ResolveExprType resolves an identifier or `a.B.C` field expression to its Go type string.
func (e *TypeEnv) ResolveExprType(expr string, localVars map[string]string) (string, bool) {
	if e == nil {
		return "", false
	}
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return "", false
	}
	parts := strings.Split(expr, ".")
	curType, ok := localVars[parts[0]]
	if !ok {
		curType, ok = e.VarTypes[parts[0]]
		if !ok {
			return "", false
		}
	}
	for _, fld := range parts[1:] {
		base := strings.TrimPrefix(curType, "*")
		fMap := e.lookupFields(base)
		if fMap == nil {
			return "", false
		}
		nextType, exists := fMap[fld]
		if !exists {
			return "", false
		}
		curType = nextType
	}
	return curType, true
}

// ResolveElemType resolves a slice expression (e.g. `in.Items`) to its element type.
func (e *TypeEnv) ResolveElemType(sliceExpr string, localVars map[string]string) (string, bool) {
	t, ok := e.ResolveExprType(sliceExpr, localVars)
	if !ok {
		return "", false
	}
	if strings.HasPrefix(t, "[]") {
		return strings.TrimPrefix(t, "[]"), true
	}
	return "", false
}

// InferArrowReturnType infers the return type of a `.map(param => body)` expression.
func (e *TypeEnv) InferArrowReturnType(param, body, elemType string, localVars map[string]string) (string, bool) {
	if e == nil || elemType == "" {
		return "", false
	}
	body = strings.TrimSpace(body)
	if body == param {
		return elemType, true
	}
	if strings.HasPrefix(body, param+".") {
		subVars := make(map[string]string, len(localVars)+1)
		for k, v := range localVars {
			subVars[k] = v
		}
		subVars[param] = elemType
		return e.ResolveExprType(body, subVars)
	}
	if strings.HasPrefix(body, `"`) || strings.HasPrefix(body, "`") {
		return "string", true
	}
	if body == "true" || body == "false" {
		return "bool", true
	}
	return "", false
}

func (e *TypeEnv) lookupFields(typeName string) map[string]string {
	if f, ok := e.StructFields[typeName]; ok {
		return f
	}
	short := strings.TrimPrefix(typeName, "domain.")
	if f, ok := e.StructFields[short]; ok {
		return f
	}
	if f, ok := e.StructFields["domain."+short]; ok {
		return f
	}
	return nil
}

func (e *TypeEnv) lookupFieldOrder(typeName string) []string {
	if o, ok := e.StructOrder[typeName]; ok {
		return o
	}
	short := strings.TrimPrefix(typeName, "domain.")
	if o, ok := e.StructOrder[short]; ok {
		return o
	}
	if o, ok := e.StructOrder["domain."+short]; ok {
		return o
	}
	return nil
}
