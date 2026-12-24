package content

import (
	"bytes"
	"fmt"
	"html"
	"image"
	"net/http"
	"net/url"
	pathpkg "path"
	"strings"
)

// Markup is what an answer that isn't HTML looks like as a document, with
// Chromium's own markup for text and pictures: a text is one <pre>, a picture
// an <img> on a dark page. ok is false for a page (HTML, XHTML, SVG) and for what Chromium doesn't
// show but saves (Shown tells those apart).
func Markup(contentType, docURL string, body []byte) (markup string, ok bool) {
	switch mt := documentType(contentType, body); {
	case IsPage(mt, string(body)):
		return "", false // XHTML, SVG
	case strings.HasPrefix(mt, "image/"):
		return imageMarkup(docURL, body), true
	case isTextDocument(mt):
		return textMarkup(decodeAs(documentCharset(contentType, docURL, body, ""), body), strings.HasSuffix(mt, "json")), true
	}
	return "", false
}

// Shown reports whether an answer is shown as a document.
func Shown(contentType string, body []byte) bool {
	mt := documentType(contentType, body)
	return isHTMLDocument(mt) || isTextDocument(mt) || strings.HasPrefix(mt, "image/")
}

// documentType is an answer's media type, found in its bytes if it has none.
func documentType(contentType string, body []byte) string {
	mt, _, _ := strings.Cut(contentType, ";")
	mt = strings.ToLower(strings.TrimSpace(mt))
	if mt == "" || mt == "unknown/unknown" || mt == "application/unknown" || mt == "*/*" {
		mt, _, _ = strings.Cut(http.DetectContentType(body), ";")
	}
	return mt
}

func isHTMLDocument(mt string) bool { return mt == "text/html" || mt == "application/xhtml+xml" }

func isTextDocument(mt string) bool {
	switch mt {
	case "text/html", "text/calendar", "text/x-calendar", "text/x-vcalendar", "text/vcalendar", "text/vcard",
		"text/x-vcard", "text/directory", "text/ldif", "text/qif", "text/x-qif", "text/x-csv", "text/x-vcf",
		"text/rtf", "text/comma-separated-values", "text/csv", "text/tab-separated-values", "text/tsv", "text/ofx", "text/vnd.sun.j2me.app-descriptor":
		return false // Chromium saves these
	case "application/javascript", "application/x-javascript", "application/ecmascript", "application/json", "application/xml":
		return true
	}
	return strings.HasPrefix(mt, "text/") || strings.HasSuffix(mt, "+json") ||
		strings.HasSuffix(mt, "+xml") && mt != "application/xhtml+xml" && mt != "image/svg+xml"
}

// textMarkup is blink's TextDocumentParser: the newline is the one that the
// parser drops after <pre>.
func textMarkup(text string, json bool) string {
	after := ""
	if json {
		after = `<div class="json-formatter-container"></div>`
	}
	return `<html><head><meta name="color-scheme" content="light dark"></head><body><pre style="word-wrap: break-word; white-space: pre-wrap;">` +
		"\n" + html.EscapeString(text) + `</pre>` + after + `</body></html>`
}

// imageMarkup is blink's ImageDocument.
func imageMarkup(docURL string, body []byte) string {
	name := docURL
	if u, err := url.Parse(docURL); err == nil {
		if name = pathpkg.Base(u.Path); name == "/" || name == "." {
			name = u.Host
		}
	}
	if c, _, err := image.DecodeConfig(bytes.NewReader(body)); err == nil {
		name = fmt.Sprintf("%s (%d×%d)", name, c.Width, c.Height)
	}
	return `<html style="height: 100%;"><head><meta name="viewport" content="width=device-width, minimum-scale=0.1"><title>` +
		html.EscapeString(name) + `</title></head><body style="margin: 0px; height: 100%; background-color: rgb(14, 14, 14);">` +
		`<img style="display: block; margin: auto; background-color: hsl(0, 0%, 90%); max-width: 100%; max-height: 100%;" src="` +
		html.EscapeString(docURL) + `"></body></html>`
}

// DocumentMarkup is the markup to load for an answer, whatever it is, and the
// encoding that it was in (Options.Charset).
func DocumentMarkup(contentType, docURL string, body []byte) (markup, charset string) {
	charset = documentCharset(contentType, docURL, body, "")
	if m, ok := Markup(contentType, docURL, body); ok {
		return m, charset
	}
	return decodeAs(charset, body), charset
}
