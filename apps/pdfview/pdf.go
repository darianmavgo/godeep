// Package pdfview implements GoDeep's pure-Go PDF viewer (CLI + Gio window).
package pdfview

import (
	"bytes"
	"compress/zlib"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Document holds parsed PDF metadata and extracted page content.
type Document struct {
	Version string
	Title   string
	Author  string
	Pages   []Page
}

// Page represents one PDF page with its MediaBox dimensions and extracted text.
type Page struct {
	Number int
	Width  float64
	Height float64
	Text   string
	Lines  []string
}

// PDF AST value types.
type pdfRef struct {
	num int
	gen int
}

type pdfName string

type pdfDict map[string]any

type pdfArray []any

type pdfStream struct {
	dict pdfDict
	data []byte
}

// Parse parses a PDF byte slice into a Document with metadata and extracted
// page text. It supports indirect objects, dictionaries, arrays, literal and
// hex strings, /FlateDecode streams, /Pages trees, /MediaBox, /Info, and
// content-stream text operators (BT..ET, Tj, TJ, ', ", Td, TD, T*, Tm).
func Parse(data []byte) (*Document, error) {
	hdrIdx := bytes.Index(data, []byte("%PDF-"))
	if hdrIdx < 0 || hdrIdx > 1024 {
		return nil, errors.New("not a PDF file (missing %PDF- header)")
	}
	version := ""
	if end := bytes.IndexAny(data[hdrIdx:], "\r\n"); end > 5 {
		version = strings.TrimSpace(string(data[hdrIdx+5 : hdrIdx+end]))
	}

	objs := parseIndirectObjects(data[hdrIdx:])
	if len(objs) == 0 {
		return nil, errors.New("PDF contains no indirect objects")
	}

	trailer := parseTrailer(data[hdrIdx:])
	doc := &Document{Version: version}

	// Extract /Info metadata (Title, Author).
	if trailer != nil {
		if infoVal, ok := trailer["Info"]; ok {
			if infoDict := resolveDict(objs, infoVal); infoDict != nil {
				doc.Title = decodePDFString(infoDict["Title"])
				doc.Author = decodePDFString(infoDict["Author"])
			}
		}
	}

	// Find /Root catalog.
	var catalog pdfDict
	if trailer != nil {
		if rootVal, ok := trailer["Root"]; ok {
			catalog = resolveDict(objs, rootVal)
		}
	}
	if catalog == nil {
		for _, v := range objs {
			if d, ok := v.(pdfDict); ok && asName(d["Type"]) == "Catalog" {
				catalog = d
				break
			}
		}
	}
	if catalog == nil {
		return nil, errors.New("PDF missing /Catalog root")
	}

	pagesVal, ok := catalog["Pages"]
	if !ok {
		return nil, errors.New("PDF catalog missing /Pages")
	}

	var pages []Page
	visited := make(map[int]bool)
	collectPages(objs, pagesVal, [4]float64{0, 0, 612, 792}, visited, &pages)
	doc.Pages = pages
	return doc, nil
}

func collectPages(objs map[int]any, val any, inheritedBox [4]float64, visited map[int]bool, out *[]Page) {
	if ref, ok := val.(pdfRef); ok {
		if visited[ref.num] {
			return
		}
		visited[ref.num] = true
	}
	d := resolveDict(objs, val)
	if d == nil {
		return
	}

	box := inheritedBox
	if mb, ok := parseMediaBox(objs, d["MediaBox"]); ok {
		box = mb
	}

	typ := asName(d["Type"])
	if typ == "Pages" {
		if kids := resolveArray(objs, d["Kids"]); kids != nil {
			for _, kid := range kids {
				collectPages(objs, kid, box, visited, out)
			}
		}
		return
	}
	if typ == "Page" || d["Contents"] != nil {
		text := extractPageText(objs, d["Contents"])
		lines := splitLines(text)
		*out = append(*out, Page{
			Number: len(*out) + 1,
			Width:  box[2] - box[0],
			Height: box[3] - box[1],
			Text:   text,
			Lines:  lines,
		})
	}
}

func parseMediaBox(objs map[int]any, val any) ([4]float64, bool) {
	arr := resolveArray(objs, val)
	if len(arr) != 4 {
		return [4]float64{}, false
	}
	var box [4]float64
	for i := 0; i < 4; i++ {
		f, ok := asFloat(arr[i])
		if !ok {
			return [4]float64{}, false
		}
		box[i] = f
	}
	return box, true
}

func extractPageText(objs map[int]any, contentsVal any) string {
	if contentsVal == nil {
		return ""
	}
	var streams []pdfStream
	switch c := contentsVal.(type) {
	case pdfRef:
		if v := objs[c.num]; v != nil {
			if st, ok := v.(pdfStream); ok {
				streams = append(streams, st)
			} else if arr, ok := v.(pdfArray); ok {
				for _, item := range arr {
					if r, ok := item.(pdfRef); ok {
						if st, ok := objs[r.num].(pdfStream); ok {
							streams = append(streams, st)
						}
					}
				}
			}
		}
	case pdfArray:
		for _, item := range c {
			if r, ok := item.(pdfRef); ok {
				if st, ok := objs[r.num].(pdfStream); ok {
					streams = append(streams, st)
				}
			}
		}
	case pdfStream:
		streams = append(streams, c)
	}

	var parts []string
	for _, st := range streams {
		raw, err := decodeStream(st)
		if err != nil {
			continue
		}
		if t := extractTextFromContentStream(raw); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n")
}

func decodeStream(st pdfStream) ([]byte, error) {
	filter := st.dict["Filter"]
	if filter == nil {
		return st.data, nil
	}
	var filters []string
	switch f := filter.(type) {
	case pdfName:
		filters = append(filters, string(f))
	case pdfArray:
		for _, item := range f {
			if n, ok := item.(pdfName); ok {
				filters = append(filters, string(n))
			}
		}
	}
	data := st.data
	for _, name := range filters {
		switch name {
		case "FlateDecode", "Fl":
			zr, err := zlib.NewReader(bytes.NewReader(data))
			if err != nil {
				return nil, err
			}
			out, err := io.ReadAll(zr)
			_ = zr.Close()
			if err != nil {
				return nil, err
			}
			data = out
		default:
			return nil, fmt.Errorf("unsupported PDF filter %q", name)
		}
	}
	return data, nil
}

// extractTextFromContentStream interprets PDF text operators inside BT..ET.
func extractTextFromContentStream(content []byte) string {
	l := &pdfLexer{data: content}
	inText := false
	var operands []any
	var sb strings.Builder

	emit := func(s string) {
		if s == "" {
			return
		}
		sb.WriteString(s)
	}
	newline := func() {
		if sb.Len() > 0 && !strings.HasSuffix(sb.String(), "\n") {
			sb.WriteByte('\n')
		}
	}

	for {
		tok, ok := l.nextToken()
		if !ok {
			break
		}
		op, isOp := tok.(pdfOp)
		if !isOp {
			operands = append(operands, tok)
			continue
		}
		switch string(op) {
		case "BT":
			inText = true
			if sb.Len() > 0 && !strings.HasSuffix(sb.String(), "\n") {
				sb.WriteByte('\n')
			}
		case "ET":
			inText = false
			newline()
		case "Tj":
			if inText && len(operands) >= 1 {
				emit(decodePDFString(operands[len(operands)-1]))
			}
		case "TJ":
			if inText && len(operands) >= 1 {
				if arr, ok := operands[len(operands)-1].(pdfArray); ok {
					for _, item := range arr {
						switch v := item.(type) {
						case string:
							emit(decodePDFString(v))
						case float64:
							// Large negative kerning adjustment represents a word space.
							if v <= -120 {
								emit(" ")
							}
						case int64:
							if v <= -120 {
								emit(" ")
							}
						}
					}
				}
			}
		case "'":
			if inText && len(operands) >= 1 {
				newline()
				emit(decodePDFString(operands[len(operands)-1]))
			}
		case `"`:
			if inText && len(operands) >= 1 {
				newline()
				emit(decodePDFString(operands[len(operands)-1]))
			}
		case "T*":
			if inText {
				newline()
			}
		case "Td", "TD":
			if inText && len(operands) >= 2 {
				if ty, ok := asFloat(operands[len(operands)-1]); ok && ty != 0 {
					newline()
				}
			}
		case "Tm":
			if inText && sb.Len() > 0 && !strings.HasSuffix(sb.String(), "\n") {
				sb.WriteByte('\n')
			}
		}
		operands = operands[:0]
	}
	return strings.TrimSpace(sb.String())
}

// parseIndirectObjects scans `N G obj ... endobj` definitions in data.
func parseIndirectObjects(data []byte) map[int]any {
	objs := make(map[int]any)
	l := &pdfLexer{data: data}
	for {
		l.skipWSAndComments()
		if l.pos >= len(l.data) {
			break
		}
		saved := l.pos
		num, ok1 := l.readInt()
		gen, ok2 := l.readInt()
		_ = gen
		if ok1 && ok2 && l.matchKeyword("obj") {
			val := l.parseValue()
			l.skipWSAndComments()
			if l.matchKeyword("stream") {
				// Per PDF spec, stream keyword is followed by \r\n or \n.
				if l.pos < len(l.data) && l.data[l.pos] == '\r' {
					l.pos++
				}
				if l.pos < len(l.data) && l.data[l.pos] == '\n' {
					l.pos++
				}
				d, _ := val.(pdfDict)
				streamData := l.readStreamData(d)
				val = pdfStream{dict: d, data: streamData}
			}
			objs[int(num)] = val
			// Advance past endobj if present.
			if idx := bytes.Index(l.data[l.pos:], []byte("endobj")); idx >= 0 {
				l.pos += idx + len("endobj")
			}
			continue
		}
		// Not an object header; advance to next line.
		l.pos = saved
		if nl := bytes.IndexAny(l.data[l.pos:], "\r\n"); nl >= 0 {
			l.pos += nl + 1
		} else {
			break
		}
	}
	return objs
}

func parseTrailer(data []byte) pdfDict {
	idx := bytes.LastIndex(data, []byte("trailer"))
	if idx < 0 {
		return nil
	}
	l := &pdfLexer{data: data[idx+len("trailer"):]}
	v := l.parseValue()
	d, _ := v.(pdfDict)
	return d
}

// --- Lexer & Recursive Value Parser ---

type pdfOp string

type pdfLexer struct {
	data []byte
	pos  int
}

func (l *pdfLexer) skipWSAndComments() {
	for l.pos < len(l.data) {
		c := l.data[l.pos]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' || c == 0 {
			l.pos++
			continue
		}
		if c == '%' {
			for l.pos < len(l.data) && l.data[l.pos] != '\n' && l.data[l.pos] != '\r' {
				l.pos++
			}
			continue
		}
		break
	}
}

func (l *pdfLexer) matchKeyword(kw string) bool {
	l.skipWSAndComments()
	if l.pos+len(kw) > len(l.data) {
		return false
	}
	if string(l.data[l.pos:l.pos+len(kw)]) != kw {
		return false
	}
	if l.pos+len(kw) < len(l.data) && !isDelimOrWS(l.data[l.pos+len(kw)]) {
		return false
	}
	l.pos += len(kw)
	return true
}

func (l *pdfLexer) readInt() (int64, bool) {
	l.skipWSAndComments()
	start := l.pos
	if l.pos < len(l.data) && (l.data[l.pos] == '+' || l.data[l.pos] == '-') {
		l.pos++
	}
	digits := l.pos
	for l.pos < len(l.data) && l.data[l.pos] >= '0' && l.data[l.pos] <= '9' {
		l.pos++
	}
	if l.pos == digits || (l.pos < len(l.data) && !isDelimOrWS(l.data[l.pos])) {
		l.pos = start
		return 0, false
	}
	v, err := strconv.ParseInt(string(l.data[start:l.pos]), 10, 64)
	if err != nil {
		l.pos = start
		return 0, false
	}
	return v, true
}

func (l *pdfLexer) readStreamData(d pdfDict) []byte {
	start := l.pos
	if d != nil {
		if length, ok := asInt(d["Length"]); ok && length >= 0 && start+int(length) <= len(l.data) {
			l.pos = start + int(length)
			return append([]byte(nil), l.data[start:l.pos]...)
		}
	}
	idx := bytes.Index(l.data[start:], []byte("endstream"))
	if idx < 0 {
		l.pos = len(l.data)
		return append([]byte(nil), l.data[start:]...)
	}
	end := start + idx
	// Trim trailing \r\n or \n before endstream.
	if end > start && l.data[end-1] == '\n' {
		end--
	}
	if end > start && l.data[end-1] == '\r' {
		end--
	}
	l.pos = start + idx + len("endstream")
	return append([]byte(nil), l.data[start:end]...)
}

func (l *pdfLexer) parseValue() any {
	l.skipWSAndComments()
	if l.pos >= len(l.data) {
		return nil
	}
	c := l.data[l.pos]
	switch {
	case c == '<' && l.pos+1 < len(l.data) && l.data[l.pos+1] == '<':
		return l.parseDict()
	case c == '<':
		return l.parseHexString()
	case c == '(':
		return l.parseLiteralString()
	case c == '[':
		return l.parseArray()
	case c == '/':
		return l.parseName()
	case (c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.':
		return l.parseNumberOrRef()
	default:
		tok := l.readWord()
		switch tok {
		case "true":
			return true
		case "false":
			return false
		case "null":
			return nil
		default:
			return pdfOp(tok)
		}
	}
}

func (l *pdfLexer) nextToken() (any, bool) {
	l.skipWSAndComments()
	if l.pos >= len(l.data) {
		return nil, false
	}
	return l.parseValue(), true
}

func (l *pdfLexer) parseDict() pdfDict {
	l.pos += 2 // skip "<<"
	d := make(pdfDict)
	for {
		l.skipWSAndComments()
		if l.pos >= len(l.data) {
			break
		}
		if l.data[l.pos] == '>' && l.pos+1 < len(l.data) && l.data[l.pos+1] == '>' {
			l.pos += 2
			break
		}
		kVal := l.parseValue()
		k, ok := kVal.(pdfName)
		if !ok {
			break
		}
		v := l.parseValue()
		d[string(k)] = v
	}
	return d
}

func (l *pdfLexer) parseArray() pdfArray {
	l.pos++ // skip '['
	var arr pdfArray
	for {
		l.skipWSAndComments()
		if l.pos >= len(l.data) {
			break
		}
		if l.data[l.pos] == ']' {
			l.pos++
			break
		}
		arr = append(arr, l.parseValue())
	}
	return arr
}

func (l *pdfLexer) parseName() pdfName {
	l.pos++ // skip '/'
	start := l.pos
	for l.pos < len(l.data) && !isDelimOrWS(l.data[l.pos]) {
		l.pos++
	}
	return pdfName(l.data[start:l.pos])
}

func (l *pdfLexer) parseLiteralString() string {
	l.pos++ // skip '('
	var buf bytes.Buffer
	depth := 1
	for l.pos < len(l.data) && depth > 0 {
		c := l.data[l.pos]
		l.pos++
		if c == '\\' && l.pos < len(l.data) {
			esc := l.data[l.pos]
			l.pos++
			switch esc {
			case 'n':
				buf.WriteByte('\n')
			case 'r':
				buf.WriteByte('\r')
			case 't':
				buf.WriteByte('\t')
			case 'b':
				buf.WriteByte('\b')
			case 'f':
				buf.WriteByte('\f')
			case '(', ')', '\\':
				buf.WriteByte(esc)
			case '\r':
				if l.pos < len(l.data) && l.data[l.pos] == '\n' {
					l.pos++
				}
			case '\n':
				// line continuation
			default:
				if esc >= '0' && esc <= '7' {
					oct := []byte{esc}
					for i := 0; i < 2 && l.pos < len(l.data) && l.data[l.pos] >= '0' && l.data[l.pos] <= '7'; i++ {
						oct = append(oct, l.data[l.pos])
						l.pos++
					}
					if v, err := strconv.ParseUint(string(oct), 8, 8); err == nil {
						buf.WriteByte(byte(v))
					}
				} else {
					buf.WriteByte(esc)
				}
			}
			continue
		}
		if c == '(' {
			depth++
			buf.WriteByte(c)
		} else if c == ')' {
			depth--
			if depth > 0 {
				buf.WriteByte(c)
			}
		} else {
			buf.WriteByte(c)
		}
	}
	return buf.String()
}

func (l *pdfLexer) parseHexString() string {
	l.pos++ // skip '<'
	var hexDigits []byte
	for l.pos < len(l.data) && l.data[l.pos] != '>' {
		c := l.data[l.pos]
		l.pos++
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			hexDigits = append(hexDigits, c)
		}
	}
	if l.pos < len(l.data) && l.data[l.pos] == '>' {
		l.pos++
	}
	if len(hexDigits)%2 == 1 {
		hexDigits = append(hexDigits, '0')
	}
	out := make([]byte, hex.DecodedLen(len(hexDigits)))
	n, _ := hex.Decode(out, hexDigits)
	return string(out[:n])
}

func (l *pdfLexer) parseNumberOrRef() any {
	start := l.pos
	word := l.readWord()
	if strings.ContainsRune(word, '.') {
		f, err := strconv.ParseFloat(word, 64)
		if err != nil {
			return pdfOp(word)
		}
		return f
	}
	n, err := strconv.ParseInt(word, 10, 64)
	if err != nil {
		return pdfOp(word)
	}
	// Look ahead for `gen R` indirect reference.
	saved := l.pos
	if gen, ok := l.readInt(); ok && l.matchKeyword("R") {
		return pdfRef{num: int(n), gen: int(gen)}
	}
	l.pos = saved
	_ = start
	return n
}

func (l *pdfLexer) readWord() string {
	start := l.pos
	for l.pos < len(l.data) && !isDelimOrWS(l.data[l.pos]) {
		l.pos++
	}
	return string(l.data[start:l.pos])
}

func isDelimOrWS(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', '\f', 0,
		'(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

func resolveDict(objs map[int]any, v any) pdfDict {
	if r, ok := v.(pdfRef); ok {
		v = objs[r.num]
	}
	if d, ok := v.(pdfDict); ok {
		return d
	}
	if st, ok := v.(pdfStream); ok {
		return st.dict
	}
	return nil
}

func resolveArray(objs map[int]any, v any) pdfArray {
	if r, ok := v.(pdfRef); ok {
		v = objs[r.num]
	}
	arr, _ := v.(pdfArray)
	return arr
}

func asName(v any) string {
	n, _ := v.(pdfName)
	return string(n)
}

func asInt(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case float64:
		return int64(n), true
	default:
		return 0, false
	}
}

func asFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int64:
		return float64(n), true
	default:
		return 0, false
	}
}

func decodePDFString(v any) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	// Handle UTF-16BE BOM (\xfe\xff).
	if len(s) >= 2 && s[0] == 0xfe && s[1] == 0xff {
		b := []byte(s[2:])
		u16 := make([]uint16, 0, len(b)/2)
		for i := 0; i+1 < len(b); i += 2 {
			u16 = append(u16, uint16(b[i])<<8|uint16(b[i+1]))
		}
		return string(utf16.Decode(u16))
	}
	return s
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
}
