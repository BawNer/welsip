package sugar

import (
	"fmt"
	"strings"
)

// DesugarTryOp transforms trailing `?` error-propagation statements:
//   - `x := expr?` -> `_v, _err := expr; if _err != nil { return <zeros>, fmt.Errorf(...) }; x := _v`
//   - `x, y := expr?` -> `_v0, _v1, _err := expr; if ...; x, y := _v0, _v1`
//   - `expr?` (standalone) -> `if _err := expr; _err != nil { ... }` (or `_, _err := expr` for Await)
func DesugarTryOp(src, fileLabel string, startLine int) (string, bool, error) {
	usesFmt := false
	counter := 0

	for {
		qIdx := findSingleTryOp(src)
		if qIdx < 0 {
			break
		}
		usesFmt = true

		// Identify the statement line containing `?`
		stmtStart := strings.LastIndexByte(src[:qIdx], '\n') + 1
		stmtEnd := qIdx + 1
		for stmtEnd < len(src) && (src[stmtEnd] == ' ' || src[stmtEnd] == '\t') {
			stmtEnd++
		}
		if nl := strings.IndexByte(src[stmtEnd:], '\n'); nl >= 0 {
			stmtEnd += nl
		} else {
			stmtEnd = len(src)
		}

		lineOffset := strings.Count(src[:qIdx], "\n")
		lineNum := startLine + lineOffset
		rawStmt := src[stmtStart:qIdx]
		indent := leadingIndent(rawStmt)
		trimmed := strings.TrimSpace(rawStmt)

		retTypes := findEnclosingReturnTypes(src, stmtStart)
		errVar := fmt.Sprintf("_err%d", counter)

		var out strings.Builder
		if lhs, rhs, op, ok := splitAssignment(trimmed); ok {
			lhsVars := splitTopLevelArgs(lhs)
			tmpVars := make([]string, len(lhsVars))
			for k := range lhsVars {
				tmpVars[k] = fmt.Sprintf("_t%d_%d", counter, k)
			}
			out.WriteString(fmt.Sprintf("%s%s, %s := %s\n", indent, strings.Join(tmpVars, ", "), errVar, rhs))
			out.WriteString(fmt.Sprintf("%sif %s != nil {\n", indent, errVar))
			out.WriteString(emitErrorReturn(indent+"\t", retTypes, errVar, fileLabel, lineNum, counter))
			out.WriteString(fmt.Sprintf("%s}\n", indent))
			out.WriteString(fmt.Sprintf("%s%s %s %s", indent, lhs, op, strings.Join(tmpVars, ", ")))
		} else if strings.HasPrefix(trimmed, "return ") {
			rhs := strings.TrimSpace(strings.TrimPrefix(trimmed, "return"))
			vVar := fmt.Sprintf("_t%d_0", counter)
			out.WriteString(fmt.Sprintf("%s%s, %s := %s\n", indent, vVar, errVar, rhs))
			out.WriteString(fmt.Sprintf("%sif %s != nil {\n", indent, errVar))
			out.WriteString(emitErrorReturn(indent+"\t", retTypes, errVar, fileLabel, lineNum, counter))
			out.WriteString(fmt.Sprintf("%s}\n", indent))
			out.WriteString(fmt.Sprintf("%sreturn %s, nil", indent, vVar))
		} else {
			// Standalone call `orders.Save(order)?` or `fut.Await(ctx)?`
			if strings.Contains(trimmed, ".Await(") {
				out.WriteString(fmt.Sprintf("%s_, %s := %s\n", indent, errVar, trimmed))
				out.WriteString(fmt.Sprintf("%sif %s != nil {\n", indent, errVar))
				out.WriteString(emitErrorReturn(indent+"\t", retTypes, errVar, fileLabel, lineNum, counter))
				out.WriteString(fmt.Sprintf("%s}", indent))
			} else {
				out.WriteString(fmt.Sprintf("%sif %s := %s; %s != nil {\n", indent, errVar, trimmed, errVar))
				out.WriteString(emitErrorReturn(indent+"\t", retTypes, errVar, fileLabel, lineNum, counter))
				out.WriteString(fmt.Sprintf("%s}", indent))
			}
		}

		src = src[:stmtStart] + out.String() + src[stmtEnd:]
		counter++
	}

	return src, usesFmt, nil
}

func findSingleTryOp(src string) int {
	i := 0
	for i < len(src) {
		if next, ok := skipStringOrComment(src, i); ok {
			i = next
			continue
		}
		if src[i] == '?' {
			// Ignore `??`
			if i+1 < len(src) && src[i+1] == '?' {
				i += 2
				continue
			}
			return i
		}
		i++
	}
	return -1
}

func splitAssignment(stmt string) (lhs, rhs, op string, ok bool) {
	depth := 0
	for i := 0; i < len(stmt); i++ {
		if next, sk := skipStringOrComment(stmt, i); sk {
			i = next - 1
			continue
		}
		switch stmt[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ':':
			if depth == 0 && i+1 < len(stmt) && stmt[i+1] == '=' {
				return strings.TrimSpace(stmt[:i]), strings.TrimSpace(stmt[i+2:]), ":=", true
			}
		case '=':
			if depth == 0 {
				prev := byte(0)
				next := byte(0)
				if i > 0 {
					prev = stmt[i-1]
				}
				if i+1 < len(stmt) {
					next = stmt[i+1]
				}
				if prev != '!' && prev != '<' && prev != '>' && prev != '=' && next != '=' && next != '>' {
					return strings.TrimSpace(stmt[:i]), strings.TrimSpace(stmt[i+1:]), "=", true
				}
			}
		}
	}
	return "", "", "", false
}

// findEnclosingReturnTypes finds the return types of the innermost enclosing `func` containing pos.
func findEnclosingReturnTypes(src string, pos int) []string {
	// Walk backward looking for `func` whose `{ ... }` encloses pos.
	search := src[:pos]
	idx := len(search)
	for {
		fIdx := strings.LastIndex(search[:idx], "func")
		if fIdx < 0 {
			return []string{"error"}
		}
		// Ensure `func` is a keyword
		if (fIdx > 0 && isIdentChar(search[fIdx-1])) || (fIdx+4 < len(search) && isIdentChar(search[fIdx+4])) {
			idx = fIdx
			continue
		}
		// Find parameter `(...)`
		pOpen := strings.IndexByte(src[fIdx:], '(')
		if pOpen < 0 {
			idx = fIdx
			continue
		}
		pClose, ok := findMatchingDelim(src, fIdx+pOpen)
		if !ok {
			idx = fIdx
			continue
		}
		// Find body `{`
		braceIdx := -1
		for k := pClose + 1; k < len(src); k++ {
			if src[k] == '{' {
				braceIdx = k
				break
			}
			if src[k] == '\n' {
				break
			}
		}
		if braceIdx < 0 {
			idx = fIdx
			continue
		}
		braceClose, okB := findMatchingDelim(src, braceIdx)
		if okB && braceIdx < pos && pos < braceClose {
			retSig := strings.TrimSpace(src[pClose+1 : braceIdx])
			return parseReturnTypes(retSig)
		}
		idx = fIdx
	}
}

func parseReturnTypes(retSig string) []string {
	retSig = strings.TrimSpace(retSig)
	if retSig == "" {
		return nil
	}
	if strings.HasPrefix(retSig, "(") && strings.HasSuffix(retSig, ")") {
		inner := strings.TrimSpace(retSig[1 : len(retSig)-1])
		parts := splitTopLevelArgs(inner)
		var types []string
		for _, p := range parts {
			fields := strings.Fields(p)
			if len(fields) == 1 {
				types = append(types, fields[0])
			} else if len(fields) >= 2 {
				// Named return `(out Output, err error)` -> take type part
				// Handle `(a, b int, err error)`: if last token is type, take it
				types = append(types, strings.Join(fields[1:], " "))
			}
		}
		// Fix multi-name grouped params like `(a, b int)`
		return expandGroupedReturnTypes(parts)
	}
	return []string{retSig}
}

func expandGroupedReturnTypes(parts []string) []string {
	// If any part has no spaces and a subsequent part has spaces, it shares the next type (Go syntax).
	// Most common: `(Output, error)` where neither has names, or `(out Output, err error)`.
	hasNamed := false
	for _, p := range parts {
		if len(strings.Fields(p)) >= 2 {
			hasNamed = true
			break
		}
	}
	if !hasNamed {
		return parts
	}
	// Resolve right-to-left types for named returns
	res := make([]string, len(parts))
	lastType := ""
	for i := len(parts) - 1; i >= 0; i-- {
		fields := strings.Fields(parts[i])
		if len(fields) >= 2 {
			lastType = strings.Join(fields[1:], " ")
			res[i] = lastType
		} else {
			res[i] = lastType
		}
	}
	return res
}

func emitErrorReturn(indent string, retTypes []string, errVar, fileLabel string, lineNum, counter int) string {
	wrapped := fmt.Sprintf(`fmt.Errorf("%s:%d: %%w", %s)`, fileLabel, lineNum, errVar)
	if len(retTypes) == 0 {
		return fmt.Sprintf("%s_ = %s\n%sreturn\n", indent, errVar, indent)
	}
	if len(retTypes) == 1 {
		if retTypes[0] == "error" {
			return fmt.Sprintf("%sreturn %s\n", indent, wrapped)
		}
		return fmt.Sprintf("%svar _z%d %s\n%sreturn _z%d\n", indent, counter, retTypes[0], indent, counter)
	}
	var decls strings.Builder
	var vals []string
	for k, rt := range retTypes {
		if k == len(retTypes)-1 && rt == "error" {
			vals = append(vals, wrapped)
			continue
		}
		zName := fmt.Sprintf("_z%d_%d", counter, k)
		decls.WriteString(fmt.Sprintf("%svar %s %s\n", indent, zName, rt))
		vals = append(vals, zName)
	}
	return decls.String() + fmt.Sprintf("%sreturn %s\n", indent, strings.Join(vals, ", "))
}
