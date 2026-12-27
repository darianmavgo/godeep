package content

import (
	"bytes"
	"cmp"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/htmlindex"
)

// The encodings of documents, scripts, sheets, addresses and forms (Encoding
// Standard; HTML 13.2.3). A page's charset is the name that
// document.characterSet gives, "" for UTF-8.

// lookup finds an encoding by a label, with the name that scripts see.
func lookup(label string) (encoding.Encoding, string) {
	label = strings.Trim(label, "\t\n\f\r ")
	if strings.ContainsFunc(label, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return nil, "" // htmlindex is more lenient
	}
	enc, err := htmlindex.Get(label)
	if err != nil {
		return nil, ""
	}
	name, err := htmlindex.Name(enc)
	if err != nil {
		return nil, ""
	}
	switch name {
	case "gbk", "koi8-r", "koi8-u", "euc-jp", "euc-kr", "iso-2022-jp", "ibm866", "utf-8", "utf-16le", "utf-16be":
		name = strings.ToUpper(name)
	case "big5":
		name = "Big5"
	case "shift_jis":
		name = "Shift_JIS"
	default:
		if strings.HasPrefix(name, "iso-") {
			name = strings.ToUpper(name)
		}
	}
	return enc, name
}

// decodeAs decodes body, as UTF-8 if name isn't known.
func decodeAs(name string, body []byte) string {
	if name == "" || name == "UTF-8" {
		return string(bytes.TrimPrefix(body, []byte("\uFEFF")))
	}
	enc, _ := lookup(name)
	if enc == nil {
		return string(body)
	}
	s, err := enc.NewDecoder().Bytes(body)
	if err != nil {
		return string(body)
	}
	return strings.TrimPrefix(string(s), "\uFEFF")
}

// marked is the encoding that a byte order mark names.
func marked(body []byte) string {
	switch {
	case bytes.HasPrefix(body, []byte("\xEF\xBB\xBF")):
		return "UTF-8"
	case bytes.HasPrefix(body, []byte("\xFE\xFF")):
		return "UTF-16BE"
	case bytes.HasPrefix(body, []byte("\xFF\xFE")):
		return "UTF-16LE"
	}
	return ""
}

var typeCharset = regexp.MustCompile(`(?i);\s*charset\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s;"']+))`)

// charsetOf is the encoding that a Content-Type names.
func charsetOf(contentType string) string {
	m := typeCharset.FindStringSubmatch(contentType)
	if m == nil {
		return ""
	}
	_, name := lookup(m[1] + m[2] + m[3])
	return name
}

var xmlCharset = regexp.MustCompile(`^<\?xml\s[^>]*?encoding\s*=\s*["']([A-Za-z0-9._:-]+)["']`)

var lateMeta = regexp.MustCompile(`(?is)<meta\s[^>]*?charset\s*=\s*["']?\s*([a-z0-9_:.-]+)`)

// metaCharset is the encoding that the start of an HTML page names.
func metaCharset(body []byte) string {
	// DetermineEncoding guesses UTF-8 where it finds no name, but only from
	// bytes that aren't ASCII.
	head := bytes.Map(func(r rune) rune {
		if r >= 0x80 {
			return '?'
		}
		return r
	}, body[:min(len(body), 1024)])
	named := func(b []byte) bool { return bytes.Contains(bytes.ToLower(b), []byte("charset")) }
	if named(head) {
		_, label, _ := charset.DetermineEncoding(head, "")
		if _, name := lookup(label); name != "windows-1252" || lateMeta.Match(head) {
			return name
		}
	}
	// The rest of the head counts too in Chromium, however long.
	rest := body[:min(len(body), 1<<16)]
	if len(rest) <= 1024 || !named(rest) {
		return ""
	}
	if i := bytes.Index(rest, []byte("<body")); i >= 0 {
		rest = rest[:i]
	}
	if i := bytes.Index(rest, []byte("</head")); i >= 0 {
		rest = rest[:i]
	}
	if m := lateMeta.FindSubmatch(rest); m != nil {
		_, name := lookup(string(m[1]))
		return name
	}
	return ""
}

// documentCharset finds the encoding of a document. parent is that of the
// document with the frame it is for, if they are of one origin.
func documentCharset(contentType, docURL string, body []byte, parent string) string {
	if name := marked(body); name != "" {
		return name
	}
	if name := charsetOf(contentType); name != "" {
		return name
	}
	mt := documentType(contentType, body)
	inMarkup := func(name string) string {
		switch name {
		case "UTF-16LE", "UTF-16BE":
			return "UTF-8"
		case "x-user-defined":
			return "windows-1252"
		}
		return name
	}
	switch {
	case strings.HasSuffix(mt, "json"):
		return "UTF-8"
	case mt != "text/html" && IsPage(mt, string(body[:min(len(body), 1024)])), strings.HasSuffix(mt, "xml"):
		if m := xmlCharset.FindSubmatch(body[:min(len(body), 1024)]); m != nil {
			if _, name := lookup(string(m[1])); name != "" {
				return inMarkup(name)
			}
		}
		return "UTF-8"
	case mt == "text/html":
		if name := metaCharset(body); name != "" {
			return inMarkup(name)
		}
	}
	if parent != "" {
		return parent
	}
	if strings.HasPrefix(docURL, "file:") && utf8.Valid(body) {
		return "UTF-8"
	}
	return "windows-1252"
}

// textOf decodes a script or a style sheet. own is the attribute charset of the
// element that asks for it, doc the encoding of the document.
func textOf(dest, contentType string, body []byte, own, doc string) []byte {
	name := marked(body)
	if name == "" {
		name = charsetOf(contentType)
	}
	if name == "" && dest == "style" && bytes.HasPrefix(body, []byte(`@charset "`)) {
		if label, _, ok := bytes.Cut(body[10:min(len(body), 1024)], []byte(`";`)); ok {
			if _, name = lookup(string(label)); strings.HasPrefix(name, "UTF-16") {
				name = "UTF-8"
			}
		}
	}
	if name == "" && own != "" {
		_, name = lookup(own)
	}
	if name == "" {
		name = doc
	}
	if name == "" || name == "UTF-8" {
		return body
	}
	return []byte(decodeAs(name, body))
}

var wide = []rune("。「」、・ヲァィゥェォャュョッーアイウエオカキクケコサシスセソタチツテトナニヌネノハヒフヘホマミムメモヤユヨラリルレロワン゛゜")

// encodeAs encodes s. What the encoding doesn't have becomes a reference such as
// "&#9731;", written by ref.
func encodeAs(name, s string, ref func(string) string) string {
	enc, _ := lookup(name)
	if enc == nil || name == "UTF-8" || strings.HasPrefix(name, "UTF-16") {
		return s
	}
	if name == "ISO-2022-JP" { // which has no half-width katakana (Encoding 12.2.2)
		s = strings.Map(func(r rune) rune {
			if r >= 0xff61 && r <= 0xff9f {
				return wide[r-0xff61]
			}
			return r
		}, s)
	}
	e := enc.NewEncoder()
	if name != "Shift_JIS" && name != "Big5" && name != "EUC-JP" {
		if out, err := e.String(s); err == nil {
			return out
		}
	}
	var b strings.Builder
	run := 0
	flush := func(end int) {
		out, _ := e.String(s[run:end])
		b.WriteString(out)
	}
	for i, r := range s {
		if r < 0x80 {
			continue
		}
		out, err := e.String(string(r))
		switch {
		case name == "Big5" && err == nil && out[0] < 0xa1:
			err = encoding.ErrInvalidUTF8 // of Hong Kong: only for reading
		case name == "EUC-JP" && err == nil && out[0] == 0x8f:
			err = encoding.ErrInvalidUTF8 // JIS X 0212, likewise
		case name == "Shift_JIS" && r == 0x80:
			out, err = "\x80", nil
		case name == "Shift_JIS" && r == '\u00a5':
			out, err = "\\", nil
		case name == "Shift_JIS" && r == '\u203e':
			out, err = "~", nil
		case name == "Shift_JIS" && err == nil && (out[0] == 0xed || out[0] == 0xee):
			// These are there twice, and browsers write IBM's.
			if to, ok := ibmKanji()[r]; ok {
				out = to
			}
		case err == nil:
			continue
		}
		flush(i)
		if run = i + utf8.RuneLen(r); err != nil {
			out = ref("&#" + strconv.Itoa(int(r)) + ";")
		}
		b.WriteString(out)
	}
	flush(len(s))
	return b.String()
}

// ibmKanji is the characters in the last rows of Shift_JIS.
var ibmKanji = sync.OnceValue(func() map[rune]string {
	enc, _ := lookup("shift_jis")
	m := map[rune]string{}
	for lead := 0xfa; lead <= 0xfc; lead++ {
		for trail := 0x40; trail <= 0xfc; trail++ {
			at := string([]byte{byte(lead), byte(trail)})
			if s, err := enc.NewDecoder().String(at); err == nil {
				if r, n := utf8.DecodeRuneInString(s); n == len(s) && r != utf8.RuneError {
					if _, ok := m[r]; !ok {
						m[r] = at
					}
				}
			}
		}
	}
	return m
})

// encodeQuery writes the query of an address in the encoding of the document
// that has it (URL 4.4, query state).
func encodeQuery(name, ref string) string {
	if name == "" || name == "UTF-8" {
		return ref
	}
	rest, hash, hashed := strings.Cut(ref, "#")
	path, query, ok := strings.Cut(rest, "?")
	if !ok || !strings.ContainsFunc(query, func(r rune) bool { return r >= 0x80 }) {
		return ref
	}
	if u, err := url.Parse(strings.TrimSpace(path)); err == nil && u.Scheme != "" {
		switch strings.ToLower(u.Scheme) {
		case "http", "https", "ftp", "file":
		default:
			return ref
		}
	}
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	b.WriteString(path + "?")
	for _, c := range []byte(encodeAs(name, query, func(s string) string { return "%26%23" + s[2:len(s)-1] + "%3B" })) {
		if c <= 0x20 || c > 0x7e || strings.IndexByte("\"#<>'", c) >= 0 {
			b.Write([]byte{'%', hex[c>>4], hex[c&15]})
		} else {
			b.WriteByte(c)
		}
	}
	if hashed {
		b.WriteString("#" + hash)
	}
	return b.String()
}

// Decoded is body as text, by the encoding that it or its Content-Type names, for
// the developer tools.
func Decoded(contentType string, body []byte) string { return decoded(contentType, body, "") }

// DecodedOr is Decoded by the encoding or if nothing names one.
func DecodedOr(contentType string, body []byte, or string) string {
	return decoded(contentType, body, or)
}

// Decoded is the same for a file of p, which has p's encoding if nothing names another.
func (p *Page) Decoded(contentType string, body []byte) string {
	return decoded(contentType, body, p.charset)
}

func decoded(contentType string, body []byte, or string) string {
	name := cmp.Or(marked(body), charsetOf(contentType))
	if name == "" && strings.Contains(strings.ToLower(contentType), "html") {
		name = metaCharset(body)
	}
	return decodeAs(cmp.Or(name, or), body)
}
