package sugar

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/BawNer/welsip/pkg/ir"
)

var decLineRe = regexp.MustCompile(`^(\s*)@([A-Za-z_][A-Za-z0-9_]*)(?:\(([^)]*)\))?\s*(?://.*)?$`)

// ExtractDecorators extracts @tx, @trace("..."), @retry(3) lines immediately preceding
// a func / async func declaration and replaces them with comments to preserve line numbers.
func ExtractDecorators(src string, startLine int) (string, []ir.Decorator) {
	lines := strings.Split(src, "\n")
	var decs []ir.Decorator

	for i, line := range lines {
		m := decLineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		// Only treat as function decorator if followed (skipping other decorators/blank lines) by func or async func
		if !followedByFunc(lines, i+1) {
			continue
		}
		arg := strings.TrimSpace(m[3])
		if len(arg) >= 2 && ((arg[0] == '"' && arg[len(arg)-1] == '"') || (arg[0] == '\'' && arg[len(arg)-1] == '\'')) {
			if unq, err := strconv.Unquote(arg); err == nil {
				arg = unq
			} else {
				arg = arg[1 : len(arg)-1]
			}
		}
		decs = append(decs, ir.Decorator{
			Name: m[2],
			Arg:  arg,
			Line: startLine + i,
		})
		lines[i] = m[1] + "// welsip:decorator @" + m[2]
	}

	return strings.Join(lines, "\n"), decs
}

func followedByFunc(lines []string, idx int) bool {
	for i := idx; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "//") {
			continue
		}
		if decLineRe.MatchString(lines[i]) {
			continue
		}
		return strings.HasPrefix(trimmed, "func ") || strings.HasPrefix(trimmed, "async func ")
	}
	return false
}
