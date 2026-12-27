package content

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"godeep/pkg/web/fetch"
)

// typeOf is the media type in a Content-Type, without its parameters.
func typeOf(contentType string) string {
	kind, _, _ := strings.Cut(contentType, ";")
	return strings.ToLower(strings.TrimSpace(kind))
}

// javaScript reports whether kind is one of the types of JavaScript (MIME Sniffing, "JavaScript
// MIME type").
func javaScript(kind string) bool {
	switch kind {
	case "text/javascript", "application/javascript", "application/x-javascript", "text/ecmascript", "application/ecmascript",
		"application/x-ecmascript", "text/jscript", "text/livescript", "text/x-ecmascript", "text/x-javascript",
		"text/javascript1.0", "text/javascript1.1", "text/javascript1.2", "text/javascript1.3", "text/javascript1.4", "text/javascript1.5":
		return true
	}
	return false
}

// isScriptType reports whether what came with h says that it is JavaScript.
func isScriptType(h http.Header) bool { return javaScript(typeOf(fetch.ContentType(h))) }

// runnable reports whether a browser runs what came with h as a classic script (Fetch,
// "should response to request be blocked due to its MIME type" and nosniff).
func runnable(h http.Header) bool {
	kind := typeOf(fetch.ContentType(h))
	switch major, _, _ := strings.Cut(kind, "/"); {
	case major == "image", major == "audio", major == "video", kind == "text/csv":
		return false
	}
	return javaScript(kind) || !strings.EqualFold(strings.TrimSpace(h.Get("X-Content-Type-Options")), "nosniff")
}

// refusedScript is why a classic script isn't run whose type is that of something else.
type refusedScript struct {
	error
	note ConsoleEntry
}

func (e *refusedScript) Unwrap() error { return e.error }

// refuseScript is err with what Chromium says of the answer res (AllowedByNosniff::MimeTypeAsScript).
func refuseScript(res *fetch.Response, err error) error {
	text := "Refused to execute script from '" + fetch.Elided(res.URL) + "' because its MIME type ('" + typeOf(fetch.ContentType(res.Header)) + "') is not executable"
	if strings.EqualFold(strings.TrimSpace(res.Header.Get("X-Content-Type-Options")), "nosniff") {
		text += ", and strict MIME type checking is enabled"
	}
	return &refusedScript{err, ConsoleEntry{Source: FromSecurity, Level: "error", Text: text + "."}}
}

// noteRefused tells the console if err is that a script was refused for its type.
func (p *Page) noteRefused(err error) {
	var no *refusedScript
	if errors.As(err, &no) {
		e := no.note
		e.URL = p.Address() // Chromium names the page, and only in the text the script
		p.noteEntry(e)
	}
}

// noteEntry is AddNote for a message that names what it is about.
func (p *Page) noteEntry(e ConsoleEntry) {
	if p = p.tells(); p == nil {
		return
	}
	p.logConsole(e.Level, e.Text)
	p.showEntry(e)
	p.showConsole(e.Level, e.Text, e.Source)
}

// moduleType is an error, with Chromium's words, if a module of the type want, which
// is that of the import ("", "css", "json" or "text"), can't be of contentType. Unlike classic
// scripts, modules must have the right one.
func moduleType(want, contentType string) error {
	kind, name := typeOf(contentType), "JavaScript-or-Wasm"
	switch want {
	case "text":
		return nil
	case "css":
		if name = "CSS"; kind == "text/css" {
			return nil
		}
	case "json":
		name = "JSON"
		if major, minor, ok := strings.Cut(kind, "/"); kind == "application/json" || kind == "text/json" || ok && major != "" && len(minor) > len("+json") && strings.HasSuffix(minor, "+json") {
			return nil
		}
	default:
		if javaScript(kind) {
			return nil
		}
	}
	return fmt.Errorf("Failed to load module script: Expected a %s module script but the server responded with a MIME type of %q. Strict MIME type checking is enforced for module scripts per HTML spec.", name, kind) //nolint:staticcheck // what Chromium says
}

// dataType is the media type in a data: address.
func dataType(address string) string {
	meta, _, _ := strings.Cut(strings.TrimPrefix(address, "data:"), ",")
	if kind := typeOf(meta); strings.Contains(kind, "/") {
		return kind
	}
	return "text/plain"
}
