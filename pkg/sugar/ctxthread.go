package sugar

import (
	"regexp"
	"strings"
)

var localCtxFuncRe = regexp.MustCompile(`(?m)\bfunc\s+([A-Za-z_][A-Za-z0-9_]*)\s*\(([^)]*)\)`)

// ThreadContext automatically injects `ctx` as the first argument into calls to functions
// whose first parameter is `context.Context`, when omitted by the caller.
func ThreadContext(src string, env *TypeEnv) string {
	ctxFuncs := map[string]int{}
	if env != nil {
		for k, v := range env.CtxFuncs {
			ctxFuncs[k] = v
		}
	}

	// Discover local `func foo(ctx context.Context, ...)` declarations in src
	for _, m := range localCtxFuncRe.FindAllStringSubmatch(src, -1) {
		name := m[1]
		params := splitTopLevelArgs(m[2])
		if len(params) > 0 && strings.Contains(params[0], "context.Context") {
			ctxFuncs[name] = len(params)
		}
	}

	if len(ctxFuncs) == 0 {
		return src
	}

	var b strings.Builder
	i := 0
	for i < len(src) {
		if next, ok := skipStringOrComment(src, i); ok {
			b.WriteString(src[i:next])
			i = next
			continue
		}

		if isIdentStart(src[i]) {
			// Scan qualified identifier `a` or `a.B`
			start := i
			j := i
			for j < len(src) && isIdentChar(src[j]) {
				j++
			}
			if j < len(src) && src[j] == '.' {
				k := j + 1
				if k < len(src) && isIdentStart(src[k]) {
					for k < len(src) && isIdentChar(src[k]) {
						k++
					}
					j = k
				}
			}

			callee := src[start:j]
			ws := j
			for ws < len(src) && (src[ws] == ' ' || src[ws] == '\t') {
				ws++
			}

			if ws < len(src) && src[ws] == '(' && !isDeclOrSelector(src, start) {
				if totalParams, ok := ctxFuncs[callee]; ok {
					closeIdx, found := findMatchingDelim(src, ws)
					if found {
						rawArgs := src[ws+1 : closeIdx]
						// Recursively process nested calls inside rawArgs first
						innerProcessed := ThreadContext(rawArgs, envFromMap(ctxFuncs))
						args := splitTopLevelArgs(innerProcessed)
						if len(args) == totalParams-1 && (len(args) == 0 || strings.TrimSpace(args[0]) != "ctx") {
							b.WriteString(callee)
							b.WriteByte('(')
							if len(args) == 0 {
								b.WriteString("ctx")
							} else {
								b.WriteString("ctx, ")
								b.WriteString(innerProcessed)
							}
							b.WriteByte(')')
							i = closeIdx + 1
							continue
						}
					}
				}
			}

			b.WriteString(src[start:j])
			i = j
			continue
		}

		b.WriteByte(src[i])
		i++
	}

	return b.String()
}

func isDeclOrSelector(src string, start int) bool {
	if start == 0 {
		return false
	}
	k := start - 1
	for k >= 0 && (src[k] == ' ' || src[k] == '\t') {
		k--
	}
	if k >= 0 && src[k] == '.' {
		return true
	}
	if k >= 3 && strings.HasSuffix(src[:k+1], "func") && (k-3 == 0 || !isIdentChar(src[k-4])) {
		return true
	}
	return false
}

func envFromMap(m map[string]int) *TypeEnv {
	return &TypeEnv{CtxFuncs: m}
}
