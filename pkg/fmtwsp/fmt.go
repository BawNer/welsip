package fmtwsp

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/BawNer/welsip/pkg/ir"
	"github.com/BawNer/welsip/pkg/sfc"
)

// Result summarizes formatting across a project directory.
type Result struct {
	Checked     int
	Changed     int
	Unformatted []string
}

var canonicalAttrOrder = map[string][]string{
	"route":     {"method", "path", "status", "auth", "rateLimit", "cache", "swr", "vary", "invalidateOn"},
	"store":     {"port", "entity", "key"},
	"rpc":       {"service", "method"},
	"cron":      {"every"},
	"subscribe": {"topic"},
	"entity":    {"name"},
	"sql":       {"port"},
}

// Format formats a single .wsp SFC source string idempotently.
func Format(filePath, src string) (string, error) {
	doc, err := sfc.Parse(filePath, src)
	if err != nil {
		return "", err
	}
	if len(doc.Blocks) == 0 {
		return "", nil
	}

	var outBlocks []string
	for _, blk := range doc.Blocks {
		formatted, err := formatBlock(filePath, blk)
		if err != nil {
			return "", err
		}
		outBlocks = append(outBlocks, formatted)
	}

	return strings.Join(outBlocks, "\n\n") + "\n", nil
}

// FormatDir walks domain/, components/, and features/ in projectDir and formats all .wsp files.
// When checkOnly is true, files are not modified and Unformatted lists out-of-format paths.
func FormatDir(projectDir string, checkOnly bool) (Result, error) {
	var res Result
	var files []string

	for _, sub := range []string{"domain", "components", "features"} {
		root := filepath.Join(projectDir, sub)
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if filepath.Clean(p) == filepath.Clean(root) {
					return nil
				}
				return err
			}
			if !d.IsDir() && strings.HasSuffix(d.Name(), ".wsp") {
				files = append(files, p)
			}
			return nil
		})
		if err != nil {
			return res, err
		}
	}
	sort.Strings(files)

	for _, abs := range files {
		raw, err := os.ReadFile(abs)
		if err != nil {
			return res, err
		}
		res.Checked++
		formatted, err := Format(abs, string(raw))
		if err != nil {
			return res, err
		}
		normOrig := strings.ReplaceAll(string(raw), "\r\n", "\n")
		if formatted != normOrig {
			rel, _ := filepath.Rel(projectDir, abs)
			res.Unformatted = append(res.Unformatted, filepath.ToSlash(rel))
			res.Changed++
			if !checkOnly {
				if err := os.WriteFile(abs, []byte(formatted), 0o644); err != nil {
					return res, err
				}
			}
		}
	}
	return res, nil
}

func formatBlock(filePath string, blk sfc.Block) (string, error) {
	attrsStr := formatAttrs(blk.Type, blk.Attrs)
	if blk.SelfClosing {
		if attrsStr == "" {
			return fmt.Sprintf("<%s />", blk.Type), nil
		}
		return fmt.Sprintf("<%s %s />", blk.Type, attrsStr), nil
	}

	var body string
	switch blk.Type {
	case "entity":
		ent, err := ir.ParseEntity(filePath, blk)
		if err != nil {
			return "", err
		}
		body = formatFieldList(ent.Fields, "  ")
	case "errors":
		errs, err := ir.ParseErrors(filePath, blk)
		if err != nil {
			return "", err
		}
		body = formatErrors(errs)
	case "contract":
		c, err := ir.ParseContract(filePath, blk)
		if err != nil {
			return "", err
		}
		body = formatContract(c)
	default:
		// Safe whitespace normalization for <domain>, <usecase>, <test>, <sql>, etc.
		body = normalizeCodeBlock(blk.Content, "  ")
	}

	openTag := "<" + blk.Type
	if attrsStr != "" {
		openTag += " " + attrsStr
	}
	openTag += ">"
	closeTag := "</" + blk.Type + ">"

	if strings.TrimSpace(body) == "" {
		return openTag + "\n" + closeTag, nil
	}
	return openTag + "\n" + body + "\n" + closeTag, nil
}

func formatAttrs(tag string, attrs map[string]string) string {
	if len(attrs) == 0 {
		return ""
	}
	used := map[string]bool{}
	var parts []string
	for _, k := range canonicalAttrOrder[tag] {
		if v, ok := attrs[k]; ok {
			parts = append(parts, fmt.Sprintf("%s=%q", k, v))
			used[k] = true
		}
	}
	var rest []string
	for k := range attrs {
		if !used[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	for _, k := range rest {
		parts = append(parts, fmt.Sprintf("%s=%q", k, attrs[k]))
	}
	return strings.Join(parts, " ")
}

func formatFieldList(fields []ir.Field, indent string) string {
	if len(fields) == 0 {
		return ""
	}
	maxName := 0
	maxType := 0
	for _, f := range fields {
		if len(f.Name) > maxName {
			maxName = len(f.Name)
		}
		if len(f.Type) > maxType {
			maxType = len(f.Type)
		}
	}

	var lines []string
	for _, f := range fields {
		ann := formatFieldAnnotations(f.Annotations)
		if ann == "" {
			lines = append(lines, fmt.Sprintf("%s%-*s %s", indent, maxName, f.Name, f.Type))
		} else {
			lines = append(lines, fmt.Sprintf("%s%-*s %-*s %s", indent, maxName, f.Name, maxType, f.Type, ann))
		}
	}
	return strings.Join(lines, "\n")
}

func formatFieldAnnotations(annots []ir.Annotation) string {
	if len(annots) == 0 {
		return ""
	}
	var parts []string
	for _, a := range annots {
		if a.Arg == "" {
			parts = append(parts, "@"+a.Name)
		} else {
			parts = append(parts, fmt.Sprintf("@%s(%q)", a.Name, a.Arg))
		}
	}
	return strings.Join(parts, " ")
}

func formatErrors(errs []ir.DomainError) string {
	if len(errs) == 0 {
		return ""
	}
	maxName := 0
	maxMsg := 0
	for _, e := range errs {
		if len(e.Name) > maxName {
			maxName = len(e.Name)
		}
		q := strconv.Quote(e.Message)
		if len(q) > maxMsg {
			maxMsg = len(q)
		}
	}
	var lines []string
	for _, e := range errs {
		q := strconv.Quote(e.Message)
		lines = append(lines, fmt.Sprintf("  %-*s = %-*s @http(%d)", maxName, e.Name, maxMsg, q, e.HTTPStatus))
	}
	return strings.Join(lines, "\n")
}

func formatContract(c *ir.Contract) string {
	var sections []string
	if len(c.Input) == 0 {
		sections = append(sections, "  input {}")
	} else {
		sections = append(sections, "  input {\n"+formatFieldList(c.Input, "    ")+"\n  }")
	}
	if len(c.Output) == 0 {
		sections = append(sections, "  output {}")
	} else {
		sections = append(sections, "  output {\n"+formatFieldList(c.Output, "    ")+"\n  }")
	}
	return strings.Join(sections, "\n\n")
}

func normalizeCodeBlock(content, baseIndent string) string {
	rawLines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")

	// Trim leading & trailing empty lines
	start := 0
	for start < len(rawLines) && strings.TrimSpace(rawLines[start]) == "" {
		start++
	}
	end := len(rawLines)
	for end > start && strings.TrimSpace(rawLines[end-1]) == "" {
		end--
	}
	if start >= end {
		return ""
	}
	rawLines = rawLines[start:end]

	// Determine minimum common leading whitespace (in spaces, expanding tab -> 2 spaces for measurement)
	minIndent := -1
	for _, l := range rawLines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		w := leadingWidth(l)
		if minIndent < 0 || w < minIndent {
			minIndent = w
		}
	}
	if minIndent < 0 {
		minIndent = 0
	}

	var out []string
	blankStreak := 0
	for _, l := range rawLines {
		trimmedRight := strings.TrimRight(l, " \t")
		if strings.TrimSpace(trimmedRight) == "" {
			blankStreak++
			if blankStreak <= 1 {
				out = append(out, "")
			}
			continue
		}
		blankStreak = 0
		stripped := stripLeadingWidth(trimmedRight, minIndent)
		out = append(out, baseIndent+stripped)
	}
	return strings.Join(out, "\n")
}

func leadingWidth(s string) int {
	w := 0
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' {
			w++
		} else if s[i] == '\t' {
			w += 2
		} else {
			break
		}
	}
	return w
}

func stripLeadingWidth(s string, width int) string {
	removed := 0
	i := 0
	for i < len(s) && removed < width {
		if s[i] == ' ' {
			removed++
			i++
		} else if s[i] == '\t' {
			removed += 2
			i++
		} else {
			break
		}
	}
	return s[i:]
}
