package sugar

import (
	"fmt"
	"strings"
)

// DesugarMapper rewrites `welsip.Map[TargetType](srcExpr)` into a direct zero-reflection
// struct literal by matching fields at compile time using TypeEnv.
func DesugarMapper(src string, env *TypeEnv) (string, error) {
	if env == nil {
		if idx := findKeywordOutsideStrings(src, "welsip.Map"); idx >= 0 {
			return "", fmt.Errorf("welsip.Map requires type metadata (TypeEnv)")
		}
		return src, nil
	}

	localVars := env.ScanLocalVars(src)

	for {
		idx := findKeywordOutsideStrings(src, "welsip.Map")
		if idx < 0 {
			break
		}
		j := idx + len("welsip.Map")
		for j < len(src) && (src[j] == ' ' || src[j] == '\t') {
			j++
		}
		if j >= len(src) || src[j] != '[' {
			return "", fmt.Errorf("expected '[' after welsip.Map, e.g. welsip.Map[Output](order)")
		}
		closeBrack, ok := findMatchingDelim(src, j)
		if !ok {
			return "", fmt.Errorf("unclosed type parameter on welsip.Map[...]")
		}
		targetType := strings.TrimSpace(src[j+1 : closeBrack])

		k := closeBrack + 1
		for k < len(src) && (src[k] == ' ' || src[k] == '\t') {
			k++
		}
		if k >= len(src) || src[k] != '(' {
			return "", fmt.Errorf("expected '(' after welsip.Map[%s]", targetType)
		}
		closeParen, ok := findMatchingDelim(src, k)
		if !ok {
			return "", fmt.Errorf("unclosed welsip.Map[%s](...)", targetType)
		}

		srcExpr := strings.TrimSpace(src[k+1 : closeParen])
		srcType, ok := env.ResolveExprType(srcExpr, localVars)
		if !ok {
			return "", fmt.Errorf("welsip.Map[%s](%s): cannot resolve source type of %q", targetType, srcExpr, srcExpr)
		}
		srcBase := strings.TrimPrefix(srcType, "*")
		srcShort := strings.TrimPrefix(srcBase, "domain.")

		targetFields := env.lookupFields(targetType)
		targetOrder := env.lookupFieldOrder(targetType)
		if targetFields == nil {
			return "", fmt.Errorf("welsip.Map[%s](%s): unknown target struct %q", targetType, srcExpr, targetType)
		}
		srcFields := env.lookupFields(srcBase)
		if srcFields == nil {
			return "", fmt.Errorf("welsip.Map[%s](%s): unknown source struct %q", targetType, srcExpr, srcBase)
		}

		var pairs []string
		for _, tField := range targetOrder {
			tType := targetFields[tField]
			var sField string
			if st, exists := srcFields[tField]; exists {
				if st != tType {
					return "", fmt.Errorf("welsip.Map[%s](%s): field %s type mismatch (%s vs %s)",
						targetType, srcExpr, tField, tType, st)
				}
				sField = tField
			} else if tField == srcShort+"ID" {
				if st, exists := srcFields["ID"]; exists && st == tType {
					sField = "ID"
				}
			} else if tField == "ID" {
				targetShort := strings.TrimPrefix(targetType, "domain.")
				if st, exists := srcFields[targetShort+"ID"]; exists && st == tType {
					sField = targetShort + "ID"
				}
			}
			if sField != "" {
				pairs = append(pairs, fmt.Sprintf("%s: %s.%s", tField, srcExpr, sField))
			}
		}

		literal := fmt.Sprintf("%s{%s}", targetType, strings.Join(pairs, ", "))
		src = src[:idx] + literal + src[closeParen+1:]
	}

	return src, nil
}
