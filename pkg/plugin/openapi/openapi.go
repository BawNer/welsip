package openapi

import (
	"fmt"
	"sort"
	"strings"

	"github.com/BawNer/welsip/pkg/ir"
	"github.com/BawNer/welsip/pkg/plugin"
)

// Plugin generates docs/openapi.yaml (OpenAPI 3.1.0) from <route>, <contract>, and <entity> IR.
type Plugin struct{}

func New() *Plugin { return &Plugin{} }

func (p *Plugin) Name() string { return "openapi" }

func (p *Plugin) BlockTypes() []string { return nil }

func (p *Plugin) Generate(ctx *plugin.Context) (*plugin.Output, error) {
	var b strings.Builder
	b.WriteString("openapi: 3.1.0\n")
	b.WriteString("info:\n")
	b.WriteString(fmt.Sprintf("  title: %s API\n", ctx.Project.ModulePath))
	b.WriteString("  version: 0.1.0\n")

	// Group routes by path
	byPath := map[string][]ir.Feature{}
	var paths []string
	for _, f := range ctx.Project.Features {
		if f.Route == nil {
			continue
		}
		if _, ok := byPath[f.Route.Path]; !ok {
			paths = append(paths, f.Route.Path)
		}
		byPath[f.Route.Path] = append(byPath[f.Route.Path], f)
	}
	sort.Strings(paths)

	b.WriteString("paths:\n")
	if len(paths) == 0 {
		b.WriteString("  {}\n")
	}
	for _, pth := range paths {
		b.WriteString(fmt.Sprintf("  %s:\n", pth))
		for _, f := range byPath[pth] {
			method := strings.ToLower(f.Route.Method)
			b.WriteString(fmt.Sprintf("    %s:\n", method))
			b.WriteString(fmt.Sprintf("      operationId: %s\n", f.Name))

			// Path/query/header params and requestBody fields
			var params []ir.Field
			var bodyFields []ir.Field
			isMP := f.Route.Content == "multipart"
			if f.Contract != nil {
				for _, fld := range f.Contract.Input {
					if strings.HasPrefix(fld.From, "file.") || strings.HasPrefix(fld.From, "form.") {
						isMP = true
						bodyFields = append(bodyFields, fld)
					} else if strings.HasPrefix(fld.From, "auth.") {
						continue
					} else if fld.From != "" {
						params = append(params, fld)
					} else {
						bodyFields = append(bodyFields, fld)
					}
				}
			}

			if len(params) > 0 {
				b.WriteString("      parameters:\n")
				for _, fld := range params {
					parts := strings.SplitN(fld.From, ".", 2)
					inLoc := "query"
					paramName := fld.JSONName
					if len(parts) == 2 {
						inLoc = parts[0]
						paramName = parts[1]
					}
					req := inLoc == "path" || containsRule(fld.Validate, "required")
					b.WriteString(fmt.Sprintf("        - name: %s\n", paramName))
					b.WriteString(fmt.Sprintf("          in: %s\n", inLoc))
					b.WriteString(fmt.Sprintf("          required: %t\n", req))
					b.WriteString("          schema:\n")
					b.WriteString(fmt.Sprintf("            type: %s\n", goTypeToOpenAPI(fld.Type)))
				}
			}

			if len(bodyFields) > 0 && f.Route.Method != "GET" && f.Route.Method != "DELETE" {
				b.WriteString("      requestBody:\n")
				b.WriteString("        required: true\n")
				b.WriteString("        content:\n")
				if isMP {
					b.WriteString("          multipart/form-data:\n")
				} else {
					b.WriteString("          application/json:\n")
				}
				b.WriteString("            schema:\n")
				b.WriteString(fmt.Sprintf("              $ref: '#/components/schemas/%sInput'\n", f.Name))
			}

			b.WriteString("      responses:\n")
			b.WriteString(fmt.Sprintf("        '%d':\n", f.Route.Status))
			b.WriteString("          description: Success\n")
			if f.Route.Response == "stream" {
				b.WriteString("          content:\n")
				b.WriteString("            application/octet-stream:\n")
				b.WriteString("              schema:\n")
				b.WriteString("                type: string\n")
				b.WriteString("                format: binary\n")
			} else if f.Contract != nil && f.Contract.OutputType != "" {
				b.WriteString("          content:\n")
				b.WriteString("            application/json:\n")
				b.WriteString("              schema:\n")
				writeTypeRefOrInline(&b, "                ", f.Contract.OutputType)
			} else if f.Contract != nil && len(f.Contract.Output) > 0 {
				b.WriteString("          content:\n")
				b.WriteString("            application/json:\n")
				b.WriteString("              schema:\n")
				b.WriteString(fmt.Sprintf("                $ref: '#/components/schemas/%sOutput'\n", f.Name))
			}
		}
	}

	// Components / Schemas
	b.WriteString("components:\n")
	b.WriteString("  schemas:\n")
	for _, df := range ctx.Project.Domain {
		for _, ent := range df.Entities {
			writeSchema(&b, ent.Name, ent.Fields)
		}
	}
	for _, f := range ctx.Project.Features {
		if f.Contract == nil {
			continue
		}
		var bodyIn []ir.Field
		for _, fld := range f.Contract.Input {
			if fld.From == "" || strings.HasPrefix(fld.From, "file.") || strings.HasPrefix(fld.From, "form.") {
				bodyIn = append(bodyIn, fld)
			}
		}
		if len(bodyIn) > 0 {
			writeSchema(&b, f.Name+"Input", bodyIn)
		}
		if len(f.Contract.Output) > 0 && (f.Route == nil || f.Route.Response != "stream") {
			writeSchema(&b, f.Name+"Output", f.Contract.Output)
		}
	}

	return &plugin.Output{
		Files: []plugin.GeneratedFile{
			{
				RelPath: "docs/openapi.yaml",
				Content: b.String(),
				IsGo:    false,
			},
		},
	}, nil
}

func writeSchema(b *strings.Builder, name string, fields []ir.Field) {
	b.WriteString(fmt.Sprintf("    %s:\n", name))
	b.WriteString("      type: object\n")
	b.WriteString("      properties:\n")
	var required []string
	for _, fld := range fields {
		b.WriteString(fmt.Sprintf("        %s:\n", fld.JSONName))
		if strings.Contains(fld.Type, "UploadedFile") || strings.HasPrefix(fld.From, "file.") {
			b.WriteString("          type: string\n")
			b.WriteString("          format: binary\n")
		} else if strings.HasPrefix(fld.Type, "[]") {
			elem := strings.TrimPrefix(fld.Type, "[]")
			b.WriteString("          type: array\n")
			b.WriteString("          items:\n")
			if isPrimitiveGoType(elem) {
				b.WriteString(fmt.Sprintf("            type: %s\n", goTypeToOpenAPI(elem)))
			} else {
				clean := strings.TrimPrefix(elem, "domain.")
				b.WriteString(fmt.Sprintf("            $ref: '#/components/schemas/%s'\n", clean))
			}
		} else if isPrimitiveGoType(fld.Type) {
			b.WriteString(fmt.Sprintf("          type: %s\n", goTypeToOpenAPI(fld.Type)))
		} else {
			clean := strings.TrimPrefix(strings.TrimPrefix(fld.Type, "*"), "domain.")
			b.WriteString(fmt.Sprintf("          $ref: '#/components/schemas/%s'\n", clean))
		}
		if containsRule(fld.Validate, "required") || containsRule(fld.Validate, "min=1") {
			required = append(required, fld.JSONName)
		}
	}
	if len(required) > 0 {
		b.WriteString("      required:\n")
		for _, r := range required {
			b.WriteString(fmt.Sprintf("        - %s\n", r))
		}
	}
}

func writeTypeRefOrInline(b *strings.Builder, indent, goType string) {
	t := strings.TrimSpace(goType)
	if strings.HasPrefix(t, "[]") {
		elem := strings.TrimSpace(strings.TrimPrefix(t, "[]"))
		b.WriteString(indent + "type: array\n")
		b.WriteString(indent + "items:\n")
		writeTypeRefOrInline(b, indent+"  ", elem)
		return
	}
	if isPrimitiveGoType(t) {
		b.WriteString(fmt.Sprintf("%stype: %s\n", indent, goTypeToOpenAPI(t)))
		return
	}
	clean := strings.TrimPrefix(t, "*")
	if dot := strings.LastIndexByte(clean, '.'); dot >= 0 {
		clean = clean[dot+1:]
	}
	b.WriteString(fmt.Sprintf("%s$ref: '#/components/schemas/%s'\n", indent, clean))
}

func isPrimitiveGoType(t string) bool {
	switch t {
	case "string", "int", "int32", "int64", "uint", "uint64", "float32", "float64", "bool", "time.Time":
		return true
	default:
		return false
	}
}

func goTypeToOpenAPI(t string) string {
	switch t {
	case "int", "int32", "int64", "uint", "uint64":
		return "integer"
	case "float32", "float64":
		return "number"
	case "bool":
		return "boolean"
	default:
		return "string"
	}
}

func containsRule(rules []string, target string) bool {
	for _, r := range rules {
		if r == target {
			return true
		}
	}
	return false
}
