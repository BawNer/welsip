package lsp

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/BawNer/welsip/pkg/ir"
	"github.com/BawNer/welsip/pkg/sfc"
)

var domainFuncDefRe = regexp.MustCompile(`(?m)\bfunc\s+([A-Za-z_][A-Za-z0-9_]*)\s*\(`)

// WorkspaceIndex indexes definitions and references across all .wsp files in a project.
type WorkspaceIndex struct {
	files map[string]string     // URI -> content
	defs  map[string][]Location // canonical/qualified symbol -> declaration locations
}

// BuildWorkspaceIndex scans rootDir for .wsp files, overlaying any open in-memory documents.
func BuildWorkspaceIndex(rootDir string, openDocs map[string]string) *WorkspaceIndex {
	idx := &WorkspaceIndex{
		files: make(map[string]string),
		defs:  make(map[string][]Location),
	}

	if rootDir != "" {
		_ = filepath.WalkDir(rootDir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".wsp") {
				return nil
			}
			if raw, rErr := os.ReadFile(p); rErr == nil {
				uri := pathToURI(p)
				idx.files[uri] = string(raw)
			}
			return nil
		})
	}

	// Overlay open in-memory documents (always fresher than disk).
	for uri, content := range openDocs {
		idx.files[uri] = content
	}

	var uris []string
	for u := range idx.files {
		uris = append(uris, u)
	}
	sort.Strings(uris)

	for _, uri := range uris {
		idx.indexFile(uri, idx.files[uri])
	}
	return idx
}

func (idx *WorkspaceIndex) indexFile(uri, content string) {
	fileName := uriToPath(uri)
	doc, err := sfc.Parse(fileName, content)
	if err != nil {
		return
	}
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")

	addDef := func(sym string, oneBasedLine int, qualifiedPrefixes ...string) {
		if sym == "" || oneBasedLine < 1 || oneBasedLine > len(lines) {
			return
		}
		rng := findSymbolRangeOnLine(lines[oneBasedLine-1], oneBasedLine-1, sym)
		loc := Location{URI: uri, Range: rng}
		idx.defs[sym] = append(idx.defs[sym], loc)
		for _, pref := range qualifiedPrefixes {
			idx.defs[pref+sym] = append(idx.defs[pref+sym], loc)
		}
	}

	if subRel, ok := componentSubRel(fileName); ok && subRel != "" {
		compName := ir.ToPascalCase(subRel)
		ucLine := 1
		contractLine := 1
		for _, blk := range doc.Blocks {
			switch blk.Type {
			case "usecase":
				ucLine = blk.TagLine
			case "contract":
				contractLine = blk.TagLine
			}
		}
		addDef(compName+"Component", ucLine, "ports.")
		addDef(compName+"Input", contractLine, "ports.")
		addDef(compName+"Output", contractLine, "ports.")
	}

	for _, blk := range doc.Blocks {
		switch blk.Type {
		case "entity":
			if ent, err := ir.ParseEntity(fileName, blk); err == nil {
				addDef(ent.Name, ent.Line, "domain.")
			}
		case "errors":
			if errs, err := ir.ParseErrors(fileName, blk); err == nil {
				for _, de := range errs {
					addDef(de.Name, de.Line, "domain.")
				}
			}
		case "domain":
			for _, m := range domainFuncDefRe.FindAllStringSubmatchIndex(blk.Content, -1) {
				fnName := blk.Content[m[2]:m[3]]
				lineOff := strings.Count(blk.Content[:m[2]], "\n")
				addDef(fnName, blk.StartLine+lineOff, "domain.")
			}
		case "store":
			if st, err := ir.ParseStore(fileName, blk); err == nil {
				addDef(st.Port, st.Line, "ports.")
			}
		case "sql":
			if portName := strings.TrimSpace(blk.Attrs["port"]); portName != "" {
				addDef(portName, blk.TagLine, "ports.")
			}
		}
	}
}

// FindDefinition returns the first declaration Location for symbol (e.g. "domain.Order" or "OrdersRepo").
func (idx *WorkspaceIndex) FindDefinition(symbol string) []Location {
	if symbol == "" {
		return nil
	}
	if locs, ok := idx.defs[symbol]; ok && len(locs) > 0 {
		return locs
	}
	bare := stripPkgPrefix(symbol)
	return idx.defs[bare]
}

// FindReferences returns all whole-word occurrences of the symbol across all indexed .wsp files.
func (idx *WorkspaceIndex) FindReferences(symbol string) []Location {
	bare := stripPkgPrefix(symbol)
	if bare == "" {
		return nil
	}
	re := regexp.MustCompile(`\b` + regexp.QuoteMeta(bare) + `\b`)

	var uris []string
	for u := range idx.files {
		uris = append(uris, u)
	}
	sort.Strings(uris)

	var out []Location
	for _, uri := range uris {
		lines := strings.Split(strings.ReplaceAll(idx.files[uri], "\r\n", "\n"), "\n")
		for lineIdx, line := range lines {
			for _, m := range re.FindAllStringIndex(line, -1) {
				out = append(out, Location{
					URI: uri,
					Range: Range{
						Start: Position{Line: lineIdx, Character: m[0]},
						End:   Position{Line: lineIdx, Character: m[1]},
					},
				})
			}
		}
	}
	return out
}

// Rename computes a WorkspaceEdit renaming all occurrences of symbol to newName across .wsp files.
func (idx *WorkspaceIndex) Rename(symbol, newName string) *WorkspaceEdit {
	newBare := stripPkgPrefix(strings.TrimSpace(newName))
	if newBare == "" {
		return nil
	}
	refs := idx.FindReferences(symbol)
	if len(refs) == 0 {
		return nil
	}
	changes := make(map[string][]TextEdit)
	for _, ref := range refs {
		changes[ref.URI] = append(changes[ref.URI], TextEdit{
			Range:   ref.Range,
			NewText: newBare,
		})
	}
	return &WorkspaceEdit{Changes: changes}
}

// SymbolAtPosition extracts the identifier (optionally pkg-qualified like domain.Order) at line/col.
func SymbolAtPosition(content string, line, col int) string {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	if line < 0 || line >= len(lines) {
		return ""
	}
	l := lines[line]
	if len(l) == 0 {
		return ""
	}
	if col < 0 {
		col = 0
	}
	if col >= len(l) {
		col = len(l) - 1
	}
	isSym := func(b byte) bool {
		return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '.'
	}
	left, right := col, col
	for left > 0 && isSym(l[left-1]) {
		left--
	}
	for right < len(l) && isSym(l[right]) {
		right++
	}
	return strings.Trim(l[left:right], ".")
}

func stripPkgPrefix(sym string) string {
	if dot := strings.LastIndexByte(sym, '.'); dot >= 0 {
		return sym[dot+1:]
	}
	return sym
}

func findSymbolRangeOnLine(line string, zeroLine int, sym string) Range {
	re := regexp.MustCompile(`\b` + regexp.QuoteMeta(sym) + `\b`)
	if loc := re.FindStringIndex(line); loc != nil {
		return Range{
			Start: Position{Line: zeroLine, Character: loc[0]},
			End:   Position{Line: zeroLine, Character: loc[1]},
		}
	}
	return Range{
		Start: Position{Line: zeroLine, Character: 0},
		End:   Position{Line: zeroLine, Character: len(line)},
	}
}

func componentSubRel(fileName string) (string, bool) {
	norm := filepath.ToSlash(fileName)
	if idx := strings.Index(norm, "/components/"); idx >= 0 {
		sub := norm[idx+len("/components/"):]
		return strings.TrimSuffix(sub, ".wsp"), true
	}
	if strings.HasPrefix(norm, "components/") {
		sub := strings.TrimPrefix(norm, "components/")
		return strings.TrimSuffix(sub, ".wsp"), true
	}
	return "", false
}

func pathToURI(p string) string {
	abs, err := filepath.Abs(p)
	if err == nil {
		p = abs
	}
	return "file://" + filepath.ToSlash(p)
}
