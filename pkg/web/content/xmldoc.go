package content

import (
	"godeep/pkg/web/fetch"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
)

// XMLType is the media type of a document that is to be read as XML, "" for
// one that is HTML. It goes by the Content-Type, or by the name of a file.
func XMLType(h http.Header, u *url.URL) string {
	if t, _, err := mime.ParseMediaType(fetch.ContentType(h)); err == nil {
		if t == "application/xml" || t == "text/xml" || strings.HasSuffix(t, "+xml") {
			return t
		}
		return ""
	}
	if u == nil || u.Scheme != "file" {
		return ""
	}
	switch strings.ToLower(path.Ext(u.Path)) {
	case ".xhtml", ".xht":
		return "application/xhtml+xml"
	case ".svg":
		return "image/svg+xml"
	}
	return ""
}

// IsPage reports whether a document of this XML type is shown as a page, and
// not as its source: it has elements of HTML or SVG.
func IsPage(xmlType, markup string) bool {
	switch xmlType {
	case "":
		return false
	case "application/xhtml+xml", "image/svg+xml":
		return true
	}
	return strings.Contains(markup, "http://www.w3.org/1999/xhtml") || strings.Contains(markup, "http://www.w3.org/2000/svg")
}
