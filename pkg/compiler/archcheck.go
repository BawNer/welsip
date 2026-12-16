package compiler

import (
	"fmt"
	"regexp"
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

	for _, feat := range proj.Features {
		for _, imp := range ucImports[feat.RelPath] {
			for _, bad := range forbiddenUseCaseImports {
				if imp == bad || strings.Contains(imp, bad) {
					return fmt.Errorf("clean architecture violation in %s (<usecase>): forbidden import %q", feat.RelPath, imp)
				}
			}
		}
	}

	return nil
}
