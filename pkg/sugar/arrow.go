package sugar

import (
	"fmt"
	"strings"
)

// DesugarArrow transforms:
//  1. `<slice>.filter(x => cond)` -> zero-alloc `slice[:0:0]` loop
//  2. `<slice>.filter(x => cond).map([T])(x => expr)` -> fused single loop
//  3. `<slice>.reduce(init, (acc, x) => expr)` -> accumulator loop
//  4. `<slice>.map([OutType])(x => expr)` -> typed slice loop (infers OutType when TypeEnv available)
//  5. Standalone typed arrows `(a int, b int) int => a + b` -> `func(a int, b int) int { return a + b }`
func DesugarArrow(src string) (string, error) {
	return DesugarArrowWithEnv(src, nil)
}

// DesugarArrowWithEnv runs DesugarArrow using optional TypeEnv for untyped .map(...) inference.
func DesugarArrowWithEnv(src string, env *TypeEnv) (string, error) {
	var err error
	src, err = desugarSliceChains(src, env)
	if err != nil {
		return "", err
	}
	src = desugarTypedArrows(src)
	return src, nil
}

func desugarSliceChains(src string, env *TypeEnv) (string, error) {
	var localVars map[string]string
	if env != nil {
		localVars = env.ScanLocalVars(src)
	}
	counter := 0
	for {
		callIdx, kind := findNextSliceMethod(src)
		if callIdx < 0 {
			break
		}

		// Find receiver expression before `.filter`/`.reduce`/`.map`
		dotIdx := callIdx
		recvStart := scanLeftExpr(src, dotIdx)
		recvExpr := strings.TrimSpace(src[recvStart:dotIdx])
		if recvExpr == "" {
			return "", fmt.Errorf("missing receiver before %s", kind)
		}

		var typeParam string
		argStart := dotIdx + len(kind)
		if kind == ".map" {
			for argStart < len(src) && (src[argStart] == ' ' || src[argStart] == '\t') {
				argStart++
			}
			if argStart < len(src) && src[argStart] == '[' {
				closeBrack, ok := findMatchingDelim(src, argStart)
				if !ok {
					return "", fmt.Errorf("unclosed type parameter on .map[...]")
				}
				typeParam = strings.TrimSpace(src[argStart+1 : closeBrack])
				argStart = closeBrack + 1
			}
		}

		for argStart < len(src) && (src[argStart] == ' ' || src[argStart] == '\t') {
			argStart++
		}
		if argStart >= len(src) || src[argStart] != '(' {
			return "", fmt.Errorf("expected '(' after %s", kind)
		}
		closeParen, ok := findMatchingDelim(src, argStart)
		if !ok {
			return "", fmt.Errorf("unclosed %s(...)", kind)
		}

		inner := src[argStart+1 : closeParen]
		args := splitTopLevelArgs(inner)

		// Find start of current statement line to hoist loop before it
		stmtStart := strings.LastIndexByte(src[:recvStart], '\n') + 1
		indent := leadingIndent(src[stmtStart:recvStart])

		var hoisted strings.Builder
		var resultVar string
		finalEnd := closeParen + 1

		switch kind {
		case ".filter":
			if len(args) != 1 {
				return "", fmt.Errorf(".filter expects 1 arrow argument, got %d", len(args))
			}
			params, body, ok := parseArrow(args[0])
			if !ok || len(params) != 1 {
				return "", fmt.Errorf(".filter expects `x => cond`, got %q", args[0])
			}

			// Check for immediate chained `.map([T])(y => expr)` to fuse into a single loop
			if mapType, mapParam, mapBody, mapEnd, fused := tryParseChainedMap(src, finalEnd, recvExpr, env, localVars); fused {
				sVar := fmt.Sprintf("_fmSrc%d", counter)
				outVar := fmt.Sprintf("_fmOut%d", counter)
				hoisted.WriteString(fmt.Sprintf("%s%s := %s\n", indent, sVar, recvExpr))
				hoisted.WriteString(fmt.Sprintf("%s%s := make([]%s, 0, len(%s))\n", indent, outVar, mapType, sVar))
				hoisted.WriteString(fmt.Sprintf("%sfor _, %s := range %s {\n", indent, params[0], sVar))
				hoisted.WriteString(fmt.Sprintf("%s\tif %s {\n", indent, body))
				if mapParam != params[0] {
					hoisted.WriteString(fmt.Sprintf("%s\t\t%s := %s\n%s\t\t_ = %s\n", indent, mapParam, params[0], indent, mapParam))
				}
				hoisted.WriteString(fmt.Sprintf("%s\t\t%s = append(%s, %s)\n", indent, outVar, outVar, mapBody))
				hoisted.WriteString(fmt.Sprintf("%s\t}\n", indent))
				hoisted.WriteString(fmt.Sprintf("%s}\n", indent))
				resultVar = outVar
				finalEnd = mapEnd
				break
			}

			// Check for immediate chained `.reduce(init, (acc, y) => expr)` to fuse without intermediate slice alloc
			if initExpr, accParam, itemParam, redBody, redEnd, fused := tryParseChainedReduce(src, finalEnd); fused {
				accVar := fmt.Sprintf("_frAcc%d", counter)
				hoisted.WriteString(fmt.Sprintf("%s%s := %s\n", indent, accVar, initExpr))
				hoisted.WriteString(fmt.Sprintf("%sfor _, %s := range %s {\n", indent, params[0], recvExpr))
				hoisted.WriteString(fmt.Sprintf("%s\tif %s {\n", indent, body))
				if itemParam != params[0] {
					hoisted.WriteString(fmt.Sprintf("%s\t\t%s := %s\n%s\t\t_ = %s\n", indent, itemParam, params[0], indent, itemParam))
				}
				hoisted.WriteString(fmt.Sprintf("%s\t\t%s := %s\n%s\t\t_ = %s\n", indent, accParam, accVar, indent, accParam))
				hoisted.WriteString(fmt.Sprintf("%s\t\t%s = %s\n", indent, accVar, redBody))
				hoisted.WriteString(fmt.Sprintf("%s\t}\n", indent))
				hoisted.WriteString(fmt.Sprintf("%s}\n", indent))
				resultVar = accVar
				finalEnd = redEnd
				break
			}

			sVar := fmt.Sprintf("_fSrc%d", counter)
			outVar := fmt.Sprintf("_fOut%d", counter)
			hoisted.WriteString(fmt.Sprintf("%s%s := %s\n", indent, sVar, recvExpr))
			hoisted.WriteString(fmt.Sprintf("%s%s := %s[:0:0]\n", indent, outVar, sVar))
			hoisted.WriteString(fmt.Sprintf("%sfor _, %s := range %s {\n", indent, params[0], sVar))
			hoisted.WriteString(fmt.Sprintf("%s\tif %s {\n", indent, body))
			hoisted.WriteString(fmt.Sprintf("%s\t\t%s = append(%s, %s)\n", indent, outVar, outVar, params[0]))
			hoisted.WriteString(fmt.Sprintf("%s\t}\n", indent))
			hoisted.WriteString(fmt.Sprintf("%s}\n", indent))
			resultVar = outVar

		case ".reduce":
			if len(args) != 2 {
				return "", fmt.Errorf(".reduce expects 2 arguments (init, (acc, x) => expr), got %d", len(args))
			}
			initExpr := args[0]
			params, body, ok := parseArrow(args[1])
			if !ok || len(params) != 2 {
				return "", fmt.Errorf(".reduce expects `(acc, x) => expr`, got %q", args[1])
			}
			accParam, itemParam := params[0], params[1]
			accVar := fmt.Sprintf("_rAcc%d", counter)
			hoisted.WriteString(fmt.Sprintf("%s%s := %s\n", indent, accVar, initExpr))
			hoisted.WriteString(fmt.Sprintf("%sfor _, %s := range %s {\n", indent, itemParam, recvExpr))
			hoisted.WriteString(fmt.Sprintf("%s\t%s := %s\n", indent, accParam, accVar))
			hoisted.WriteString(fmt.Sprintf("%s\t_ = %s\n", indent, accParam))
			hoisted.WriteString(fmt.Sprintf("%s\t%s = %s\n", indent, accVar, body))
			hoisted.WriteString(fmt.Sprintf("%s}\n", indent))
			resultVar = accVar

		case ".map":
			if len(args) != 1 {
				return "", fmt.Errorf(".map expects 1 arrow argument, got %d", len(args))
			}
			params, body, ok := parseArrow(args[0])
			if !ok || len(params) != 1 {
				return "", fmt.Errorf(".map expects `x => expr`, got %q", args[0])
			}
			if typeParam == "" {
				if env != nil {
					if elemType, okE := env.ResolveElemType(recvExpr, localVars); okE {
						if inferred, okT := env.InferArrowReturnType(params[0], body, elemType, localVars); okT {
							typeParam = inferred
						}
					}
				}
				if typeParam == "" {
					return "", fmt.Errorf(".map requires explicit output type parameter (e.g. .map[string](x => x.Name)) when element type cannot be inferred")
				}
			}
			sVar := fmt.Sprintf("_mSrc%d", counter)
			outVar := fmt.Sprintf("_mOut%d", counter)
			hoisted.WriteString(fmt.Sprintf("%s%s := %s\n", indent, sVar, recvExpr))
			hoisted.WriteString(fmt.Sprintf("%s%s := make([]%s, 0, len(%s))\n", indent, outVar, typeParam, sVar))
			hoisted.WriteString(fmt.Sprintf("%sfor _, %s := range %s {\n", indent, params[0], sVar))
			hoisted.WriteString(fmt.Sprintf("%s\t%s = append(%s, %s)\n", indent, outVar, outVar, body))
			hoisted.WriteString(fmt.Sprintf("%s}\n", indent))
			resultVar = outVar
		}

		// Replace `recv.method(...)` with `resultVar`, and prepend hoisted loop before stmtStart.
		replaced := src[:stmtStart] + hoisted.String() + src[stmtStart:recvStart] + resultVar + src[finalEnd:]
		src = replaced
		counter++
	}
	return src, nil
}

func tryParseChainedMap(src string, pos int, recvExpr string, env *TypeEnv, localVars map[string]string) (outType, param, body string, endPos int, ok bool) {
	i := pos
	for i < len(src) && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	if !strings.HasPrefix(src[i:], ".map") {
		return "", "", "", 0, false
	}
	j := i + len(".map")
	for j < len(src) && (src[j] == ' ' || src[j] == '\t') {
		j++
	}
	if j < len(src) && src[j] == '[' {
		closeBrack, okB := findMatchingDelim(src, j)
		if !okB {
			return "", "", "", 0, false
		}
		outType = strings.TrimSpace(src[j+1 : closeBrack])
		j = closeBrack + 1
	}
	for j < len(src) && (src[j] == ' ' || src[j] == '\t') {
		j++
	}
	if j >= len(src) || src[j] != '(' {
		return "", "", "", 0, false
	}
	closeParen, okP := findMatchingDelim(src, j)
	if !okP {
		return "", "", "", 0, false
	}
	args := splitTopLevelArgs(src[j+1 : closeParen])
	if len(args) != 1 {
		return "", "", "", 0, false
	}
	params, arrowBody, okA := parseArrow(args[0])
	if !okA || len(params) != 1 {
		return "", "", "", 0, false
	}
	if outType == "" && env != nil {
		if elemType, okE := env.ResolveElemType(recvExpr, localVars); okE {
			if inferred, okT := env.InferArrowReturnType(params[0], arrowBody, elemType, localVars); okT {
				outType = inferred
			}
		}
	}
	if outType == "" {
		return "", "", "", 0, false
	}
	return outType, params[0], arrowBody, closeParen + 1, true
}

func tryParseChainedReduce(src string, pos int) (initExpr, accParam, itemParam, body string, endPos int, ok bool) {
	i := pos
	for i < len(src) && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	if !strings.HasPrefix(src[i:], ".reduce") {
		return "", "", "", "", 0, false
	}
	j := i + len(".reduce")
	for j < len(src) && (src[j] == ' ' || src[j] == '\t') {
		j++
	}
	if j >= len(src) || src[j] != '(' {
		return "", "", "", "", 0, false
	}
	closeParen, okP := findMatchingDelim(src, j)
	if !okP {
		return "", "", "", "", 0, false
	}
	args := splitTopLevelArgs(src[j+1 : closeParen])
	if len(args) != 2 {
		return "", "", "", "", 0, false
	}
	params, arrowBody, okA := parseArrow(args[1])
	if !okA || len(params) != 2 {
		return "", "", "", "", 0, false
	}
	return args[0], params[0], params[1], arrowBody, closeParen + 1, true
}

func findNextSliceMethod(src string) (int, string) {
	i := 0
	for i < len(src) {
		if next, ok := skipStringOrComment(src, i); ok {
			i = next
			continue
		}
		for _, m := range []string{".filter", ".reduce", ".map"} {
			if strings.HasPrefix(src[i:], m) {
				after := i + len(m)
				if after < len(src) && !isIdentChar(src[after]) {
					return i, m
				}
			}
		}
		i++
	}
	return -1, ""
}

func parseArrow(s string) (params []string, body string, ok bool) {
	arrowIdx := findTopLevelArrow(s)
	if arrowIdx < 0 {
		return nil, "", false
	}
	lhs := strings.TrimSpace(s[:arrowIdx])
	body = strings.TrimSpace(s[arrowIdx+2:])
	if strings.HasPrefix(lhs, "(") && strings.HasSuffix(lhs, ")") {
		lhs = strings.TrimSpace(lhs[1 : len(lhs)-1])
	}
	for _, p := range splitTopLevelArgs(lhs) {
		p = strings.TrimSpace(p)
		if p != "" {
			params = append(params, p)
		}
	}
	if len(params) == 0 || body == "" {
		return nil, "", false
	}
	return params, body, true
}

func findTopLevelArrow(s string) int {
	depth := 0
	i := 0
	for i < len(s) {
		if next, ok := skipStringOrComment(s, i); ok {
			i = next
			continue
		}
		switch s[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case '=':
			if depth == 0 && i+1 < len(s) && s[i+1] == '>' {
				return i
			}
		}
		i++
	}
	return -1
}

// desugarTypedArrows rewrites `(a int, b int) int => a + b` -> `func(a int, b int) int { return a + b }`.
func desugarTypedArrows(src string) string {
	var b strings.Builder
	i := 0
	for i < len(src) {
		if next, ok := skipStringOrComment(src, i); ok {
			b.WriteString(src[i:next])
			i = next
			continue
		}
		if src[i] == '(' && !isPrecededByIdentOrDot(src, i) {
			closeIdx, ok := findMatchingDelim(src, i)
			if ok {
				// Look for optional return type before `=>` on the same expression
				j := closeIdx + 1
				for j < len(src) && (src[j] == ' ' || src[j] == '\t') {
					j++
				}
				// Scan return type until `=>` or newline/delimiter
				arrowPos := findArrowBeforeBreak(src, j)
				if arrowPos >= 0 {
					params := src[i : closeIdx+1]
					retType := strings.TrimSpace(src[closeIdx+1 : arrowPos])
					bodyStart := arrowPos + 2
					for bodyStart < len(src) && (src[bodyStart] == ' ' || src[bodyStart] == '\t') {
						bodyStart++
					}
					if bodyStart < len(src) && src[bodyStart] == '{' {
						closeBrace, okB := findMatchingDelim(src, bodyStart)
						if okB {
							b.WriteString("func")
							b.WriteString(params)
							if retType != "" {
								b.WriteByte(' ')
								b.WriteString(retType)
							}
							b.WriteByte(' ')
							b.WriteString(src[bodyStart : closeBrace+1])
							i = closeBrace + 1
							continue
						}
					} else {
						bodyEnd := findArrowBodyEnd(src, bodyStart)
						bodyExpr := strings.TrimSpace(src[bodyStart:bodyEnd])
						b.WriteString("func")
						b.WriteString(params)
						if retType != "" {
							b.WriteByte(' ')
							b.WriteString(retType)
						}
						b.WriteString(" { return ")
						b.WriteString(bodyExpr)
						b.WriteString(" }")
						i = bodyEnd
						continue
					}
				}
			}
		}
		b.WriteByte(src[i])
		i++
	}
	return b.String()
}

func isPrecededByIdentOrDot(src string, idx int) bool {
	j := idx - 1
	for j >= 0 && (src[j] == ' ' || src[j] == '\t') {
		j--
	}
	if j < 0 {
		return false
	}
	return isIdentChar(src[j]) || src[j] == '.' || src[j] == ']' || src[j] == ')'
}

func findArrowBeforeBreak(src string, start int) int {
	depth := 0
	i := start
	for i < len(src) {
		if next, ok := skipStringOrComment(src, i); ok {
			i = next
			continue
		}
		ch := src[i]
		if ch == '\n' || ch == ';' {
			return -1
		}
		if ch == '(' || ch == '[' {
			depth++
		} else if ch == ')' || ch == ']' {
			if depth == 0 {
				return -1
			}
			depth--
		} else if ch == '=' && i+1 < len(src) && src[i+1] == '>' && depth == 0 {
			return i
		} else if ch == '{' || ch == ',' {
			return -1
		}
		i++
	}
	return -1
}

func findArrowBodyEnd(src string, start int) int {
	depth := 0
	i := start
	for i < len(src) {
		if next, ok := skipStringOrComment(src, i); ok {
			i = next
			continue
		}
		ch := src[i]
		switch ch {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth == 0 {
				return i
			}
			depth--
		case ',', ';', '\n':
			if depth == 0 {
				return i
			}
		}
		i++
	}
	return len(src)
}
