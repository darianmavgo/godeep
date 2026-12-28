package content

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
)

// The header Link, as Chromium's link_header.cc and
// PreloadHelper::LoadLinksFromHeader have it. That of the document counts as links
// at its start. Of that of a file only the servers it names are of use.

// headerRels are the relations that do something in a header.
var headerRels = []string{"preload", "prefetch", "modulepreload", "preconnect", "dns-prefetch"}

// headerLinks gives the links in h, the headers of an answer from base, that do something.
func headerLinks(h http.Header, base *url.URL) []*dom.Node {
	var out []*dom.Node
	for _, one := range splitLinks(strings.Join(h.Values("Link"), ", ")) {
		if n := linkOf(one, base); n != nil {
			out = append(out, n)
		}
	}
	return out
}

// splitLinks cuts s at the commas that are in neither an address nor a string.
func splitLinks(s string) []string {
	var out []string
	from, address, quoted := 0, false, false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case quoted && c == '\\':
			i++
		case c == '"' && !address:
			quoted = !quoted
		case quoted:
		case c == '<':
			address = true
		case c == '>':
			address = false
		case c == ',' && !address:
			out = append(out, s[from:i])
			from = i + 1
		}
	}
	return append(out, s[from:])
}

// linkOf is the element that would say what s, one link of a header, does. It is nil
// if s isn't one, or does nothing.
func linkOf(s string, base *url.URL) *dom.Node {
	s = strings.TrimSpace(s)
	end := strings.IndexByte(s, '>')
	if base == nil || !strings.HasPrefix(s, "<") || end < 0 {
		return nil
	}
	u, err := base.Parse(strings.TrimSpace(s[1:end]))
	if err != nil || s[1:end] == "" || u.String() == base.String() {
		return nil
	}
	n := &dom.Node{Type: dom.TypeElement, Tag: "link", Attr: map[string]string{"href": u.String()}}
	for s = strings.TrimSpace(s[end+1:]); s != ""; {
		if s[0] != ';' {
			return nil
		}
		var name, value string
		var has bool
		if name, value, has, s = linkParam(s[1:]); name == "" {
			if s != "" {
				return nil
			}
			break
		}
		switch name {
		case "anchor":
			return nil // it is about another document
		case "rel":
			if n.HasAttr("rel") {
				continue
			}
			value = strings.ToLower(value)
		case "as", "type", "media":
			value = strings.ToLower(value)
		case "crossorigin", "nonce", "integrity", "imagesrcset", "imagesizes", "referrerpolicy", "fetchpriority":
		case "title", "rev", "hreflang":
			if !has {
				return nil
			}
			continue
		default:
			continue
		}
		if !has && name != "crossorigin" {
			return nil
		}
		n.Attr[name] = value
	}
	for _, rel := range headerRels {
		if hasWord(n.Get("rel"), rel) {
			n.Attr["rel"] = rel // a sheet that it names too isn't one here
			return n
		}
	}
	return nil
}

// linkParam reads name=value at the start of s, and gives the rest.
func linkParam(s string) (name, value string, has bool, rest string) {
	s = strings.TrimLeft(s, " \t")
	i := strings.IndexAny(s, "=;")
	if i < 0 || s[i] == ';' {
		if i < 0 {
			i = len(s)
		}
		return strings.ToLower(strings.TrimSpace(s[:i])), "", false, s[i:]
	}
	name, s = strings.ToLower(strings.TrimSpace(s[:i])), strings.TrimLeft(s[i+1:], " \t")
	if !strings.HasPrefix(s, `"`) {
		if i = strings.IndexByte(s, ';'); i < 0 {
			i = len(s)
		}
		return name, strings.TrimSpace(s[:i]), true, s[i:]
	}
	var b strings.Builder
	for i = 1; i < len(s) && s[i] != '"'; i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		b.WriteByte(s[i])
	}
	return name, b.String(), true, strings.TrimLeft(s[min(i+1, len(s)):], " \t")
}

// takeHints opens connections to the servers that the header Link of res, a file of
// the page, names. Any goroutine may call it.
func (p *Page) takeHints(res *fetch.Response) {
	if res == nil || len(res.Header.Values("Link")) == 0 {
		return
	}
	base, err := url.Parse(res.URL)
	if err != nil {
		return
	}
	var to []string
	for _, n := range headerLinks(res.Header, base) {
		if rel := n.Get("rel"); rel == "preconnect" || rel == "dns-prefetch" {
			to = append(to, n.Get("href"))
		}
	}
	if len(to) > 0 {
		p.fetcher.Preconnect(fetch.WithAsk(p.withClient(p.ctxOrBG()), nil), to, func(fn func(context.Context)) { p.spawn(fn) })
	}
}
