package gofargio

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	pathpkg "path"
	"strings"
)

// isJSONContent reports whether an HTTP response has a JSON media type
// (application/json or any *+json structured syntax suffix).
func isJSONContent(contentType, _ string) bool {
	mt := parseMediaType(contentType)
	return mt == "application/json" || mt == "text/json" || strings.HasSuffix(mt, "+json")
}

// isCodeOrTextContent reports whether an HTTP response is a plain-text or
// source-code media type that should be rendered in GoFar's dark monospace
// code viewer (not HTML).
func isCodeOrTextContent(contentType, _ string) bool {
	mt := parseMediaType(contentType)
	switch mt {
	case "text/plain",
		"text/markdown",
		"text/x-markdown",
		"text/x-go",
		"text/x-golang",
		"application/javascript",
		"text/javascript",
		"application/x-javascript",
		"text/css",
		"text/xml",
		"application/xml":
		return true
	}
	if strings.HasSuffix(mt, "+xml") && mt != "application/xhtml+xml" {
		return true
	}
	return false
}

// prettyJSON formats raw JSON bytes with 2-space indentation.
// It returns (formatted, true) on valid JSON, or (string(body), false) if
// body is not valid JSON.
func prettyJSON(body []byte) (string, bool) {
	var buf bytes.Buffer
	if err := json.Indent(&buf, body, "", "  "); err != nil {
		return string(body), false
	}
	return buf.String(), true
}

func viewerTitle(rawURL string) string {
	if u, err := url.Parse(strings.TrimSpace(rawURL)); err == nil && u.Path != "" {
		b := pathpkg.Base(u.Path)
		if b != "" && b != "/" && b != "." {
			return b
		}
		if u.Host != "" {
			return u.Host
		}
	}
	if rawURL != "" {
		return rawURL
	}
	return "Document"
}

func viewerBadgeLabel(contentType, rawURL string) string {
	mt := parseMediaType(contentType)
	switch {
	case mt == "application/json" || mt == "text/json" || strings.HasSuffix(mt, "+json"):
		return "JSON"
	case mt == "text/x-go" || mt == "text/x-golang":
		return "GO"
	case mt == "application/javascript" || mt == "text/javascript" || mt == "application/x-javascript":
		return "JAVASCRIPT"
	case mt == "text/css":
		return "CSS"
	case mt == "text/markdown" || mt == "text/x-markdown":
		return "MARKDOWN"
	case mt == "text/xml" || mt == "application/xml" || strings.HasSuffix(mt, "+xml"):
		return "XML"
	case mt == "text/plain":
		if u, err := url.Parse(rawURL); err == nil {
			ext := strings.ToLower(pathpkg.Ext(u.Path))
			switch ext {
			case ".go":
				return "GO"
			case ".js", ".mjs", ".cjs":
				return "JAVASCRIPT"
			case ".ts", ".tsx":
				return "TYPESCRIPT"
			case ".css":
				return "CSS"
			case ".md", ".markdown":
				return "MARKDOWN"
			case ".xml":
				return "XML"
			case ".json":
				return "JSON"
			case ".yaml", ".yml":
				return "YAML"
			case ".toml":
				return "TOML"
			case ".sh", ".bash":
				return "SHELL"
			}
		}
		return "TEXT"
	default:
		if mt != "" {
			return strings.ToUpper(mt)
		}
		return "TEXT"
	}
}

const viewerCSS = `
  * { box-sizing: border-box; }
  html, body {
    margin: 0;
    padding: 0;
    background: #181a1f;
    color: #e6e9ef;
    font-family: monospace;
    font-size: 13px;
    line-height: 1.55;
  }
  .hdr {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 10px 16px;
    background: #20232b;
    border-bottom: 1px solid #2e3340;
    font-family: sans-serif;
  }
  .hdr-left {
    display: flex;
    align-items: center;
    gap: 10px;
  }
  .badge {
    display: inline-block;
    padding: 2px 8px;
    border-radius: 4px;
    background: #162a33;
    border: 1px solid #00bcd7;
    color: #00bcd7;
    font-family: monospace;
    font-size: 11px;
    font-weight: bold;
  }
  .title {
    color: #f4f7fb;
    font-size: 13px;
    font-weight: bold;
  }
  .meta {
    color: #9aa3b2;
    font-family: monospace;
    font-size: 11px;
  }
  .code {
    padding: 12px 0 28px 0;
  }
  .line {
    display: flex;
    padding: 0 16px 0 0;
  }
  .ln {
    display: inline-block;
    min-width: 52px;
    padding: 0 12px 0 8px;
    text-align: right;
    color: #5c6370;
    border-right: 1px solid #272b36;
    margin-right: 14px;
    white-space: pre;
  }
  .src {
    white-space: pre;
    color: #d8dee9;
  }
  .jk { color: #7dcfff; }
  .js { color: #9ece6a; }
  .jn { color: #ff9e64; }
  .jb { color: #bb9af7; font-weight: bold; }
  .jl { color: #f7768e; font-weight: bold; }
  .jp { color: #89ddff; }
`

// renderJSONViewerHTML pretty-prints body with json.Indent and returns a
// dark-themed HTML page with syntax-highlighted JSON tokens and line numbers.
func renderJSONViewerHTML(rawURL, contentType string, body []byte) string {
	formatted, ok := prettyJSON(body)
	if !ok {
		return renderCodeViewerHTML(rawURL, contentType, body)
	}
	normalized := strings.ReplaceAll(formatted, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")

	title := viewerTitle(rawURL)
	var b strings.Builder
	b.Grow(len(formatted)*2 + 1024)
	b.WriteString("<!doctype html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n<title>")
	b.WriteString(html.EscapeString(title))
	b.WriteString(" — JSON</title>\n<style>")
	b.WriteString(viewerCSS)
	b.WriteString("</style>\n</head>\n<body>\n")
	b.WriteString(`<div class="hdr"><div class="hdr-left"><span class="badge">JSON</span><span class="title">`)
	b.WriteString(html.EscapeString(title))
	b.WriteString(`</span></div><div class="meta">`)
	fmt.Fprintf(&b, "%d lines · %s", len(lines), bytesize(len(body)))
	b.WriteString("</div></div>\n<div class=\"code\">\n")

	for i, line := range lines {
		fmt.Fprintf(&b, `<div class="line"><span class="ln">%d</span><span class="src">`, i+1)
		b.WriteString(highlightJSONLine(line))
		b.WriteString("</span></div>\n")
	}
	b.WriteString("</div>\n</body>\n</html>\n")
	return b.String()
}

// highlightJSONLine turns a single pretty-printed JSON line into escaped HTML
// with syntax-colored spans for keys, strings, numbers, booleans, and null.
func highlightJSONLine(line string) string {
	var b strings.Builder
	b.Grow(len(line) + 32)
	n := len(line)
	for i := 0; i < n; {
		ch := line[i]
		switch {
		case ch == ' ' || ch == '\t':
			start := i
			for i < n && (line[i] == ' ' || line[i] == '\t') {
				i++
			}
			b.WriteString(line[start:i])

		case ch == '"':
			start := i
			i++
			for i < n {
				if line[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if line[i] == '"' {
					i++
					break
				}
				i++
			}
			tok := line[start:i]
			// Look ahead past spaces for ':' to distinguish object keys from string values.
			j := i
			for j < n && (line[j] == ' ' || line[j] == '\t') {
				j++
			}
			cls := "js"
			if j < n && line[j] == ':' {
				cls = "jk"
			}
			b.WriteString(`<span class="`)
			b.WriteString(cls)
			b.WriteString(`">`)
			b.WriteString(html.EscapeString(tok))
			b.WriteString(`</span>`)

		case ch == '-' || (ch >= '0' && ch <= '9'):
			start := i
			i++
			for i < n && isJSONNumChar(line[i]) {
				i++
			}
			b.WriteString(`<span class="jn">`)
			b.WriteString(html.EscapeString(line[start:i]))
			b.WriteString(`</span>`)

		case strings.HasPrefix(line[i:], "true") && isJSONDelim(line, i+4):
			b.WriteString(`<span class="jb">true</span>`)
			i += 4

		case strings.HasPrefix(line[i:], "false") && isJSONDelim(line, i+5):
			b.WriteString(`<span class="jb">false</span>`)
			i += 5

		case strings.HasPrefix(line[i:], "null") && isJSONDelim(line, i+4):
			b.WriteString(`<span class="jl">null</span>`)
			i += 4

		case ch == '{' || ch == '}' || ch == '[' || ch == ']' || ch == ':' || ch == ',':
			b.WriteString(`<span class="jp">`)
			b.WriteString(html.EscapeString(line[i : i+1]))
			b.WriteString(`</span>`)
			i++

		default:
			b.WriteString(html.EscapeString(line[i : i+1]))
			i++
		}
	}
	return b.String()
}

func isJSONNumChar(c byte) bool {
	return (c >= '0' && c <= '9') || c == '.' || c == 'e' || c == 'E' || c == '+' || c == '-'
}

func isJSONDelim(s string, idx int) bool {
	if idx >= len(s) {
		return true
	}
	switch s[idx] {
	case ' ', '\t', '\r', '\n', ',', '}', ']', ':':
		return true
	}
	return false
}

// renderCodeViewerHTML returns a dark-themed monospace HTML page with line
// numbers and full HTML escaping for plain-text and source-code responses.
func renderCodeViewerHTML(rawURL, contentType string, body []byte) string {
	normalized := strings.ReplaceAll(string(body), "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	if len(lines) > 1 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}

	title := viewerTitle(rawURL)
	badge := viewerBadgeLabel(contentType, rawURL)

	var b strings.Builder
	b.Grow(len(body)*2 + 1024)
	b.WriteString("<!doctype html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n<title>")
	b.WriteString(html.EscapeString(title))
	b.WriteString(" — ")
	b.WriteString(html.EscapeString(badge))
	b.WriteString("</title>\n<style>")
	b.WriteString(viewerCSS)
	b.WriteString("</style>\n</head>\n<body>\n")
	b.WriteString(`<div class="hdr"><div class="hdr-left"><span class="badge">`)
	b.WriteString(html.EscapeString(badge))
	b.WriteString(`</span><span class="title">`)
	b.WriteString(html.EscapeString(title))
	b.WriteString(`</span></div><div class="meta">`)
	fmt.Fprintf(&b, "%d lines · %s", len(lines), bytesize(len(body)))
	b.WriteString("</div></div>\n<div class=\"code\">\n")

	for i, line := range lines {
		fmt.Fprintf(&b, `<div class="line"><span class="ln">%d</span><span class="src">`, i+1)
		b.WriteString(html.EscapeString(line))
		b.WriteString("</span></div>\n")
	}
	b.WriteString("</div>\n</body>\n</html>\n")
	return b.String()
}
