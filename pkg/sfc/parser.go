package sfc

import (
	"fmt"
	"os"
	"strings"
	"unicode"
)

// ParseFile reads path and parses it as a .gwan SFC document.
func ParseFile(path string) (*Document, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return Parse(path, string(data))
}

// Parse splits src into SFC blocks while tracking 1-based line coordinates.
func Parse(filePath, src string) (*Document, error) {
	// Normalize CRLF to LF for consistent line tracking.
	src = strings.ReplaceAll(src, "\r\n", "\n")
	doc := &Document{FilePath: filePath}

	p := &parser{
		file: filePath,
		src:  src,
		line: 1,
	}
	if err := p.parseDocument(doc); err != nil {
		return nil, err
	}
	return doc, nil
}

type parser struct {
	file string
	src  string
	pos  int
	line int
}

func (p *parser) eof() bool {
	return p.pos >= len(p.src)
}

func (p *parser) peek() byte {
	if p.eof() {
		return 0
	}
	return p.src[p.pos]
}

func (p *parser) advance(n int) {
	for i := 0; i < n && p.pos < len(p.src); i++ {
		if p.src[p.pos] == '\n' {
			p.line++
		}
		p.pos++
	}
}

func (p *parser) skipWS() {
	for !p.eof() {
		b := p.peek()
		if b == ' ' || b == '\t' || b == '\n' || b == '\r' {
			p.advance(1)
			continue
		}
		break
	}
}

func (p *parser) parseDocument(doc *Document) error {
	for {
		p.skipWS()
		if p.eof() {
			return nil
		}

		// Top-level <!-- ... --> comment
		if strings.HasPrefix(p.src[p.pos:], "<!--") {
			startLine := p.line
			end := strings.Index(p.src[p.pos+4:], "-->")
			if end < 0 {
				return fmt.Errorf("%s:%d: unclosed HTML comment", p.file, startLine)
			}
			p.advance(4 + end + 3)
			continue
		}

		// Top-level // ... line comment
		if strings.HasPrefix(p.src[p.pos:], "//") {
			nl := strings.IndexByte(p.src[p.pos:], '\n')
			if nl < 0 {
				p.advance(len(p.src) - p.pos)
			} else {
				p.advance(nl + 1)
			}
			continue
		}

		if p.peek() != '<' {
			return fmt.Errorf("%s:%d: unexpected content outside SFC block", p.file, p.line)
		}

		// Mismatched closing tag at top level
		if strings.HasPrefix(p.src[p.pos:], "</") {
			return fmt.Errorf("%s:%d: unexpected closing tag outside any block", p.file, p.line)
		}

		blk, err := p.parseBlock()
		if err != nil {
			return err
		}
		doc.Blocks = append(doc.Blocks, blk)
	}
}

func (p *parser) parseBlock() (Block, error) {
	tagLine := p.line
	p.advance(1) // '<'

	nameStart := p.pos
	for !p.eof() && isTagChar(p.peek()) {
		p.advance(1)
	}
	tagName := p.src[nameStart:p.pos]
	if tagName == "" {
		return Block{}, fmt.Errorf("%s:%d: expected tag name after '<'", p.file, tagLine)
	}

	attrs := make(map[string]string)
	selfClosing := false

	for {
		p.skipWS()
		if p.eof() {
			return Block{}, fmt.Errorf("%s:%d: unclosed opening tag <%s>", p.file, tagLine, tagName)
		}
		if strings.HasPrefix(p.src[p.pos:], "/>") {
			selfClosing = true
			p.advance(2)
			break
		}
		if p.peek() == '>' {
			p.advance(1)
			break
		}

		key, val, err := p.parseAttr()
		if err != nil {
			return Block{}, err
		}
		attrs[key] = val
	}

	if selfClosing {
		return Block{
			Type:        tagName,
			Attrs:       attrs,
			TagLine:     tagLine,
			StartLine:   tagLine,
			SelfClosing: true,
		}, nil
	}

	// If immediately followed by a newline, content starts on the next line.
	if p.peek() == '\n' {
		p.advance(1)
	}
	contentStart := p.pos
	startLine := p.line

	closeTag := "</" + tagName + ">"
	closeIdx, err := p.findClosingTag(tagName, closeTag, tagLine)
	if err != nil {
		return Block{}, err
	}

	rawContent := p.src[contentStart:closeIdx]
	// Trim trailing single newline before </tag> while preserving internal structure.
	rawContent = strings.TrimRight(rawContent, " \t")
	rawContent = strings.TrimSuffix(rawContent, "\n")

	// Advance past content + closing tag
	p.advance((closeIdx - p.pos) + len(closeTag))

	return Block{
		Type:        tagName,
		Attrs:       attrs,
		Content:     rawContent,
		TagLine:     tagLine,
		StartLine:   startLine,
		SelfClosing: false,
	}, nil
}

func (p *parser) parseAttr() (string, string, error) {
	attrLine := p.line
	kStart := p.pos
	for !p.eof() && isTagChar(p.peek()) {
		p.advance(1)
	}
	key := p.src[kStart:p.pos]
	if key == "" {
		return "", "", fmt.Errorf("%s:%d: invalid attribute syntax", p.file, attrLine)
	}
	p.skipWS()
	if p.peek() != '=' {
		// Boolean attribute
		return key, "true", nil
	}
	p.advance(1) // '='
	p.skipWS()

	quote := p.peek()
	if quote != '"' && quote != '\'' {
		return "", "", fmt.Errorf("%s:%d: attribute %q value must be quoted", p.file, attrLine, key)
	}
	p.advance(1)
	vStart := p.pos
	for !p.eof() && p.peek() != quote {
		if p.peek() == '\\' {
			p.advance(2)
			continue
		}
		p.advance(1)
	}
	if p.eof() {
		return "", "", fmt.Errorf("%s:%d: unclosed attribute value for %q", p.file, attrLine, key)
	}
	val := p.src[vStart:p.pos]
	p.advance(1) // closing quote
	return key, val, nil
}

// findClosingTag locates </tagName> outside string literals and comments,
// also checking for mismatched </other> tags at line beginnings.
func (p *parser) findClosingTag(tagName, closeTag string, openLine int) (int, error) {
	i := p.pos
	curLine := p.line
	atLineStart := true

	for i < len(p.src) {
		ch := p.src[i]

		// Track Go comments & strings so "</tag>" inside strings doesn't close the block.
		if ch == '"' || ch == '\'' {
			quote := ch
			i++
			for i < len(p.src) {
				if p.src[i] == '\\' {
					i += 2
					continue
				}
				if p.src[i] == '\n' {
					curLine++
				}
				if p.src[i] == quote {
					i++
					break
				}
				i++
			}
			atLineStart = false
			continue
		}
		if ch == '`' {
			i++
			for i < len(p.src) {
				if p.src[i] == '\n' {
					curLine++
				}
				if p.src[i] == '`' {
					i++
					break
				}
				i++
			}
			atLineStart = false
			continue
		}
		if strings.HasPrefix(p.src[i:], "//") {
			for i < len(p.src) && p.src[i] != '\n' {
				i++
			}
			atLineStart = false
			continue
		}
		if strings.HasPrefix(p.src[i:], "/*") {
			i += 2
			for i < len(p.src) && !strings.HasPrefix(p.src[i:], "*/") {
				if p.src[i] == '\n' {
					curLine++
				}
				i++
			}
			if i < len(p.src) {
				i += 2
			}
			atLineStart = false
			continue
		}

		if strings.HasPrefix(p.src[i:], closeTag) {
			return i, nil
		}

		// Detect mismatched closing tag at line start (ignoring whitespace)
		if atLineStart && strings.HasPrefix(p.src[i:], "</") {
			j := i + 2
			for j < len(p.src) && isTagChar(p.src[j]) {
				j++
			}
			other := p.src[i+2 : j]
			if j < len(p.src) && p.src[j] == '>' && other != "" && other != tagName {
				return 0, fmt.Errorf("%s:%d: mismatched closing tag </%s>, expected </%s> (opened at line %d)",
					p.file, curLine, other, tagName, openLine)
			}
		}

		if ch == '\n' {
			curLine++
			atLineStart = true
		} else if ch != ' ' && ch != '\t' {
			atLineStart = false
		}
		i++
	}

	return 0, fmt.Errorf("%s:%d: unclosed <%s> block", p.file, openLine, tagName)
}

func isTagChar(b byte) bool {
	r := rune(b)
	return unicode.IsLetter(r) || unicode.IsDigit(r) || b == '_' || b == '-'
}
