package sugar

import (
	"fmt"
	"strings"
)

// DesugarNullish rewrites `a ?? b` (outside strings/comments) into `welsiprt.Coalesce(a, b)`.
func DesugarNullish(src string) (string, bool) {
	used := false
	for {
		idx := findNullishOp(src)
		if idx < 0 {
			break
		}
		used = true
		lhsStart := findNullishOperandStart(src, idx)
		rhsEnd := findNullishOperandEnd(src, idx+2)

		lhs := strings.TrimSpace(src[lhsStart:idx])
		rhs := strings.TrimSpace(src[idx+2 : rhsEnd])
		call := fmt.Sprintf("welsiprt.Coalesce(%s, %s)", lhs, rhs)
		src = src[:lhsStart] + call + src[rhsEnd:]
	}
	return src, used
}

func findNullishOp(src string) int {
	i := 0
	for i < len(src) {
		if next, ok := skipStringOrComment(src, i); ok {
			i = next
			continue
		}
		if src[i] == '?' && i+1 < len(src) && src[i+1] == '?' {
			return i
		}
		i++
	}
	return -1
}

func findNullishOperandStart(src string, opIdx int) int {
	i := opIdx - 1
	for i >= 0 && (src[i] == ' ' || src[i] == '\t') {
		i--
	}
	depth := 0
	for i >= 0 {
		ch := src[i]
		if ch == ')' || ch == ']' || ch == '}' {
			depth++
		} else if ch == '(' || ch == '[' || ch == '{' {
			if depth == 0 {
				return skipLeadingWS(src, i+1)
			}
			depth--
		} else if depth == 0 {
			if ch == '\n' || ch == ';' || ch == ',' || ch == '=' {
				return skipLeadingWS(src, i+1)
			}
			if ch == ' ' || ch == '\t' {
				// Stop at binary operator or assignment keyword
				j := i - 1
				for j >= 0 && (src[j] == ' ' || src[j] == '\t') {
					j--
				}
				if j >= 0 && !isIdentChar(src[j]) && src[j] != ')' && src[j] != ']' && src[j] != '"' && src[j] != '\'' && src[j] != '`' {
					return skipLeadingWS(src, i+1)
				}
				// Also stop if preceded by `return`
				if j >= 5 && strings.HasSuffix(src[:j+1], "return") && (j-5 == 0 || !isIdentChar(src[j-6])) {
					return skipLeadingWS(src, i+1)
				}
			}
		}
		i--
	}
	return skipLeadingWS(src, 0)
}

func findNullishOperandEnd(src string, start int) int {
	i := skipLeadingWS(src, start)
	depth := 0
	for i < len(src) {
		if next, ok := skipStringOrComment(src, i); ok {
			i = next
			continue
		}
		ch := src[i]
		if ch == '(' || ch == '[' || ch == '{' {
			depth++
		} else if ch == ')' || ch == ']' || ch == '}' {
			if depth == 0 {
				return i
			}
			depth--
		} else if depth == 0 {
			if ch == '\n' || ch == ';' || ch == ',' || (ch == '?' && i+1 < len(src) && src[i+1] == '?') {
				return trimTrailingWS(src, i)
			}
		}
		i++
	}
	return trimTrailingWS(src, len(src))
}

func skipLeadingWS(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i
}

func trimTrailingWS(s string, i int) int {
	for i > 0 && (s[i-1] == ' ' || s[i-1] == '\t') {
		i--
	}
	return i
}
