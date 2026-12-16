package welsiprt

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"sync"
	"unicode/utf16"
	"unicode/utf8"
)

// JSONBytesUnmarshaler is implemented by compile-time generated DTOs and domain entities
// for zero-reflection JSON decoding.
type JSONBytesUnmarshaler interface {
	UnmarshalJSONBytes(data []byte) error
}

var jsonDecBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 1024)
		return &b
	},
}

func acquireJSONDecBuf() *[]byte {
	return jsonDecBufPool.Get().(*[]byte)
}

func releaseJSONDecBuf(bp *[]byte) {
	if bp == nil || cap(*bp) > 64<<10 {
		return
	}
	*bp = (*bp)[:0]
	jsonDecBufPool.Put(bp)
}

func readBodyPooled(r *http.Request, maxBytes int64) (*[]byte, []byte, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBodyBytes
	}
	if r.ContentLength > maxBytes {
		return nil, nil, ErrBodyTooLarge
	}
	bp := acquireJSONDecBuf()
	buf := (*bp)[:0]
	if r.ContentLength > 0 && int64(cap(buf)) < r.ContentLength+1 && r.ContentLength <= 64<<10 {
		buf = make([]byte, 0, int(r.ContentLength)+1)
	}
	for {
		if len(buf) == cap(buf) {
			nextCap := cap(buf) * 2
			if nextCap < 1024 {
				nextCap = 1024
			}
			if int64(nextCap) > maxBytes+1 {
				nextCap = int(maxBytes) + 1
			}
			nb := make([]byte, len(buf), nextCap)
			copy(nb, buf)
			buf = nb
		}
		n, err := r.Body.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if int64(len(buf)) > maxBytes {
			*bp = buf
			releaseJSONDecBuf(bp)
			return nil, nil, ErrBodyTooLarge
		}
		if err != nil {
			if err == io.EOF {
				break
			}
			*bp = buf
			releaseJSONDecBuf(bp)
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				return nil, nil, ErrBodyTooLarge
			}
			return nil, nil, ErrInvalidJSON.WithMessage("invalid JSON: " + err.Error())
		}
	}
	*bp = buf
	return bp, buf, nil
}

// JSONScanner is a stack-allocatable RFC 8259 JSON byte scanner used by generated DecodeJSON methods.
type JSONScanner struct {
	Data []byte
	Pos  int
}

// SkipWS advances Pos past JSON whitespace characters (' ', '\t', '\r', '\n').
func (sc *JSONScanner) SkipWS() {
	d := sc.Data
	p := sc.Pos
	for p < len(d) {
		switch d[p] {
		case ' ', '\t', '\r', '\n':
			p++
		default:
			sc.Pos = p
			return
		}
	}
	sc.Pos = p
}

// PeekByte skips whitespace and returns the next byte without consuming it, or 0 at EOF.
func (sc *JSONScanner) PeekByte() byte {
	sc.SkipWS()
	if sc.Pos >= len(sc.Data) {
		return 0
	}
	return sc.Data[sc.Pos]
}

// Finish skips trailing whitespace and fails if unexpected trailing JSON tokens exist.
func (sc *JSONScanner) Finish() error {
	sc.SkipWS()
	if sc.Pos < len(sc.Data) {
		return fmt.Errorf("unexpected trailing token at offset %d", sc.Pos)
	}
	return nil
}

// ConsumeNull skips whitespace and consumes a literal "null", returning true if matched.
func (sc *JSONScanner) ConsumeNull() bool {
	sc.SkipWS()
	if sc.Pos+4 <= len(sc.Data) &&
		sc.Data[sc.Pos] == 'n' &&
		sc.Data[sc.Pos+1] == 'u' &&
		sc.Data[sc.Pos+2] == 'l' &&
		sc.Data[sc.Pos+3] == 'l' {
		sc.Pos += 4
		return true
	}
	return false
}

// BeginObject skips whitespace and consumes '{', returning isNull=true if "null" is encountered.
func (sc *JSONScanner) BeginObject() (isNull bool, err error) {
	if sc.ConsumeNull() {
		return true, nil
	}
	if sc.Pos >= len(sc.Data) {
		return false, io.ErrUnexpectedEOF
	}
	if sc.Data[sc.Pos] != '{' {
		return false, fmt.Errorf("expected '{' at offset %d", sc.Pos)
	}
	sc.Pos++
	return false, nil
}

// NextKey reads the next object key (and its separating comma/colon), returning ok=false on '}'.
func (sc *JSONScanner) NextKey(first *bool) (key []byte, ok bool, err error) {
	sc.SkipWS()
	if sc.Pos >= len(sc.Data) {
		return nil, false, io.ErrUnexpectedEOF
	}
	if sc.Data[sc.Pos] == '}' {
		sc.Pos++
		return nil, false, nil
	}
	if !*first {
		if sc.Data[sc.Pos] != ',' {
			return nil, false, fmt.Errorf("expected ',' or '}' at offset %d", sc.Pos)
		}
		sc.Pos++
		sc.SkipWS()
		if sc.Pos >= len(sc.Data) {
			return nil, false, io.ErrUnexpectedEOF
		}
	}
	*first = false

	key, err = sc.scanStringBytes()
	if err != nil {
		return nil, false, err
	}
	sc.SkipWS()
	if sc.Pos >= len(sc.Data) {
		return nil, false, io.ErrUnexpectedEOF
	}
	if sc.Data[sc.Pos] != ':' {
		return nil, false, fmt.Errorf("expected ':' after object key at offset %d", sc.Pos)
	}
	sc.Pos++
	return key, true, nil
}

// BeginArray skips whitespace and consumes '[', returning isNull=true if "null" is encountered.
func (sc *JSONScanner) BeginArray() (isNull bool, err error) {
	if sc.ConsumeNull() {
		return true, nil
	}
	if sc.Pos >= len(sc.Data) {
		return false, io.ErrUnexpectedEOF
	}
	if sc.Data[sc.Pos] != '[' {
		return false, fmt.Errorf("expected '[' at offset %d", sc.Pos)
	}
	sc.Pos++
	return false, nil
}

// NextElem advances past element separators inside an array, returning ok=false on ']'.
func (sc *JSONScanner) NextElem(first *bool) (bool, error) {
	sc.SkipWS()
	if sc.Pos >= len(sc.Data) {
		return false, io.ErrUnexpectedEOF
	}
	if sc.Data[sc.Pos] == ']' {
		sc.Pos++
		return false, nil
	}
	if !*first {
		if sc.Data[sc.Pos] != ',' {
			return false, fmt.Errorf("expected ',' or ']' at offset %d", sc.Pos)
		}
		sc.Pos++
		sc.SkipWS()
		if sc.Pos >= len(sc.Data) {
			return false, io.ErrUnexpectedEOF
		}
	}
	*first = false
	return true, nil
}

// ReadString reads a JSON string value into a freshly allocated Go string (safe beyond pooled buffer lifetime).
func (sc *JSONScanner) ReadString() (string, error) {
	b, err := sc.scanStringBytes()
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (sc *JSONScanner) scanStringBytes() ([]byte, error) {
	sc.SkipWS()
	d := sc.Data
	if sc.Pos >= len(d) {
		return nil, io.ErrUnexpectedEOF
	}
	if d[sc.Pos] != '"' {
		return nil, fmt.Errorf("expected '\"' at offset %d", sc.Pos)
	}
	sc.Pos++
	start := sc.Pos
	p := start
	for p < len(d) {
		c := d[p]
		if c == '"' {
			sc.Pos = p + 1
			return d[start:p], nil
		}
		if c == '\\' {
			sc.Pos = start - 1
			return sc.readEscapedString()
		}
		if c < 0x20 {
			return nil, fmt.Errorf("unescaped control character in JSON string at offset %d", p)
		}
		p++
	}
	return nil, io.ErrUnexpectedEOF
}

func (sc *JSONScanner) readEscapedString() ([]byte, error) {
	d := sc.Data
	sc.Pos++ // skip opening '"'
	var out []byte
	for sc.Pos < len(d) {
		c := d[sc.Pos]
		if c == '"' {
			sc.Pos++
			return out, nil
		}
		if c < 0x20 {
			return nil, fmt.Errorf("unescaped control character in JSON string at offset %d", sc.Pos)
		}
		if c != '\\' {
			out = append(out, c)
			sc.Pos++
			continue
		}
		sc.Pos++
		if sc.Pos >= len(d) {
			return nil, io.ErrUnexpectedEOF
		}
		esc := d[sc.Pos]
		sc.Pos++
		switch esc {
		case '"', '\\', '/':
			out = append(out, esc)
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'u':
			r, err := sc.readHex4()
			if err != nil {
				return nil, err
			}
			if utf16.IsSurrogate(r) && sc.Pos+6 <= len(d) && d[sc.Pos] == '\\' && d[sc.Pos+1] == 'u' {
				saved := sc.Pos
				sc.Pos += 2
				if r2, err2 := sc.readHex4(); err2 == nil {
					r = utf16.DecodeRune(r, r2)
				} else {
					sc.Pos = saved
				}
			}
			var ubuf [utf8.UTFMax]byte
			n := utf8.EncodeRune(ubuf[:], r)
			out = append(out, ubuf[:n]...)
		default:
			return nil, fmt.Errorf("invalid escape '\\%c' at offset %d", esc, sc.Pos-1)
		}
	}
	return nil, io.ErrUnexpectedEOF
}

func (sc *JSONScanner) readHex4() (rune, error) {
	if sc.Pos+4 > len(sc.Data) {
		return 0, io.ErrUnexpectedEOF
	}
	var r rune
	for i := 0; i < 4; i++ {
		c := sc.Data[sc.Pos+i]
		var v rune
		switch {
		case c >= '0' && c <= '9':
			v = rune(c - '0')
		case c >= 'a' && c <= 'f':
			v = rune(c-'a') + 10
		case c >= 'A' && c <= 'F':
			v = rune(c-'A') + 10
		default:
			return 0, fmt.Errorf("invalid \\u escape hex digit at offset %d", sc.Pos+i)
		}
		r = (r << 4) | v
	}
	sc.Pos += 4
	return r, nil
}

// ReadInt64 parses a signed base-10 JSON integer without allocation.
func (sc *JSONScanner) ReadInt64() (int64, error) {
	sc.SkipWS()
	d := sc.Data
	p := sc.Pos
	if p >= len(d) {
		return 0, io.ErrUnexpectedEOF
	}
	neg := false
	if d[p] == '-' {
		neg = true
		p++
		if p >= len(d) {
			return 0, io.ErrUnexpectedEOF
		}
	}
	if d[p] < '0' || d[p] > '9' {
		return 0, fmt.Errorf("expected integer at offset %d", p)
	}
	if d[p] == '0' && p+1 < len(d) && d[p+1] >= '0' && d[p+1] <= '9' {
		return 0, fmt.Errorf("invalid leading zero in integer at offset %d", p)
	}
	limit := uint64(math.MaxInt64)
	if neg {
		limit = uint64(math.MaxInt64) + 1
	}
	var val uint64
	for p < len(d) {
		c := d[p]
		if c < '0' || c > '9' {
			break
		}
		dig := uint64(c - '0')
		if val > limit/10 || (val == limit/10 && dig > limit%10) {
			return 0, fmt.Errorf("integer overflow at offset %d", p)
		}
		val = val*10 + dig
		p++
	}
	if p < len(d) && (d[p] == '.' || d[p] == 'e' || d[p] == 'E') {
		return 0, fmt.Errorf("unexpected fractional/exponent in integer at offset %d", p)
	}
	sc.Pos = p
	if neg {
		if val == uint64(math.MaxInt64)+1 {
			return math.MinInt64, nil
		}
		return -int64(val), nil
	}
	return int64(val), nil
}

// ReadUint64 parses an unsigned base-10 JSON integer without allocation.
func (sc *JSONScanner) ReadUint64() (uint64, error) {
	sc.SkipWS()
	d := sc.Data
	p := sc.Pos
	if p >= len(d) {
		return 0, io.ErrUnexpectedEOF
	}
	if d[p] < '0' || d[p] > '9' {
		return 0, fmt.Errorf("expected unsigned integer at offset %d", p)
	}
	if d[p] == '0' && p+1 < len(d) && d[p+1] >= '0' && d[p+1] <= '9' {
		return 0, fmt.Errorf("invalid leading zero in uint at offset %d", p)
	}
	var val uint64
	for p < len(d) {
		c := d[p]
		if c < '0' || c > '9' {
			break
		}
		dig := uint64(c - '0')
		if val > math.MaxUint64/10 || (val == math.MaxUint64/10 && dig > math.MaxUint64%10) {
			return 0, fmt.Errorf("uint64 overflow at offset %d", p)
		}
		val = val*10 + dig
		p++
	}
	if p < len(d) && (d[p] == '.' || d[p] == 'e' || d[p] == 'E') {
		return 0, fmt.Errorf("unexpected fractional/exponent in uint at offset %d", p)
	}
	sc.Pos = p
	return val, nil
}

// ReadFloat64 scans a JSON number and parses it as float64.
func (sc *JSONScanner) ReadFloat64() (float64, error) {
	raw, err := sc.scanNumberSlice()
	if err != nil {
		return 0, err
	}
	v, err := strconv.ParseFloat(string(raw), 64)
	if err != nil {
		return 0, err
	}
	return v, nil
}

// ReadBool parses a JSON boolean literal ("true" or "false").
func (sc *JSONScanner) ReadBool() (bool, error) {
	sc.SkipWS()
	d := sc.Data
	p := sc.Pos
	if p+4 <= len(d) && d[p] == 't' && d[p+1] == 'r' && d[p+2] == 'u' && d[p+3] == 'e' {
		sc.Pos = p + 4
		return true, nil
	}
	if p+5 <= len(d) && d[p] == 'f' && d[p+1] == 'a' && d[p+2] == 'l' && d[p+3] == 's' && d[p+4] == 'e' {
		sc.Pos = p + 5
		return false, nil
	}
	return false, fmt.Errorf("expected boolean at offset %d", p)
}

func (sc *JSONScanner) scanNumberSlice() ([]byte, error) {
	sc.SkipWS()
	d := sc.Data
	start := sc.Pos
	p := start
	if p >= len(d) {
		return nil, io.ErrUnexpectedEOF
	}
	if d[p] == '-' {
		p++
		if p >= len(d) {
			return nil, io.ErrUnexpectedEOF
		}
	}
	if d[p] < '0' || d[p] > '9' {
		return nil, fmt.Errorf("invalid JSON number at offset %d", p)
	}
	if d[p] == '0' {
		p++
		if p < len(d) && d[p] >= '0' && d[p] <= '9' {
			return nil, fmt.Errorf("invalid leading zero at offset %d", p-1)
		}
	} else {
		for p < len(d) && d[p] >= '0' && d[p] <= '9' {
			p++
		}
	}
	if p < len(d) && d[p] == '.' {
		p++
		if p >= len(d) || d[p] < '0' || d[p] > '9' {
			return nil, fmt.Errorf("invalid fractional number at offset %d", p)
		}
		for p < len(d) && d[p] >= '0' && d[p] <= '9' {
			p++
		}
	}
	if p < len(d) && (d[p] == 'e' || d[p] == 'E') {
		p++
		if p < len(d) && (d[p] == '+' || d[p] == '-') {
			p++
		}
		if p >= len(d) || d[p] < '0' || d[p] > '9' {
			return nil, fmt.Errorf("invalid exponent at offset %d", p)
		}
		for p < len(d) && d[p] >= '0' && d[p] <= '9' {
			p++
		}
	}
	sc.Pos = p
	return d[start:p], nil
}

// ReadRawValue skips any valid JSON value and returns its raw slice inside sc.Data.
func (sc *JSONScanner) ReadRawValue() ([]byte, error) {
	sc.SkipWS()
	start := sc.Pos
	if err := sc.skipValueDepth(0); err != nil {
		return nil, err
	}
	return sc.Data[start:sc.Pos], nil
}

// SkipValue skips over a single valid JSON value (object, array, string, number, bool, or null).
func (sc *JSONScanner) SkipValue() error {
	return sc.skipValueDepth(0)
}

func (sc *JSONScanner) skipValueDepth(depth int) error {
	if depth > 512 {
		return fmt.Errorf("JSON nesting depth exceeded 512 at offset %d", sc.Pos)
	}
	sc.SkipWS()
	if sc.Pos >= len(sc.Data) {
		return io.ErrUnexpectedEOF
	}
	switch sc.Data[sc.Pos] {
	case '{':
		sc.Pos++
		first := true
		for {
			_, ok, err := sc.NextKey(&first)
			if err != nil {
				return err
			}
			if !ok {
				return nil
			}
			if err := sc.skipValueDepth(depth + 1); err != nil {
				return err
			}
		}
	case '[':
		sc.Pos++
		first := true
		for {
			ok, err := sc.NextElem(&first)
			if err != nil {
				return err
			}
			if !ok {
				return nil
			}
			if err := sc.skipValueDepth(depth + 1); err != nil {
				return err
			}
		}
	case '"':
		_, err := sc.scanStringBytes()
		return err
	case 't':
		if bytes.HasPrefix(sc.Data[sc.Pos:], []byte("true")) {
			sc.Pos += 4
			return nil
		}
		return fmt.Errorf("invalid literal at offset %d", sc.Pos)
	case 'f':
		if bytes.HasPrefix(sc.Data[sc.Pos:], []byte("false")) {
			sc.Pos += 5
			return nil
		}
		return fmt.Errorf("invalid literal at offset %d", sc.Pos)
	case 'n':
		if bytes.HasPrefix(sc.Data[sc.Pos:], []byte("null")) {
			sc.Pos += 4
			return nil
		}
		return fmt.Errorf("invalid literal at offset %d", sc.Pos)
	default:
		_, err := sc.scanNumberSlice()
		return err
	}
}

func isAllJSONWS(b []byte) bool {
	for _, c := range b {
		switch c {
		case ' ', '\t', '\r', '\n':
		default:
			return false
		}
	}
	return true
}
