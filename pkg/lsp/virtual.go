package lsp

import (
	"fmt"
	"go/parser"
	"go/scanner"
	"go/token"
	"strings"

	"github.com/BawNer/gwan/pkg/compiler"
	"github.com/BawNer/gwan/pkg/ir"
	"github.com/BawNer/gwan/pkg/sfc"
	"github.com/BawNer/gwan/pkg/sugar"
)

// VirtualDoc represents a .gwan file projected into a virtual Go buffer
// with bidirectional 0-based line maps (Volar approach).
type VirtualDoc struct {
	GoCode      string
	GwanToGo    map[int]int
	GoToGwan    map[int]int
	Diagnostics []Diagnostic
}

// MapGoLineToGwan translates a 0-based Go buffer line back to a 0-based .gwan line.
func (v *VirtualDoc) MapGoLineToGwan(goLine int) int {
	if v == nil {
		return goLine
	}
	if l, ok := v.GoToGwan[goLine]; ok {
		return l
	}
	for l := goLine; l >= 0; l-- {
		if gl, ok := v.GoToGwan[l]; ok {
			return gl
		}
	}
	return 0
}

// MapGwanLineToGo translates a 0-based .gwan line to a 0-based virtual Go line.
func (v *VirtualDoc) MapGwanLineToGo(gwanLine int) int {
	if v == nil {
		return gwanLine
	}
	if l, ok := v.GwanToGo[gwanLine]; ok {
		return l
	}
	return 0
}

// ProjectToGo projects a .gwan SFC into a virtual Go file and parses it with go/parser
// to surface Go syntax diagnostics mapped back to .gwan lines.
func ProjectToGo(uri, content string) (*VirtualDoc, error) {
	fileName := uriToPath(uri)
	doc, err := sfc.Parse(fileName, content)
	if err != nil {
		return nil, err
	}

	v := &VirtualDoc{
		GwanToGo: make(map[int]int),
		GoToGwan: make(map[int]int),
	}

	var b strings.Builder
	goLine := 0
	writeLine := func(line string, gwanOneBased int) {
		b.WriteString(line)
		b.WriteByte('\n')
		if gwanOneBased > 0 {
			g0 := gwanOneBased - 1
			v.GoToGwan[goLine] = g0
			if _, exists := v.GwanToGo[g0]; !exists {
				v.GwanToGo[g0] = goLine
			}
		}
		goLine++
	}

	writeLine("package virtual", 0)
	writeLine("", 0)

	impSet := map[string]struct{}{"context": {}}
	var bodyOps []func()

	for _, blk := range doc.Blocks {
		blk := blk
		switch blk.Type {
		case "entity":
			ent, err := ir.ParseEntity(fileName, blk)
			if err != nil {
				continue
			}
			for _, imp := range ent.Imports {
				impSet[imp] = struct{}{}
			}
			bodyOps = append(bodyOps, func() {
				writeLine(fmt.Sprintf("type %s struct {", ent.Name), ent.Line)
				for _, f := range ent.Fields {
					writeLine(fmt.Sprintf("\t%s %s", f.Name, f.Type), f.Line)
				}
				writeLine("}", ent.Line)
			})
		case "contract":
			ct, err := ir.ParseContract(fileName, blk)
			if err != nil {
				continue
			}
			for _, imp := range ct.Imports {
				impSet[imp] = struct{}{}
			}
			bodyOps = append(bodyOps, func() {
				writeLine("type Input struct {", blk.TagLine)
				for _, f := range ct.Input {
					writeLine(fmt.Sprintf("\t%s %s", f.Name, f.Type), f.Line)
				}
				writeLine("}", blk.TagLine)
				writeLine("type Output struct {", blk.TagLine)
				for _, f := range ct.Output {
					writeLine(fmt.Sprintf("\t%s %s", f.Name, f.Type), f.Line)
				}
				writeLine("}", blk.TagLine)
			})
		case "domain", "usecase", "test":
			cleaned, imps := compiler.ExtractImports(blk.Content)
			for _, imp := range imps {
				impSet[imp] = struct{}{}
			}
			if blk.Type == "test" {
				impSet["testing"] = struct{}{}
			}
			res, err := sugar.Transform(cleaned, fileName, blk.StartLine)
			if err != nil {
				continue
			}
			if res.UsesFmt {
				impSet["fmt"] = struct{}{}
			}
			if res.UsesRuntime {
				impSet["github.com/BawNer/gwan/runtime/gwanrt"] = struct{}{}
			}
			code := res.Code
			startLine := blk.StartLine
			bodyOps = append(bodyOps, func() {
				for idx, l := range strings.Split(code, "\n") {
					writeLine(l, startLine+idx)
				}
			})
		}
	}

	writeLine("import (", 0)
	for imp := range impSet {
		writeLine(fmt.Sprintf("\t%q", imp), 0)
	}
	writeLine(")", 0)
	writeLine("", 0)
	for _, op := range bodyOps {
		op()
	}

	v.GoCode = b.String()

	fset := token.NewFileSet()
	if _, parseErr := parser.ParseFile(fset, fileName+".go", v.GoCode, parser.AllErrors); parseErr != nil {
		if el, ok := parseErr.(scanner.ErrorList); ok {
			for _, e := range el {
				gwanLine := v.MapGoLineToGwan(e.Pos.Line - 1) + 1
				v.Diagnostics = append(v.Diagnostics, Diagnostic{
					Range:    lineRange(content, gwanLine),
					Severity: 1,
					Source:   "gwan-go",
					Message:  e.Msg,
				})
			}
		}
	}

	return v, nil
}
