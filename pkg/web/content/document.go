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
// Chromium's own markup: a text is one <pre>, a picture an <img> on a dark page,
// and a film or sound a <video>. ok is false for a page (HTML, XHTML, SVG) and for
// what Chromium doesn't show but saves (Shown tells those apart). ownView works them.
func Markup(contentType, docURL string, body []byte) (markup string, ok bool) {
	switch mt := documentType(contentType, body); {
	case IsPage(mt, string(body)):
		return "", false // XHTML, SVG
	case strings.HasPrefix(mt, "image/"):
		return imageMarkup(docURL, body), true
	case isMediaDocument(mt):
		return mediaMarkup(docURL, mt), true
	case isTextDocument(mt):
		return textMarkup(decodeAs(documentCharset(contentType, docURL, body, ""), body), strings.HasSuffix(mt, "json")), true
	}
	return "", false
}

// Shown reports whether an answer is shown as a document.
func Shown(contentType string, body []byte) bool {
	mt := documentType(contentType, body)
	return isHTMLDocument(mt) || isTextDocument(mt) || isMediaDocument(mt) || strings.HasPrefix(mt, "image/")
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
	after, style, body := "", "", "<body>"
	if json {
		after, style, body = jsonBox, " padding-top: 20px;", `<body style="margin: 0px;">`
	}
	return `<html><head><meta name="color-scheme" content="light dark"></head>` + body + `<pre style="word-wrap: break-word; white-space: pre-wrap;` + style + `">` +
		"\n" + html.EscapeString(text) + `</pre>` + after + `</body></html>`
}

// jsonBox is the box over JSON, which lays the text out (ownView).
const jsonBox = `<div class="json-formatter-container"><template shadowrootmode="closed"><style>` +
	`div { position: fixed; top: 0; left: 0; width: 100%; font: 13px monospace; background-color: light-dark(#f0f0f0, #3c3c3c); border-bottom: 1px solid light-dark(#d0d0d0, #828282); user-select: none; }` +
	`</style><div><label>Pretty-print<input type="checkbox"></label></div></template></div>`

// isMediaDocument reports whether an answer is a film or a sound that can play.
func isMediaDocument(mt string) bool {
	return mt != "" && (*Page)(nil).mediaType(mt) != ""
}

// mediaMarkup is blink's MediaDocument, with the rules that its own sheet has for
// that.
func mediaMarkup(docURL, mt string) string {
	return `<html><head><meta name="viewport" content="width=device-width"></head><body style="background-color: rgb(0, 0, 0);">` +
		`<video style="position: absolute; inset: 0px; margin: auto; max-width: 100%; max-height: 100%;" controls autoplay name="media">` +
		`<source src="` + html.EscapeString(docURL) + `" type="` + html.EscapeString(mt) + `"></video></body></html>`
}

// pictureSize is how large the picture in body is, 0 if that can't be told.
func pictureSize(body []byte) (w, h float64) {
	c, _, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil {
		return 0, 0
	}
	return float64(c.Width), float64(c.Height)
}

// pictureBox is around the picture: the page doesn't scroll sideways, so this does
// that for a picture larger than the window.
const pictureBox = `<template shadowrootmode="closed"><div style="display: flex; height: 100%; overflow: auto;"><slot></slot></div></template>`

// imageMarkup is blink's ImageDocument.
func imageMarkup(docURL string, body []byte) string {
	name := docURL
	if u, err := url.Parse(docURL); err == nil {
		if name = pathpkg.Base(u.Path); name == "/" || name == "." {
			name = u.Host
		}
	}
	if w, h := pictureSize(body); w > 0 {
		name = fmt.Sprintf("%s (%.0f×%.0f)", name, w, h)
	}
	return `<html style="height: 100%;"><head><meta name="viewport" content="width=device-width, minimum-scale=0.1"><title>` +
		html.EscapeString(name) + `</title></head><body style="margin: 0px; height: 100%; background-color: rgb(14, 14, 14);">` + pictureBox +
		`<img style="display: block; flex: none; -webkit-user-select: none; margin: auto; background-color: hsl(0, 0%, 90%);" src="` +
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
