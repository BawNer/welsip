package lint

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BawNer/welsip/pkg/ir"
)

// OpenAPIRoute represents a single HTTP operation extracted from an OpenAPI YAML or JSON file.
type OpenAPIRoute struct {
	Method string
	Path   string
	Line   int
}

var httpMethods = map[string]bool{
	"GET":     true,
	"POST":    true,
	"PUT":     true,
	"PATCH":   true,
	"DELETE":  true,
	"HEAD":    true,
	"OPTIONS": true,
}

// ParseOpenAPIRoutes extracts HTTP method + path pairs from an OpenAPI YAML or JSON specification.
func ParseOpenAPIRoutes(specPath string) ([]OpenAPIRoute, error) {
	data, err := os.ReadFile(specPath)
	if err != nil {
		return nil, fmt.Errorf("read openapi spec %s: %w", specPath, err)
	}
	trimmed := strings.TrimSpace(string(data))
	if strings.HasPrefix(trimmed, "{") || strings.EqualFold(filepath.Ext(specPath), ".json") {
		return parseOpenAPIJSON(data)
	}
	return parseOpenAPIYAML(string(data)), nil
}

func parseOpenAPIJSON(data []byte) ([]OpenAPIRoute, error) {
	var doc struct {
		Paths map[string]map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse openapi JSON: %w", err)
	}
	var routes []OpenAPIRoute
	paths := make([]string, 0, len(doc.Paths))
	for p := range doc.Paths {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		methods := doc.Paths[p]
		mKeys := make([]string, 0, len(methods))
		for m := range methods {
			mKeys = append(mKeys, m)
		}
		sort.Strings(mKeys)
		for _, m := range mKeys {
			up := strings.ToUpper(strings.TrimSpace(m))
			if httpMethods[up] {
				routes = append(routes, OpenAPIRoute{Method: up, Path: p, Line: 1})
			}
		}
	}
	return routes, nil
}

func parseOpenAPIYAML(src string) []OpenAPIRoute {
	lines := strings.Split(src, "\n")
	var routes []OpenAPIRoute

	inPaths := false
	pathIndent := -1
	methodIndent := -1
	curPath := ""

	for idx, rawLine := range lines {
		lineNum := idx + 1
		clean := stripYAMLComment(rawLine)
		if strings.TrimSpace(clean) == "" {
			continue
		}
		indent := countLeadingSpaces(clean)
		content := strings.TrimSpace(clean)

		if !inPaths {
			if indent == 0 {
				if key, rest, ok := splitYAMLKeyValue(content); ok && key == "paths" {
					if rest == "{}" {
						break
					}
					inPaths = true
					pathIndent = -1
					methodIndent = -1
					curPath = ""
				}
			}
			continue
		}

		if indent == 0 {
			// Left the top-level paths: section.
			break
		}
		if strings.HasPrefix(content, "-") {
			continue
		}

		key, _, ok := splitYAMLKeyValue(content)
		if !ok {
			continue
		}

		if pathIndent == -1 || indent <= pathIndent {
			if strings.HasPrefix(key, "/") {
				pathIndent = indent
				methodIndent = -1
				curPath = key
			} else {
				curPath = ""
			}
			continue
		}

		if curPath == "" {
			continue
		}
		if methodIndent == -1 || indent == methodIndent {
			methodIndent = indent
			up := strings.ToUpper(key)
			if httpMethods[up] {
				routes = append(routes, OpenAPIRoute{
					Method: up,
					Path:   curPath,
					Line:   lineNum,
				})
			}
		}
	}

	return routes
}

func stripYAMLComment(line string) string {
	inSingle := false
	inDouble := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
		} else if ch == '"' && !inSingle {
			inDouble = !inDouble
		} else if ch == '#' && !inSingle && !inDouble {
			if i == 0 || line[i-1] == ' ' || line[i-1] == '\t' {
				return line[:i]
			}
		}
	}
	return line
}

func countLeadingSpaces(s string) int {
	n := 0
	for n < len(s) && s[n] == ' ' {
		n++
	}
	return n
}

func splitYAMLKeyValue(trimmed string) (key, rest string, ok bool) {
	if trimmed == "" {
		return "", "", false
	}
	if q := trimmed[0]; q == '\'' || q == '"' {
		for i := 1; i < len(trimmed); i++ {
			if trimmed[i] == q {
				after := strings.TrimSpace(trimmed[i+1:])
				if strings.HasPrefix(after, ":") {
					return trimmed[1:i], strings.TrimSpace(after[1:]), true
				}
				return "", "", false
			}
		}
		return "", "", false
	}
	colon := strings.IndexByte(trimmed, ':')
	if colon <= 0 {
		return "", "", false
	}
	if colon < len(trimmed)-1 && trimmed[colon+1] != ' ' && trimmed[colon+1] != '\t' {
		return "", "", false
	}
	return strings.TrimSpace(trimmed[:colon]), strings.TrimSpace(trimmed[colon+1:]), true
}

func normalizeRoutePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p == "/" {
		return "/"
	}
	p = strings.TrimRight(p, "/")
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	var out strings.Builder
	inBrace := false
	for i := 0; i < len(p); i++ {
		ch := p[i]
		if ch == '{' {
			inBrace = true
			out.WriteString("{}")
			continue
		}
		if ch == '}' {
			inBrace = false
			continue
		}
		if !inBrace {
			out.WriteByte(ch)
		}
	}
	return out.String()
}

type routeKey struct {
	method string
	path   string
}

func checkOpenAPIDrift(projectDir string, proj *ir.Project, specPath string, ignoreList []string) ([]Issue, error) {
	resolved := specPath
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(projectDir, filepath.FromSlash(resolved))
	}
	relSpec, err := filepath.Rel(projectDir, resolved)
	if err != nil {
		relSpec = specPath
	} else {
		relSpec = filepath.ToSlash(relSpec)
	}

	specRoutes, err := ParseOpenAPIRoutes(resolved)
	if err != nil {
		return []Issue{{
			File:     relSpec,
			Line:     1,
			Severity: "error",
			Rule:     "openapi-drift",
			Message:  err.Error(),
		}}, nil
	}

	ignoredKeys := map[routeKey]bool{}
	ignoredPaths := map[string]bool{}
	for _, item := range ignoreList {
		fields := strings.Fields(strings.TrimSpace(item))
		switch len(fields) {
		case 1:
			ignoredPaths[normalizeRoutePath(fields[0])] = true
		case 2:
			ignoredKeys[routeKey{
				method: strings.ToUpper(fields[0]),
				path:   normalizeRoutePath(fields[1]),
			}] = true
		}
	}
	isIgnored := func(k routeKey) bool {
		return ignoredKeys[k] || ignoredPaths[k.path]
	}

	wspRoutes := map[routeKey]ir.Feature{}
	for _, feat := range proj.Features {
		if feat.Route == nil {
			continue
		}
		k := routeKey{
			method: strings.ToUpper(feat.Route.Method),
			path:   normalizeRoutePath(feat.Route.Path),
		}
		wspRoutes[k] = feat
	}

	specSet := map[routeKey]OpenAPIRoute{}
	for _, sr := range specRoutes {
		k := routeKey{
			method: sr.Method,
			path:   normalizeRoutePath(sr.Path),
		}
		specSet[k] = sr
	}

	var issues []Issue
	for _, feat := range proj.Features {
		if feat.Route == nil {
			continue
		}
		k := routeKey{
			method: strings.ToUpper(feat.Route.Method),
			path:   normalizeRoutePath(feat.Route.Path),
		}
		if isIgnored(k) {
			continue
		}
		if _, ok := specSet[k]; !ok {
			issues = append(issues, Issue{
				File:     feat.RelPath,
				Line:     feat.Route.Line,
				Severity: "error",
				Rule:     "openapi-drift",
				Message:  fmt.Sprintf("route %s %s is not documented in %s", k.method, feat.Route.Path, relSpec),
			})
		}
	}

	for _, sr := range specRoutes {
		k := routeKey{
			method: sr.Method,
			path:   normalizeRoutePath(sr.Path),
		}
		if isIgnored(k) {
			continue
		}
		if _, ok := wspRoutes[k]; !ok {
			issues = append(issues, Issue{
				File:     relSpec,
				Line:     sr.Line,
				Severity: "warning",
				Rule:     "openapi-drift",
				Message:  fmt.Sprintf("OpenAPI operation %s %s has no matching <route> in .wsp features", sr.Method, sr.Path),
			})
		}
	}

	return issues, nil
}
