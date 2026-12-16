package sugar

import (
	"regexp"
	"strings"

	"github.com/BawNer/welsip/pkg/ir"
)

var injectRe = regexp.MustCompile(`^(\s*)([A-Za-z_][A-Za-z0-9_]*)\s*:=\s*inject\[([^\]]+)\]\(\s*\)\s*(?://.*)?$`)

// ExtractInjects extracts `name := inject[Type]()` DI macros from src and replaces them
// with comment placeholders so line numbers are preserved.
func ExtractInjects(src string, startLine int) (string, []ir.InjectedDep) {
	lines := strings.Split(src, "\n")
	var deps []ir.InjectedDep
	for i, line := range lines {
		m := injectRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		deps = append(deps, ir.InjectedDep{
			VarName: m[2],
			Type:    strings.TrimSpace(m[3]),
			Line:    startLine + i,
		})
		lines[i] = m[1] + "// welsip:inject " + m[2]
	}
	return strings.Join(lines, "\n"), deps
}
