package sugar

import "strings"

// skipStringOrComment checks if src[i] starts a Go string, raw string, rune, or comment.
// If so, it returns the index right after that token and true.
func skipStringOrComment(src string, i int) (int, bool) {
	if i >= len(src) {
		return i, false
	}
	ch := src[i]
	if ch == '"' || ch == '\'' {
		j := i + 1
		for j < len(src) {
			if src[j] == '\\' {
				j += 2
				continue
			}
			if src[j] == ch {
				return j + 1, true
			}
			j++
		}
		return len(src), true
	}
	if ch == '`' {
		j := i + 1
		for j < len(src) {
			if src[j] == '`' {
				return j + 1, true
			}
			j++
		}
		return len(src), true
	}
	if ch == '/' && i+1 < len(src) {
		if src[i+1] == '/' {
			j := i + 2
			for j < len(src) && src[j] != '\n' {
				j++
			}
			return j, true
		}
		if src[i+1] == '*' {
			j := i + 2
			for j < len(src) && !strings.HasPrefix(src[j:], "*/") {
				j++
			}
			if j < len(src) {
				j += 2
			}
			return j, true
		}
	}
	return i, false
}

// findMatchingDelim finds the matching closing delimiter for '(', '[', or '{' at openIdx.
func findMatchingDelim(src string, openIdx int) (int, bool) {
	if openIdx < 0 || openIdx >= len(src) {
		return -1, false
	}
	openCh := src[openIdx]
	var closeCh byte
	switch openCh {
	case '(':
		closeCh = ')'
	case '[':
		closeCh = ']'
	case '{':
		closeCh = '}'
	default:
		return -1, false
	}
	depth := 1
	i := openIdx + 1
	for i < len(src) {
		if next, ok := skipStringOrComment(src, i); ok {
			i = next
			continue
		}
		ch := src[i]
		if ch == openCh {
			depth++
		} else if ch == closeCh {
			depth--
			if depth == 0 {
				return i, true
			}
		}
		i++
	}
	return -1, false
}

// splitTopLevelArgs splits comma-separated arguments respecting nested parens/brackets/braces/strings.
func splitTopLevelArgs(src string) []string {
	trimmed := strings.TrimSpace(src)
	if trimmed == "" {
		return nil
	}
	var args []string
	depthParen, depthBrack, depthBrace := 0, 0, 0
	start := 0
	i := 0
	for i < len(src) {
		if next, ok := skipStringOrComment(src, i); ok {
			i = next
			continue
		}
		switch src[i] {
		case '(':
			depthParen++
		case ')':
			depthParen--
		case '[':
			depthBrack++
		case ']':
			depthBrack--
		case '{':
			depthBrace++
		case '}':
			depthBrace--
		case ',':
			if depthParen == 0 && depthBrack == 0 && depthBrace == 0 {
				args = append(args, strings.TrimSpace(src[start:i]))
				start = i + 1
			}
		}
		i++
	}
	tail := strings.TrimSpace(src[start:])
	if tail != "" {
		args = append(args, tail)
	}
	return args
}

func isIdentChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func isIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

// scanLeftExpr finds the start index of the expression immediately preceding endIdx (exclusive),
// handling identifiers, dot chains, calls (...), and indexers [...].
func scanLeftExpr(src string, endIdx int) int {
	i := endIdx - 1
	for i >= 0 && (src[i] == ' ' || src[i] == '\t') {
		i--
	}
	for i >= 0 {
		ch := src[i]
		if isIdentChar(ch) {
			for i >= 0 && isIdentChar(src[i]) {
				i--
			}
			// Check if preceded by '.'
			j := i
			for j >= 0 && (src[j] == ' ' || src[j] == '\t') {
				j--
			}
			if j >= 0 && src[j] == '.' {
				i = j - 1
				for i >= 0 && (src[i] == ' ' || src[i] == '\t') {
					i--
				}
				continue
			}
			return i + 1
		}
		if ch == ')' || ch == ']' || ch == '}' {
			openCh := byte('(')
			if ch == ']' {
				openCh = '['
			} else if ch == '}' {
				openCh = '{'
			}
			depth := 1
			i--
			for i >= 0 && depth > 0 {
				// Simple reverse scan; handles balanced delimiters.
				if src[i] == ch {
					depth++
				} else if src[i] == openCh {
					depth--
				}
				i--
			}
			// Continue scanning left for callee or receiver
			continue
		}
		if ch == '.' {
			i--
			continue
		}
		break
	}
	return i + 1
}
