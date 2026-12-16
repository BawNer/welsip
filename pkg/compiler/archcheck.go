package compiler

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/BawNer/welsip/pkg/ir"
)

var (
	singleImportRe = regexp.MustCompile(`(?m)^\s*import\s+(?:[A-Za-z_][A-Za-z0-9_]*\s+)?"([^"]+)"\s*$`)
	blockImportRe  = regexp.MustCompile(`(?s)import\s*\((.*?)\)`)
	quotedImpRe    = regexp.MustCompile(`"([^"]+)"`)
)

var forbiddenDomainImports = []string{
	"net/http",
	"database/sql",
	"adapters/",
	"ports/",
	"usecase/",
	"github.com/gin-gonic",
	"github.com/gofiber",
	"github.com/labstack/echo",
	"github.com/jackc/pgx",
}

var forbiddenUseCaseImports = []string{
	"net/http",
	"database/sql",
	"adapters/",
	"github.com/gin-gonic",
	"github.com/gofiber",
	"github.com/labstack/echo",
	"github.com/jackc/pgx",
}

// ExtractImports extracts Go import statements from a code block, returning the cleaned code and import paths.
func ExtractImports(code string) (cleaned string, imports []string) {
	seen := map[string]struct{}{}
	add := func(p string) {
		if _, ok := seen[p]; !ok {
			seen[p] = struct{}{}
			imports = append(imports, p)
		}
	}

	cleaned = blockImportRe.ReplaceAllStringFunc(code, func(m string) string {
		sub := blockImportRe.FindStringSubmatch(m)
		if len(sub) > 1 {
			for _, q := range quotedImpRe.FindAllStringSubmatch(sub[1], -1) {
				add(q[1])
			}
		}
		lines := strings.Count(m, "\n")
		return strings.Repeat("\n", lines)
	})

	cleaned = singleImportRe.ReplaceAllStringFunc(cleaned, func(m string) string {
		sub := singleImportRe.FindStringSubmatch(m)
		if len(sub) > 1 {
			add(sub[1])
		}
		return ""
	})

	return cleaned, imports
}

// CheckArchitecture enforces strict Clean Architecture layer boundaries.
func CheckArchitecture(proj *ir.Project, domainImports map[string][]string, ucImports map[string][]string) error {
	for _, df := range proj.Domain {
		for _, imp := range domainImports[df.RelPath] {
			for _, bad := range forbiddenDomainImports {
				if imp == bad || strings.Contains(imp, bad) {
					return fmt.Errorf("clean architecture violation in %s (<domain>): forbidden import %q", df.RelPath, imp)
				}
			}
		}
		for _, ent := range df.Entities {
			for _, fld := range ent.Fields {
				if strings.Contains(fld.Type, "http.") || strings.Contains(fld.Type, "sql.") {
					return fmt.Errorf("clean architecture violation in %s:%d (<entity %s>): forbidden transport/db type %q",
						df.RelPath, fld.Line, ent.Name, fld.Type)
				}
			}
		}
	}

	checkUseCaseImps := func(units []ir.Feature) error {
		for _, unit := range units {
			for _, imp := range ucImports[unit.RelPath] {
				for _, bad := range forbiddenUseCaseImports {
					if imp == bad || strings.Contains(imp, bad) {
						return fmt.Errorf("clean architecture violation in %s (<usecase>): forbidden import %q", unit.RelPath, imp)
					}
				}
			}
		}
		return nil
	}
	if err := checkUseCaseImps(proj.Components); err != nil {
		return err
	}
	if err := checkUseCaseImps(proj.Features); err != nil {
		return err
	}

	featByName := make(map[string]ir.Feature, len(proj.Features))
	featPorts := make(map[string]ir.Feature, len(proj.Features))
	for _, feat := range proj.Features {
		featByName[feat.Name] = feat
		featPorts["ports."+feat.Name+"UseCase"] = feat
	}

	for _, comp := range proj.Components {
		if f, exists := featByName[comp.Name]; exists {
			return fmt.Errorf("name collision between component %q (%s) and feature %q (%s); use a distinct path/name",
				comp.Name, comp.RelPath, comp.Name, f.RelPath)
		}
		for _, dep := range comp.Injects {
			if target, ok := featPorts[dep.Type]; ok {
				return fmt.Errorf("clean architecture violation in %s:%d: component %s cannot inject feature %s (%s); dependencies must flow features -> components -> domain",
					comp.RelPath, dep.Line, comp.Name, target.Name, dep.Type)
			}
		}
	}

	for _, feat := range proj.Features {
		for _, dep := range feat.Injects {
			if target, ok := featPorts[dep.Type]; ok {
				return fmt.Errorf("clean architecture violation in %s:%d: feature %s cannot inject feature %s (%s); extract shared logic into components/<context>/<name>.wsp and inject ports.<Name>Component instead",
					feat.RelPath, dep.Line, feat.Name, target.Name, dep.Type)
			}
		}
	}

	if _, err := TopoSortComponents(proj.Components); err != nil {
		return err
	}

	return nil
}

// TopoSortComponents orders components dependency-first (leaves before dependents)
// and rejects circular component dependencies deterministically.
func TopoSortComponents(comps []ir.Feature) ([]ir.Feature, error) {
	if len(comps) == 0 {
		return nil, nil
	}

	sorted := append([]ir.Feature(nil), comps...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })

	compByPort := make(map[string]ir.Feature, len(sorted))
	portOrder := make([]string, 0, len(sorted))
	for _, c := range sorted {
		pt := "ports." + c.Name + "Component"
		compByPort[pt] = c
		portOrder = append(portOrder, pt)
	}

	state := make(map[string]int, len(sorted)) // 0=unvisited, 1=visiting, 2=visited
	var stack []string
	out := make([]ir.Feature, 0, len(sorted))

	var visit func(portType string) error
	visit = func(portType string) error {
		switch state[portType] {
		case 2:
			return nil
		case 1:
			start := 0
			for i, s := range stack {
				if s == portType {
					start = i
					break
				}
			}
			cycle := append([]string(nil), stack[start:]...)
			cycle = append(cycle, portType)
			return fmt.Errorf("circular component dependency detected: %s", strings.Join(cycle, " -> "))
		}

		state[portType] = 1
		stack = append(stack, portType)
		comp := compByPort[portType]
		for _, dep := range comp.Injects {
			if _, isComp := compByPort[dep.Type]; isComp {
				if err := visit(dep.Type); err != nil {
					return err
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[portType] = 2
		out = append(out, comp)
		return nil
	}

	for _, pt := range portOrder {
		if err := visit(pt); err != nil {
			return nil, err
		}
	}
	return out, nil
}
