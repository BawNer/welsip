package lsp

import (
	"fmt"
	"go/parser"
	"go/scanner"
	"go/token"
	"strings"

	"github.com/BawNer/welsip/pkg/compiler"
	"github.com/BawNer/welsip/pkg/ir"
	"github.com/BawNer/welsip/pkg/sfc"
	"github.com/BawNer/welsip/pkg/sugar"
)

// VirtualDoc represents a .wsp file projected into a virtual Go buffer
// with bidirectional 0-based line maps (Volar approach).
type VirtualDoc struct {
	GoCode      string
	WelsipToGo    map[int]int
	GoToWelsip    map[int]int
	Diagnostics []Diagnostic
}

// MapGoLineToWelsip translates a 0-based Go buffer line back to a 0-based .wsp line.
func (v *VirtualDoc) MapGoLineToWelsip(goLine int) int {
	if v == nil {
		return goLine
	}
	if l, ok := v.GoToWelsip[goLine]; ok {
		return l
	}
	for l := goLine; l >= 0; l-- {
		if gl, ok := v.GoToWelsip[l]; ok {
			return gl
		}
	}
	return 0
}

// MapWelsipLineToGo translates a 0-based .wsp line to a 0-based virtual Go line.
func (v *VirtualDoc) MapWelsipLineToGo(welsipLine int) int {
	if v == nil {
		return welsipLine
	}
	if l, ok := v.WelsipToGo[welsipLine]; ok {
		return l
	}
	return 0
}

// ProjectToGo projects a .wsp SFC into a virtual Go file and parses it with go/parser
// to surface Go syntax diagnostics mapped back to .wsp lines.
func ProjectToGo(uri, content string) (*VirtualDoc, error) {
	fileName := uriToPath(uri)
	doc, err := sfc.Parse(fileName, content)
	if err != nil {
		return nil, err
	}

	v := &VirtualDoc{
		WelsipToGo: make(map[int]int),
		GoToWelsip: make(map[int]int),
	}

	var b strings.Builder
	goLine := 0
	writeLine := func(line string, welsipOneBased int) {
		b.WriteString(line)
		b.WriteByte('\n')
		if welsipOneBased > 0 {
			g0 := welsipOneBased - 1
			v.GoToWelsip[goLine] = g0
			if _, exists := v.WelsipToGo[g0]; !exists {
				v.WelsipToGo[g0] = goLine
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
				impSet["github.com/BawNer/welsip/runtime/welsiprt"] = struct{}{}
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
				welsipLine := v.MapGoLineToWelsip(e.Pos.Line - 1) + 1
				v.Diagnostics = append(v.Diagnostics, Diagnostic{
					Range:    lineRange(content, welsipLine),
					Severity: 1,
					Source:   "welsip-go",
					Message:  e.Msg,
				})
			}
		}
	}

	return v, nil
}
