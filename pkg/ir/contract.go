package ir

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/BawNer/welsip/pkg/sfc"
	"github.com/BawNer/welsip/runtime/welsiprt"
)

var (
	errLineRe = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)\s*=\s*"((?:\\.|[^"\\])*)"(.*)$`)
)

// ParseEntity parses an <entity name="..."> block into an Entity.
func ParseEntity(file string, blk sfc.Block) (Entity, error) {
	name := strings.TrimSpace(blk.Attrs["name"])
	if name == "" {
		return Entity{}, fmt.Errorf("%s:%d: <entity> requires a non-empty name attribute", file, blk.TagLine)
	}
	fields, imports, err := parseFields(file, blk.Content, blk.StartLine)
	if err != nil {
		return Entity{}, err
	}
	return Entity{
		Name:    name,
		Fields:  fields,
		Imports: imports,
		Line:    blk.TagLine,
		File:    file,
	}, nil
}

// ParseErrors parses an <errors> block into []DomainError.
func ParseErrors(file string, blk sfc.Block) ([]DomainError, error) {
	var out []DomainError
	lines := strings.Split(blk.Content, "\n")
	for idx, raw := range lines {
		lineNum := blk.StartLine + idx
		line := stripLineComment(raw)
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		m := errLineRe.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("%s:%d: invalid error declaration %q (expected Name = \"message\" @http(400))", file, lineNum, line)
		}
		name := m[1]
		msg, err := strconv.Unquote(`"` + m[2] + `"`)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: invalid error message string: %w", file, lineNum, err)
		}
		httpStatus := 400
		rest := strings.TrimSpace(m[3])
		if rest != "" {
			annots := parseAnnotations(rest)
			for _, a := range annots {
				if a.Name == "http" {
					code, convErr := strconv.Atoi(strings.TrimSpace(a.Arg))
					if convErr != nil || code < 100 || code > 599 {
						return nil, fmt.Errorf("%s:%d: invalid @http(%s) status code", file, lineNum, a.Arg)
					}
					httpStatus = code
				}
			}
		}
		out = append(out, DomainError{
			Name:       name,
			Message:    msg,
			HTTPStatus: httpStatus,
			Line:       lineNum,
		})
	}
	return out, nil
}

// ParseContract parses a <contract> block containing imports, input { ... }, and/or output { ... }.
func ParseContract(file string, blk sfc.Block) (*Contract, error) {
	c := &Contract{}
	lines := strings.Split(blk.Content, "\n")

	var mode string // "", "input", "output", "import"
	var buf []string
	var sectionStart int
	importSet := map[string]struct{}{}
	explicitImportSeen := map[string]struct{}{}

	addExplicitImport := func(line, raw string) error {
		spec := strings.TrimSpace(raw)
		if spec == "" {
			return nil
		}
		var alias, impPath string
		if strings.HasPrefix(spec, `"`) {
			unq, err := strconv.Unquote(spec)
			if err != nil {
				return fmt.Errorf("%s:%s: invalid import %q: %w", file, line, raw, err)
			}
			impPath = unq
		} else {
			fields := strings.Fields(spec)
			if len(fields) != 2 {
				return fmt.Errorf("%s:%s: invalid import %q", file, line, raw)
			}
			alias = fields[0]
			unq, err := strconv.Unquote(fields[1])
			if err != nil {
				return fmt.Errorf("%s:%s: invalid import path %q: %w", file, line, fields[1], err)
			}
			impPath = unq
		}
		if _, exists := explicitImportSeen[impPath]; !exists {
			explicitImportSeen[impPath] = struct{}{}
			c.ExplicitImports = append(c.ExplicitImports, ContractImport{Alias: alias, Path: impPath})
			importSet[impPath] = struct{}{}
		}
		return nil
	}

	flushSection := func() error {
		if mode == "" || mode == "import" {
			mode = ""
			buf = nil
			return nil
		}
		fields, imps, err := parseFields(file, strings.Join(buf, "\n"), sectionStart)
		if err != nil {
			return err
		}
		for _, imp := range imps {
			importSet[imp] = struct{}{}
		}
		if mode == "input" {
			c.Input = append(c.Input, fields...)
		} else if mode == "output" {
			c.Output = append(c.Output, fields...)
		}
		mode = ""
		buf = nil
		return nil
	}

	for idx, raw := range lines {
		lineNum := blk.StartLine + idx
		line := strings.TrimSpace(stripLineComment(raw))
		if line == "" {
			if mode == "input" || mode == "output" {
				buf = append(buf, "")
			}
			continue
		}
		if mode == "" {
			switch {
			case line == "input {}" || line == "input{}" || line == "output {}" || line == "output{}":
				// Empty single-line contract block
			case line == "input {" || strings.HasPrefix(line, "input{"):
				mode = "input"
				sectionStart = lineNum + 1
			case line == "output {" || strings.HasPrefix(line, "output{"):
				if c.OutputType != "" {
					return nil, fmt.Errorf("%s:%d: duplicate output declaration in <contract>", file, lineNum)
				}
				mode = "output"
				sectionStart = lineNum + 1
			case strings.HasPrefix(line, "output ") && !strings.HasSuffix(line, "{"):
				if c.OutputType != "" || len(c.Output) > 0 {
					return nil, fmt.Errorf("%s:%d: duplicate output declaration in <contract>", file, lineNum)
				}
				outType := strings.TrimSpace(strings.TrimPrefix(line, "output"))
				if outType == "" {
					return nil, fmt.Errorf("%s:%d: expected type expression after 'output'", file, lineNum)
				}
				c.OutputType = outType
				detectImports(outType, importSet)
			case line == "import (" || line == "import(":
				mode = "import"
				sectionStart = lineNum + 1
			case strings.HasPrefix(line, "import "):
				if err := addExplicitImport(strconv.Itoa(lineNum), strings.TrimSpace(strings.TrimPrefix(line, "import"))); err != nil {
					return nil, err
				}
			default:
				return nil, fmt.Errorf("%s:%d: unexpected token %q in <contract> (expected 'import', 'input {' or 'output {')", file, lineNum, line)
			}
			continue
		}
		if mode == "import" {
			if line == ")" {
				mode = ""
				continue
			}
			if err := addExplicitImport(strconv.Itoa(lineNum), line); err != nil {
				return nil, err
			}
			continue
		}
		if line == "}" {
			if err := flushSection(); err != nil {
				return nil, err
			}
			continue
		}
		buf = append(buf, raw)
	}

	if mode != "" {
		return nil, fmt.Errorf("%s:%d: unclosed %s block in <contract>", file, sectionStart-1, mode)
	}
	for imp := range importSet {
		c.Imports = append(c.Imports, imp)
	}
	return c, nil
}

// ParseRoute parses a <route method="..." path="..." status="..." /> block.
func ParseRoute(file string, blk sfc.Block) (*Route, error) {
	method := strings.ToUpper(strings.TrimSpace(blk.Attrs["method"]))
	path := strings.TrimSpace(blk.Attrs["path"])
	if method == "" {
		return nil, fmt.Errorf("%s:%d: <route> requires method attribute", file, blk.TagLine)
	}
	if path == "" || !strings.HasPrefix(path, "/") {
		return nil, fmt.Errorf("%s:%d: <route> requires path attribute starting with '/'", file, blk.TagLine)
	}
	status := 200
	if rawStatus := strings.TrimSpace(blk.Attrs["status"]); rawStatus != "" {
		code, err := strconv.Atoi(rawStatus)
		if err != nil || code < 100 || code > 599 {
			return nil, fmt.Errorf("%s:%d: invalid route status %q", file, blk.TagLine, rawStatus)
		}
		status = code
	}
	rateLimit := strings.TrimSpace(blk.Attrs["rateLimit"])
	if rateLimit != "" {
		if _, _, err := welsiprt.ParseRateLimit(rateLimit); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", file, blk.TagLine, err)
		}
	}
	rateLimitBy := strings.ToLower(strings.TrimSpace(blk.Attrs["rateLimitBy"]))
	switch rateLimitBy {
	case "", "ip", "user", "user_or_ip":
	default:
		return nil, fmt.Errorf("%s:%d: invalid <route> rateLimitBy %q (expected ip, user, or user_or_ip)", file, blk.TagLine, rateLimitBy)
	}
	content := strings.ToLower(strings.TrimSpace(blk.Attrs["content"]))
	switch content {
	case "", "json", "multipart":
	default:
		return nil, fmt.Errorf("%s:%d: invalid <route> content %q (expected json or multipart)", file, blk.TagLine, content)
	}
	maxMemory := strings.TrimSpace(blk.Attrs["maxMemory"])
	if maxMemory != "" {
		if _, err := welsiprt.ParseSizeBytes(maxMemory); err != nil {
			return nil, fmt.Errorf("%s:%d: invalid <route> maxMemory %q: %w", file, blk.TagLine, maxMemory, err)
		}
	}
	maxBody := strings.TrimSpace(blk.Attrs["maxBody"])
	if maxBody != "" {
		if _, err := welsiprt.ParseSizeBytes(maxBody); err != nil {
			return nil, fmt.Errorf("%s:%d: invalid <route> maxBody %q: %w", file, blk.TagLine, maxBody, err)
		}
	}
	response := strings.ToLower(strings.TrimSpace(blk.Attrs["response"]))
	switch response {
	case "", "json", "stream":
	default:
		return nil, fmt.Errorf("%s:%d: invalid <route> response %q (expected json or stream)", file, blk.TagLine, response)
	}
	meta := strings.ToLower(strings.TrimSpace(blk.Attrs["meta"]))
	switch meta {
	case "", "auto", "none", "always":
	default:
		return nil, fmt.Errorf("%s:%d: invalid <route> meta %q (expected auto, none, or always)", file, blk.TagLine, meta)
	}
	allowEmptyBody := false
	if rawAEB := strings.TrimSpace(blk.Attrs["allowEmptyBody"]); rawAEB != "" {
		bVal, err := strconv.ParseBool(rawAEB)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: invalid <route> allowEmptyBody %q (expected true or false)", file, blk.TagLine, rawAEB)
		}
		allowEmptyBody = bVal
	}
	cache := strings.TrimSpace(blk.Attrs["cache"])
	if cache != "" {
		if strings.EqualFold(cache, "static") {
			cache = "static"
		} else {
			d, err := time.ParseDuration(cache)
			if err != nil || d <= 0 {
				return nil, fmt.Errorf("%s:%d: invalid <route> cache %q (expected \"static\" or positive Go duration like \"30s\")", file, blk.TagLine, cache)
			}
		}
		if method != "GET" && method != "HEAD" {
			return nil, fmt.Errorf("%s:%d: <route> cache is only supported on GET/HEAD routes (got %s)", file, blk.TagLine, method)
		}
		if response == "stream" {
			return nil, fmt.Errorf("%s:%d: <route> cache is incompatible with response=\"stream\"", file, blk.TagLine)
		}
	}
	cacheSWR := strings.TrimSpace(blk.Attrs["swr"])
	if cacheSWR != "" {
		if cache == "" {
			return nil, fmt.Errorf("%s:%d: <route> swr requires cache attribute", file, blk.TagLine)
		}
		if cache == "static" {
			return nil, fmt.Errorf("%s:%d: <route> swr is not allowed with cache=\"static\"", file, blk.TagLine)
		}
		d, err := time.ParseDuration(cacheSWR)
		if err != nil || d <= 0 {
			return nil, fmt.Errorf("%s:%d: invalid <route> swr %q (expected positive Go duration)", file, blk.TagLine, cacheSWR)
		}
	}
	var cacheVary []string
	hasVaryAuth := false
	if rawVary := strings.TrimSpace(blk.Attrs["vary"]); rawVary != "" {
		if cache == "" {
			return nil, fmt.Errorf("%s:%d: <route> vary requires cache attribute", file, blk.TagLine)
		}
		seenVary := make(map[string]bool)
		for _, tok := range strings.Split(rawVary, ",") {
			tok = strings.TrimSpace(tok)
			if tok == "" {
				continue
			}
			low := strings.ToLower(tok)
			var norm string
			switch {
			case low == "query":
				norm = "query"
			case low == "auth":
				norm = "auth"
				hasVaryAuth = true
			case strings.HasPrefix(low, "header:"):
				hdr := strings.TrimSpace(tok[len("header:"):])
				if hdr == "" {
					return nil, fmt.Errorf("%s:%d: invalid <route> vary token %q (header name required)", file, blk.TagLine, tok)
				}
				norm = "header:" + hdr
			default:
				return nil, fmt.Errorf("%s:%d: invalid <route> vary token %q (expected query, auth, or header:<Name>)", file, blk.TagLine, tok)
			}
			if !seenVary[norm] {
				seenVary[norm] = true
				cacheVary = append(cacheVary, norm)
			}
		}
	}
	if cache != "" && strings.TrimSpace(blk.Attrs["auth"]) != "" && !hasVaryAuth {
		return nil, fmt.Errorf("%s:%d: <route> with auth and cache requires vary=\"auth\" to prevent cross-user cache leaks", file, blk.TagLine)
	}
	var invalidateOn []string
	if rawInv := strings.TrimSpace(blk.Attrs["invalidateOn"]); rawInv != "" {
		if cache == "" {
			return nil, fmt.Errorf("%s:%d: <route> invalidateOn requires cache attribute", file, blk.TagLine)
		}
		for _, topic := range strings.Split(rawInv, ",") {
			topic = strings.TrimSpace(topic)
			if topic != "" {
				invalidateOn = append(invalidateOn, topic)
			}
		}
	}
	return &Route{
		Method:         method,
		Path:           path,
		Status:         status,
		Auth:           strings.TrimSpace(blk.Attrs["auth"]),
		RateLimit:      rateLimit,
		RateLimitBy:    rateLimitBy,
		Content:        content,
		MaxMemory:      maxMemory,
		MaxBody:        maxBody,
		Response:       response,
		Meta:           meta,
		AllowEmptyBody: allowEmptyBody,
		Cache:          cache,
		CacheSWR:       cacheSWR,
		CacheVary:      cacheVary,
		InvalidateOn:   invalidateOn,
		Line:           blk.TagLine,
	}, nil
}

// ParseCron parses a <cron every="1m" /> block.
func ParseCron(file string, blk sfc.Block) (*CronDef, error) {
	every := strings.TrimSpace(blk.Attrs["every"])
	if every == "" {
		return nil, fmt.Errorf("%s:%d: <cron> requires every attribute (e.g. '30s', '5m')", file, blk.TagLine)
	}
	d, err := time.ParseDuration(every)
	if err != nil || d <= 0 {
		return nil, fmt.Errorf("%s:%d: invalid <cron> duration %q", file, blk.TagLine, every)
	}
	return &CronDef{Every: every, Line: blk.TagLine}, nil
}

// ParseSubscribe parses a <subscribe topic="order.created" async="true" /> block.
func ParseSubscribe(file string, blk sfc.Block) (*SubscribeDef, error) {
	topic := strings.TrimSpace(blk.Attrs["topic"])
	if topic == "" {
		return nil, fmt.Errorf("%s:%d: <subscribe> requires topic attribute", file, blk.TagLine)
	}
	asyncMode := false
	if rawAsync := strings.TrimSpace(blk.Attrs["async"]); rawAsync != "" {
		v, err := strconv.ParseBool(rawAsync)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: invalid <subscribe> async %q (expected true or false)", file, blk.TagLine, rawAsync)
		}
		asyncMode = v
	}
	return &SubscribeDef{Topic: topic, Async: asyncMode, Line: blk.TagLine}, nil
}

// ParseRPC parses an <rpc service="OrdersService" method="CreateOrder" /> block.
func ParseRPC(file string, blk sfc.Block, defaultMethod string) (*RPCDef, error) {
	svc := strings.TrimSpace(blk.Attrs["service"])
	if svc == "" {
		return nil, fmt.Errorf("%s:%d: <rpc> requires service attribute", file, blk.TagLine)
	}
	method := strings.TrimSpace(blk.Attrs["method"])
	if method == "" {
		method = defaultMethod
	}
	return &RPCDef{Service: svc, Method: method, Line: blk.TagLine}, nil
}

// ParseStore parses a <store port="..." entity="..." key="..." /> block.
func ParseStore(file string, blk sfc.Block) (StoreDef, error) {
	port := strings.TrimSpace(blk.Attrs["port"])
	entity := strings.TrimSpace(blk.Attrs["entity"])
	key := strings.TrimSpace(blk.Attrs["key"])
	if port == "" {
		return StoreDef{}, fmt.Errorf("%s:%d: <store> requires port attribute", file, blk.TagLine)
	}
	if entity == "" {
		return StoreDef{}, fmt.Errorf("%s:%d: <store> requires entity attribute", file, blk.TagLine)
	}
	if key == "" {
		key = "ID"
	}
	return StoreDef{
		Port:   port,
		Entity: entity,
		Key:    key,
		Line:   blk.TagLine,
	}, nil
}

func parseFields(file, content string, startLine int) ([]Field, []string, error) {
	var fields []Field
	importSet := map[string]struct{}{}
	lines := strings.Split(content, "\n")

	for idx, raw := range lines {
		lineNum := startLine + idx
		line := strings.TrimSpace(stripLineComment(raw))
		if line == "" {
			continue
		}

		// Split annotations starting at first '@' outside quotes
		annIdx := findAtOutsideQuotes(line)
		declPart := line
		annotPart := ""
		if annIdx >= 0 {
			declPart = strings.TrimSpace(line[:annIdx])
			annotPart = strings.TrimSpace(line[annIdx:])
		}

		parts := strings.Fields(declPart)
		if len(parts) < 2 {
			return nil, nil, fmt.Errorf("%s:%d: invalid field declaration %q (expected 'Name Type')", file, lineNum, line)
		}
		name := parts[0]
		typ := strings.Join(parts[1:], " ")

		detectImports(typ, importSet)

		defaultJSON := ToSnakeCase(name)
		f := Field{
			Name:     name,
			Type:     typ,
			JSONName: defaultJSON,
			JSONTag:  defaultJSON,
			Line:     lineNum,
		}

		hasExplicitJSON := false
		fieldMsg := ""
		if annotPart != "" {
			f.Annotations = parseAnnotations(annotPart)
			addRule := func(rule, param, msg string) {
				canonical := rule
				if param != "" {
					canonical = rule + "=" + param
				}
				f.Validate = append(f.Validate, canonical)
				f.ValidationRules = append(f.ValidationRules, ValidationRule{
					Rule:    rule,
					Param:   param,
					Message: msg,
				})
			}
			for _, a := range f.Annotations {
				switch a.Name {
				case "json":
					if a.Arg != "" {
						hasExplicitJSON = true
						f.JSONTag = a.Arg
						if a.Arg != "-" {
							f.JSONName = a.Arg
						}
					}
				case "from":
					f.From = a.Arg
				case "msg":
					fieldMsg = a.Arg
				case "validate":
					for _, rule := range strings.Split(a.Arg, ",") {
						rule = strings.TrimSpace(rule)
						if rule == "" {
							continue
						}
						if rName, rParam, hasEq := strings.Cut(rule, "="); hasEq {
							addRule(strings.TrimSpace(rName), strings.TrimSpace(rParam), "")
						} else {
							addRule(rule, "", "")
						}
					}
				case "required", "email":
					msg := parseOptionalMsg(a.Arg)
					addRule(a.Name, "", msg)
				case "min", "max":
					param, msg := parseParamAndMsg(a.Arg)
					if param == "" {
						return nil, nil, fmt.Errorf("%s:%d: @%s requires a numeric parameter", file, lineNum, a.Name)
					}
					addRule(a.Name, param, msg)
				case "normalize":
					for _, rule := range strings.Split(a.Arg, ",") {
						rule = strings.ToLower(strings.TrimSpace(rule))
						if rule == "" {
							continue
						}
						switch rule {
						case "trim", "lower", "upper":
							f.Normalize = append(f.Normalize, rule)
						default:
							return nil, nil, fmt.Errorf("%s:%d: invalid @normalize rule %q (expected trim, lower, or upper)", file, lineNum, rule)
						}
					}
				}
			}
		}
		if fieldMsg != "" {
			for i := range f.ValidationRules {
				if f.ValidationRules[i].Message == "" {
					f.ValidationRules[i].Message = fieldMsg
				}
			}
		}
		if f.From != "" && !hasExplicitJSON {
			f.JSONTag = "-"
		}

		fields = append(fields, f)
	}

	var imports []string
	for imp := range importSet {
		imports = append(imports, imp)
	}
	return fields, imports, nil
}

func detectImports(typ string, set map[string]struct{}) {
	if strings.Contains(typ, "time.") {
		set["time"] = struct{}{}
	}
	if strings.Contains(typ, "welsiprt.") {
		set["github.com/BawNer/welsip/runtime/welsiprt"] = struct{}{}
	}
}

func parseAnnotations(s string) []Annotation {
	var out []Annotation
	i := 0
	for i < len(s) {
		if s[i] != '@' {
			i++
			continue
		}
		startName := i + 1
		endName := startName
		for endName < len(s) && (isIdentByte(s[endName]) && (endName > startName || !unicode.IsDigit(rune(s[endName])))) {
			endName++
		}
		if endName == startName {
			i++
			continue
		}
		name := s[startName:endName]
		arg := ""
		nextIdx := endName
		if nextIdx < len(s) && s[nextIdx] == '(' {
			closeIdx := findMatchingParenOutsideQuotes(s, nextIdx)
			if closeIdx > nextIdx {
				rawArg := strings.TrimSpace(s[nextIdx+1 : closeIdx])
				arg = unquoteIfSingleString(rawArg)
				nextIdx = closeIdx + 1
			}
		}
		out = append(out, Annotation{Name: name, Arg: arg})
		i = nextIdx
	}
	return out
}

func isIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func findMatchingParenOutsideQuotes(s string, openIdx int) int {
	depth := 1
	var quote byte
	for i := openIdx + 1; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if ch == '\\' {
				i++
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == '(' {
			depth++
		} else if ch == ')' {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func unquoteIfSingleString(arg string) string {
	if len(arg) < 2 {
		return arg
	}
	q := arg[0]
	if q != '"' && q != '\'' {
		return arg
	}
	// Only unquote if the opening quote extends cleanly to the final byte.
	for i := 1; i < len(arg); i++ {
		if arg[i] == '\\' {
			i++
			continue
		}
		if arg[i] == q {
			if i != len(arg)-1 {
				return arg
			}
			if unq, err := strconv.Unquote(arg); err == nil {
				return unq
			}
			return arg[1 : len(arg)-1]
		}
	}
	return arg
}

func parseOptionalMsg(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "msg=") {
		s = strings.TrimSpace(strings.TrimPrefix(s, "msg="))
		return unquoteIfSingleString(s)
	}
	return unquoteIfSingleString(s)
}

func parseParamAndMsg(raw string) (string, string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", ""
	}
	comma := findCommaOutsideQuotes(s)
	if comma < 0 {
		return strings.Trim(s, `"'`), ""
	}
	param := strings.Trim(strings.TrimSpace(s[:comma]), `"'`)
	rest := strings.TrimSpace(s[comma+1:])
	msg := parseOptionalMsg(rest)
	return param, msg
}

func findCommaOutsideQuotes(s string) int {
	var quote byte
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if ch == '\\' {
				i++
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == ',' {
			return i
		}
	}
	return -1
}

func findAtOutsideQuotes(s string) int {
	var quote byte
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if ch == '\\' {
				i++
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == '@' {
			return i
		}
	}
	return -1
}

func stripLineComment(line string) string {
	var quote byte
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if quote != 0 {
			if ch == '\\' {
				i++
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' || ch == '`' {
			quote = ch
			continue
		}
		if ch == '/' && i+1 < len(line) && line[i+1] == '/' {
			return line[:i]
		}
	}
	return line
}

// ToSnakeCase converts CamelCase/PascalCase identifiers like "UserID" or "OrderItem" to snake_case.
func ToSnakeCase(s string) string {
	runes := []rune(s)
	var b strings.Builder
	for i, r := range runes {
		if unicode.IsUpper(r) {
			if i > 0 {
				prev := runes[i-1]
				nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
				if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower) {
					b.WriteByte('_')
				}
			}
			b.WriteRune(unicode.ToLower(r))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ToPascalCase converts snake_case / kebab-case paths into PascalCase names.
func ToPascalCase(s string) string {
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return r == '_' || r == '-' || r == '/' || r == '.'
	})
	var b strings.Builder
	for _, p := range parts {
		if p == "" {
			continue
		}
		runes := []rune(p)
		runes[0] = unicode.ToUpper(runes[0])
		b.WriteString(string(runes))
	}
	return b.String()
}
