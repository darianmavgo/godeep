package content

import (
	"net/url"
	"strings"

	"godeep/pkg/web/fetch"
)

// cssReferrer records the originating external stylesheet URL and its own
// HTTP Referrer-Policy header (which defaults to strict-origin-when-cross-origin,
// independent of the document's <meta name="referrer">).
type cssReferrer struct {
	url    string
	policy string
}

// rewriteStylesheetURLs resolves relative url(...) references inside an
// external CSS stylesheet against sheetURL per CSS Values §4.4 and records
// each resolved http(s) asset URL -> cssReferrer in refs so subsequent fetches
// send the stylesheet URL as Referer (matching Chromium).
func rewriteStylesheetURLs(cssText string, sheetURL *url.URL, sheetPolicy string, refs map[string]cssReferrer) string {
	if sheetURL == nil || cssText == "" {
		return cssText
	}
	if !strings.Contains(cssText, "url(") && !strings.Contains(cssText, "image-set(") && !strings.Contains(strings.ToLower(cssText), "url(") {
		return cssText
	}
	sheetStr := sheetURL.String()
	var b strings.Builder
	b.Grow(len(cssText))
	depth, set := 0, 0 // open parentheses, and those of the image-set() we are in

	n := len(cssText)
	i := 0
	for i < n {
		// Preserve CSS /* ... */ comments verbatim.
		if i+1 < n && cssText[i] == '/' && cssText[i+1] == '*' {
			end := strings.Index(cssText[i+2:], "*/")
			if end < 0 {
				b.WriteString(cssText[i:])
				break
			}
			b.WriteString(cssText[i : i+2+end+2])
			i += 2 + end + 2
			continue
		}
		// Preserve quoted strings outside url(...) verbatim.
		if cssText[i] == '"' || cssText[i] == '\'' {
			q := cssText[i]
			start := i
			i++
			for i < n {
				if cssText[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if cssText[i] == q {
					i++
					break
				}
				i++
			}
			if lit := cssText[start:i]; set > 0 && depth == set && len(lit) > 2 && !hasNonHTTPURLScheme(lit[1:len(lit)-1]) {
				if u, err := url.Parse(lit[1 : len(lit)-1]); err == nil { // it is a url() there
					abs := fetch.Resolve(sheetURL, u)
					if refs != nil {
						refs[abs.String()] = cssReferrer{url: sheetStr, policy: sheetPolicy}
					}
					b.WriteString(`url("` + escapeCSSString(abs.String()) + `")`)
					continue
				}
			}
			b.WriteString(cssText[start:i])
			continue
		}
		// Match url( case-insensitively, not preceded by an identifier character.
		if i+4 <= n && strings.EqualFold(cssText[i:i+4], "url(") && (i == 0 || !isCSSIdentChar(cssText[i-1])) {
			raw, endIdx, ok := parseCSSURLToken(cssText, i+4)
			if !ok {
				b.WriteByte(cssText[i])
				i++
				continue
			}
			trimmed := strings.TrimSpace(raw)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") || hasNonHTTPURLScheme(trimmed) {
				b.WriteString(cssText[i:endIdx])
				i = endIdx
				continue
			}
			if u, err := url.Parse(trimmed); err == nil {
				abs := fetch.Resolve(sheetURL, u)
				absStr := abs.String()
				if refs != nil && (abs.Scheme == "http" || abs.Scheme == "https") {
					refs[absStr] = cssReferrer{url: sheetStr, policy: sheetPolicy}
				}
				b.WriteString(`url("`)
				b.WriteString(escapeCSSString(absStr))
				b.WriteString(`")`)
				i = endIdx
				continue
			}
			b.WriteString(cssText[i:endIdx])
			i = endIdx
			continue
		}
		switch cssText[i] {
		case '(':
			if depth++; set == 0 && i >= 9 && strings.EqualFold(cssText[i-9:i], "image-set") {
				set = depth
			}
		case ')':
			if depth--; depth < set {
				set = 0
			}
		case '{', '}':
			depth, set = 0, 0
		}
		b.WriteByte(cssText[i])
		i++
	}
	return b.String()
}

// clearInlineStylesheetReferrers removes any entries from refs whose URL is
// referenced by an inline <style> block later in cascade order, so the asset
// uses the document URL as Referer instead of an earlier external stylesheet.
func clearInlineStylesheetReferrers(cssText string, docBase *url.URL, refs map[string]cssReferrer) {
	if docBase == nil || len(refs) == 0 || cssText == "" {
		return
	}
	if !strings.Contains(strings.ToLower(cssText), "url(") {
		return
	}
	n := len(cssText)
	for i := 0; i < n; {
		if i+1 < n && cssText[i] == '/' && cssText[i+1] == '*' {
			end := strings.Index(cssText[i+2:], "*/")
			if end < 0 {
				break
			}
			i += 2 + end + 2
			continue
		}
		if cssText[i] == '"' || cssText[i] == '\'' {
			q := cssText[i]
			i++
			for i < n {
				if cssText[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if cssText[i] == q {
					i++
					break
				}
				i++
			}
			continue
		}
		if i+4 <= n && strings.EqualFold(cssText[i:i+4], "url(") && (i == 0 || !isCSSIdentChar(cssText[i-1])) {
			raw, endIdx, ok := parseCSSURLToken(cssText, i+4)
			if !ok {
				i++
				continue
			}
			trimmed := strings.TrimSpace(raw)
			if trimmed != "" && !strings.HasPrefix(trimmed, "#") && !hasNonHTTPURLScheme(trimmed) {
				if u, err := url.Parse(trimmed); err == nil {
					delete(refs, fetch.Resolve(docBase, u).String())
				}
			}
			i = endIdx
			continue
		}
		i++
	}
}

// parseCSSURLToken parses the argument and closing ')' starting immediately
// after "url(" at start. It returns the unquoted raw URL and the index just
// past ')'.
func parseCSSURLToken(s string, start int) (raw string, endIdx int, ok bool) {
	n := len(s)
	i := start
	for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r' || s[i] == '\f') {
		i++
	}
	if i >= n {
		return "", 0, false
	}
	if s[i] == '"' || s[i] == '\'' {
		q := s[i]
		i++
		var val strings.Builder
		closed := false
		for i < n {
			if s[i] == '\\' && i+1 < n {
				val.WriteByte(s[i+1])
				i += 2
				continue
			}
			if s[i] == q {
				i++
				closed = true
				break
			}
			val.WriteByte(s[i])
			i++
		}
		if !closed {
			return "", 0, false
		}
		for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r' || s[i] == '\f') {
			i++
		}
		if i >= n || s[i] != ')' {
			return "", 0, false
		}
		return val.String(), i + 1, true
	}
	valStart := i
	for i < n && s[i] != ')' {
		if s[i] == '\n' || s[i] == '\r' {
			return "", 0, false
		}
		i++
	}
	if i >= n {
		return "", 0, false
	}
	return strings.TrimSpace(s[valStart:i]), i + 1, true
}

func isCSSIdentChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
}

func hasNonHTTPURLScheme(raw string) bool {
	low := strings.ToLower(raw)
	return strings.HasPrefix(low, "data:") ||
		strings.HasPrefix(low, "blob:") ||
		strings.HasPrefix(low, "about:") ||
		strings.HasPrefix(low, "javascript:")
}

func escapeCSSString(s string) string {
	if !strings.ContainsAny(s, `\"`) {
		return s
	}
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}

// sheetText is the text of a stylesheet's file, without the byte order mark
// that some begin with: it would be taken for a part of the first selector.
func sheetText(b []byte) string {
	return strings.TrimPrefix(string(b), "\uFEFF")
}
