package sugar

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	asyncFuncRe = regexp.MustCompile(`\basync\s+func\s+([A-Za-z_][A-Za-z0-9_]*)\s*\(`)
)

// DesugarAsync transforms:
//  1. `async func Name(params)` -> `func Name(ctx context.Context, params)` (when ctx not already first)
//  2. `lhs := await.all(call1, call2)?` -> welsiprt.NewGroup(ctx) + GroupN + Wait + Slot.Val()
//  3. `async fn(args...)` -> `welsiprt.AsyncN(ctx, fn, args...)`
//  4. `await expr` -> `expr.Await(ctx)`
func DesugarAsync(src, fileLabel string, startLine int) (out string, usesRuntime bool, usesFmt bool, err error) {
	// 1. async func Name(...)
	src = rewriteAsyncFunc(src)

	// 2. await.all(...)
	var rt1, fmt1 bool
	src, rt1, fmt1, err = rewriteAwaitAll(src, fileLabel, startLine)
	if err != nil {
		return "", false, false, err
	}
	usesRuntime = usesRuntime || rt1
	usesFmt = usesFmt || fmt1

	// 3. async call(...) expressions
	var rt2 bool
	src, rt2, err = rewriteAsyncCalls(src)
	if err != nil {
		return "", false, false, err
	}
	usesRuntime = usesRuntime || rt2

	// 4. await <expr>
	src = rewriteAwaitExpr(src)

	return src, usesRuntime, usesFmt, nil
}

func rewriteAsyncFunc(src string) string {
	var b strings.Builder
	i := 0
	for i < len(src) {
		if next, ok := skipStringOrComment(src, i); ok {
			b.WriteString(src[i:next])
			i = next
			continue
		}
		loc := asyncFuncRe.FindStringSubmatchIndex(src[i:])
		if loc != nil && loc[0] == 0 {
			funcName := src[i+loc[2] : i+loc[3]]
			openParen := i + loc[1] - 1
			closeParen, ok := findMatchingDelim(src, openParen)
			if ok {
				params := strings.TrimSpace(src[openParen+1 : closeParen])
				b.WriteString("func ")
				b.WriteString(funcName)
				b.WriteByte('(')
				if params == "" {
					b.WriteString("ctx context.Context")
				} else if hasLeadingContextParam(params) {
					b.WriteString(params)
				} else {
					b.WriteString("ctx context.Context, ")
					b.WriteString(params)
				}
				b.WriteByte(')')
				i = closeParen + 1
				continue
			}
		}
		b.WriteByte(src[i])
		i++
	}
	return b.String()
}

func hasLeadingContextParam(params string) bool {
	first := splitTopLevelArgs(params)
	if len(first) == 0 {
		return false
	}
	return strings.Contains(first[0], "context.Context")
}

func rewriteAwaitAll(src, fileLabel string, startLine int) (string, bool, bool, error) {
	lines := strings.Split(src, "\n")
	usesRT := false
	usesFmt := false
	counter := 0

	// We may need multiple lines joined cleanly while tracking enclosing func signature for '?'
	joined := strings.Join(lines, "\n")
	for {
		idx := findKeywordOutsideStrings(joined, "await.all")
		if idx < 0 {
			break
		}
		// Find '(' after await.all
		j := idx + len("await.all")
		for j < len(joined) && (joined[j] == ' ' || joined[j] == '\t' || joined[j] == '\n') {
			j++
		}
		if j >= len(joined) || joined[j] != '(' {
			return "", false, false, fmt.Errorf("%s: expected '(' after await.all", fileLabel)
		}
		closeIdx, ok := findMatchingDelim(joined, j)
		if !ok {
			return "", false, false, fmt.Errorf("%s: unclosed await.all(...)", fileLabel)
		}

		// Find line boundaries enclosing this await.all(...)
		stmtStart := strings.LastIndexByte(joined[:idx], '\n') + 1
		afterClose := closeIdx + 1
		for afterClose < len(joined) && (joined[afterClose] == ' ' || joined[afterClose] == '\t') {
			afterClose++
		}
		hasTry := false
		if afterClose < len(joined) && joined[afterClose] == '?' {
			hasTry = true
			afterClose++
		}
		stmtEnd := afterClose
		if nl := strings.IndexByte(joined[afterClose:], '\n'); nl >= 0 {
			stmtEnd = afterClose + nl
		} else {
			stmtEnd = len(joined)
		}

		prefix := joined[stmtStart:idx]
		indent := leadingIndent(prefix)

		// Extract LHS if `a, b :=` or `a, b =`
		lhs := ""
		op := ":="
		if p := strings.LastIndex(prefix, ":="); p >= 0 {
			lhs = strings.TrimSpace(prefix[:p])
			op = ":="
		} else if p := strings.LastIndex(prefix, "="); p >= 0 {
			lhs = strings.TrimSpace(prefix[:p])
			op = "="
		}

		rawArgs := joined[j+1 : closeIdx]
		calls := splitTopLevelArgs(rawArgs)
		if len(calls) == 0 {
			return "", false, false, fmt.Errorf("%s: await.all requires at least one call", fileLabel)
		}

		lineOffset := strings.Count(joined[:idx], "\n")
		lineNum := startLine + lineOffset

		gVar := fmt.Sprintf("_g%d", counter)
		gErrVar := fmt.Sprintf("_gerr%d", counter)
		var slotVars []string
		var block strings.Builder

		block.WriteString(fmt.Sprintf("%s%s := welsiprt.NewGroup(ctx)\n", indent, gVar))
		for k, call := range calls {
			sVar := fmt.Sprintf("_s%d_%d", counter, k)
			slotVars = append(slotVars, sVar)
			groupExpr, err := buildGroupCall(gVar, call, fileLabel, lineNum)
			if err != nil {
				return "", false, false, err
			}
			block.WriteString(fmt.Sprintf("%s%s := %s\n", indent, sVar, groupExpr))
		}

		retTypes := findEnclosingReturnTypes(joined, stmtStart)
		if hasTry {
			usesFmt = true
			block.WriteString(fmt.Sprintf("%sif %s := %s.Wait(); %s != nil {\n", indent, gErrVar, gVar, gErrVar))
			block.WriteString(emitErrorReturn(indent+"\t", retTypes, gErrVar, fileLabel, lineNum, counter))
			block.WriteString(fmt.Sprintf("%s}\n", indent))
			if lhs != "" {
				vals := make([]string, len(slotVars))
				for k, sv := range slotVars {
					vals[k] = sv + ".Val()"
				}
				block.WriteString(fmt.Sprintf("%s%s %s %s", indent, lhs, op, strings.Join(vals, ", ")))
			}
		} else {
			if lhs != "" {
				lhsParts := splitTopLevelArgs(lhs)
				if len(lhsParts) == len(slotVars)+1 {
					errTarget := lhsParts[len(lhsParts)-1]
					valTargets := strings.Join(lhsParts[:len(lhsParts)-1], ", ")
					block.WriteString(fmt.Sprintf("%s%s := %s.Wait()\n", indent, errTarget, gVar))
					vals := make([]string, len(slotVars))
					for k, sv := range slotVars {
						vals[k] = sv + ".Val()"
					}
					block.WriteString(fmt.Sprintf("%s%s %s %s", indent, valTargets, op, strings.Join(vals, ", ")))
				} else {
					block.WriteString(fmt.Sprintf("%s_ = %s.Wait()\n", indent, gVar))
					vals := make([]string, len(slotVars))
					for k, sv := range slotVars {
						vals[k] = sv + ".Val()"
					}
					block.WriteString(fmt.Sprintf("%s%s %s %s", indent, lhs, op, strings.Join(vals, ", ")))
				}
			} else {
				block.WriteString(fmt.Sprintf("%s_ = %s.Wait()", indent, gVar))
			}
		}

		joined = joined[:stmtStart] + block.String() + joined[stmtEnd:]
		counter++
		usesRT = true
	}
	return joined, usesRT, usesFmt, nil
}

func buildGroupCall(gVar, call, fileLabel string, lineNum int) (string, error) {
	callee, args, ok := splitCallExpr(strings.TrimSpace(call))
	if !ok {
		return "", fmt.Errorf("%s:%d: await.all arguments must be function calls, got %q", fileLabel, lineNum, call)
	}
	if len(args) > 4 {
		return "", fmt.Errorf("%s:%d: await.all supports up to 4 arguments per call (got %d)", fileLabel, lineNum, len(args))
	}
	// Replace bare `ctx` argument with group's cancellable context `g.Ctx()`.
	for i, a := range args {
		if strings.TrimSpace(a) == "ctx" {
			args[i] = gVar + ".Ctx()"
		}
	}
	if len(args) == 0 {
		return fmt.Sprintf("welsiprt.Group0(%s, %s)", gVar, callee), nil
	}
	return fmt.Sprintf("welsiprt.Group%d(%s, %s, %s)", len(args), gVar, callee, strings.Join(args, ", ")), nil
}

func rewriteAsyncCalls(src string) (string, bool, error) {
	var b strings.Builder
	usesRT := false
	i := 0
	for i < len(src) {
		if next, ok := skipStringOrComment(src, i); ok {
			b.WriteString(src[i:next])
			i = next
			continue
		}
		if matchKeywordAt(src, i, "async") {
			// Skip whitespace after async
			j := i + len("async")
			for j < len(src) && (src[j] == ' ' || src[j] == '\t') {
				j++
			}
			// Find the call expression `fn(args)` following async
			callEnd := findCallEnd(src, j)
			if callEnd > j {
				callText := strings.TrimSpace(src[j:callEnd])
				callee, args, ok := splitCallExpr(callText)
				if ok && len(args) <= 4 {
					usesRT = true
					if len(args) == 0 {
						b.WriteString(fmt.Sprintf("welsiprt.Async0(ctx, %s)", callee))
					} else {
						b.WriteString(fmt.Sprintf("welsiprt.Async%d(ctx, %s, %s)", len(args), callee, strings.Join(args, ", ")))
					}
					i = callEnd
					continue
				}
			}
		}
		b.WriteByte(src[i])
		i++
	}
	return b.String(), usesRT, nil
}

func rewriteAwaitExpr(src string) string {
	var b strings.Builder
	i := 0
	for i < len(src) {
		if next, ok := skipStringOrComment(src, i); ok {
			b.WriteString(src[i:next])
			i = next
			continue
		}
		if matchKeywordAt(src, i, "await") {
			j := i + len("await")
			if j < len(src) && src[j] == '.' {
				// Leave await.something if any
				b.WriteByte(src[i])
				i++
				continue
			}
			for j < len(src) && (src[j] == ' ' || src[j] == '\t') {
				j++
			}
			exprEnd := findAwaitOperandEnd(src, j)
			if exprEnd > j {
				operand := strings.TrimSpace(src[j:exprEnd])
				b.WriteString(operand)
				b.WriteString(".Await(ctx)")
				i = exprEnd
				continue
			}
		}
		b.WriteByte(src[i])
		i++
	}
	return b.String()
}

func findAwaitOperandEnd(src string, start int) int {
	i := start
	for i < len(src) {
		if next, ok := skipStringOrComment(src, i); ok {
			i = next
			continue
		}
		ch := src[i]
		if ch == '(' || ch == '[' || ch == '{' {
			closeIdx, ok := findMatchingDelim(src, i)
			if !ok {
				return i
			}
			i = closeIdx + 1
			continue
		}
		if isIdentChar(ch) || ch == '.' {
			i++
			continue
		}
		break
	}
	return i
}

func findCallEnd(src string, start int) int {
	i := start
	for i < len(src) {
		if next, ok := skipStringOrComment(src, i); ok {
			i = next
			continue
		}
		ch := src[i]
		if ch == '(' || ch == '[' || ch == '{' {
			closeIdx, ok := findMatchingDelim(src, i)
			if !ok {
				return start
			}
			i = closeIdx + 1
			if ch == '(' {
				// Look ahead if chained `.method(...)` or immediate `()` (e.g. func(){}() )
				k := i
				for k < len(src) && (src[k] == ' ' || src[k] == '\t') {
					k++
				}
				if k < len(src) && (src[k] == '.' || src[k] == '(') {
					i = k
					continue
				}
				return i
			}
			continue
		}
		if isIdentChar(ch) || ch == '.' || ch == ' ' || ch == '\t' || ch == '*' || ch == ',' {
			// Allow `func(a int) (int, error) { ... }()`
			if strings.HasPrefix(src[i:], "func") && (i == start || !isIdentChar(src[i-1])) {
				i += 4
				continue
			}
			if ch == ' ' || ch == '\t' || ch == '*' || ch == ',' {
				// Only valid inside func signature header before `{`
				i++
				continue
			}
			i++
			continue
		}
		break
	}
	return i
}

func splitCallExpr(call string) (callee string, args []string, ok bool) {
	call = strings.TrimSpace(call)
	if !strings.HasSuffix(call, ")") {
		return "", nil, false
	}
	// Walk backward from final ')' to find its matching '('
	depth := 1
	openIdx := -1
	for i := len(call) - 2; i >= 0; i-- {
		ch := call[i]
		if ch == ')' {
			depth++
		} else if ch == '(' {
			depth--
			if depth == 0 {
				openIdx = i
				break
			}
		}
	}
	if openIdx <= 0 {
		return "", nil, false
	}
	callee = strings.TrimSpace(call[:openIdx])
	args = splitTopLevelArgs(call[openIdx+1 : len(call)-1])
	return callee, args, true
}

func matchKeywordAt(src string, i int, kw string) bool {
	if !strings.HasPrefix(src[i:], kw) {
		return false
	}
	if i > 0 && isIdentChar(src[i-1]) {
		return false
	}
	end := i + len(kw)
	if end < len(src) && isIdentChar(src[end]) {
		return false
	}
	return true
}

func findKeywordOutsideStrings(src, kw string) int {
	i := 0
	for i < len(src) {
		if next, ok := skipStringOrComment(src, i); ok {
			i = next
			continue
		}
		if matchKeywordAt(src, i, kw) {
			return i
		}
		i++
	}
	return -1
}

func leadingIndent(line string) string {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	return line[:i]
}
