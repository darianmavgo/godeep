package content

import (
	"cmp"
	"context"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"

	xhtml "golang.org/x/net/html"

	"godeep/pkg/web/fetch"
)

// LoadSource is the page of view-source:address: res, the answer from there, as
// text with its lines counted and its markup coloured.
func LoadSource(ctx context.Context, address string, res *fetch.Response, opt Options) (*Page, error) {
	ct := fetch.ContentType(res.Header)
	opt.Charset = documentCharset(ct, address, res.Body, "")
	text := decodeAs(opt.Charset, res.Body)
	mt := documentType(ct, res.Body)
	opt.Header, opt.view = nil, &ownView{kind: "source"}
	page, err := LoadHTMLWithOptions(ctx, "view-source:"+address, sourceMarkup(address, text, isHTMLDocument(mt) || strings.HasSuffix(mt, "xml")), opt)
	if page != nil {
		page.PrependNetwork(NetworkEntry{Kind: "document", Method: http.MethodGet, URL: address, Status: cmp.Or(res.StatusCode, http.StatusOK), Bytes: len(res.Body)})
	}
	return page, err
}

// sourceStyle is blink's view-source.css.
const sourceStyle = `body { margin: 0 }
.source-container { display: contents; }
table { width: max-content; min-width: 100vw; border-spacing: 0; white-space: pre; margin: 0; font-size: initial; font-family: monospace; tab-size: 4; }
.line-wrap { width: 100%; white-space: pre-wrap; word-break: normal; overflow-wrap: anywhere; }
.line-wrap-control { width: 100%; font-size: initial; font-family: monospace; user-select: none; background-color: light-dark(rgb(240, 240, 240), rgb(60, 60, 60)); border-bottom: 1px solid rgb(187, 187, 187); display: flex; justify-content: flex-start; align-items: center; }
td { padding: 0; vertical-align: baseline }
.line-gutter-backdrop, .line-number { box-sizing: border-box; padding: 0 4px; width: 31px; background-color: light-dark(rgb(240, 240, 240), rgb(60, 60, 60)); border-right: 1px solid rgb(187, 187, 187); user-select: none; }
.line-gutter-backdrop { position: absolute; z-index: -1; left: 0; top: 0; height: 100% }
.line-number { text-align: right; color: light-dark(rgb(148, 132, 132), rgb(128, 128, 128)); word-break: normal; white-space: nowrap; font-size: 9px; font-family: Helvetica; user-select: none; }
.line-number::before { content: attr(value); }
tbody:last-child .line-content:empty:before { content: " "; }
.line-content { padding: 0 5px; }
.html-tag { color: light-dark(rgb(136, 18, 128), rgb(93, 176, 215)); }
.html-attribute-name { color: light-dark(rgb(153, 69, 0), rgb(155 187 220)); }
.html-attribute-value { color: light-dark(rgb(26, 26, 166), rgb(242, 151, 102)); }
.html-external-link, .html-resource-link { color: light-dark(#00e, rgb(159, 180, 214)); }
.html-external-link { text-decoration: none; }
.html-external-link:hover { text-decoration: underline; }
.html-comment { color: rgb(35, 110, 37); }
.html-processing-instruction { color: light-dark(rgb(0, 96, 96), rgb(100, 200, 200)); }
.html-doctype { color: rgb(192, 192, 192); }
.html-end-of-file { color: rgb(255, 0, 0); font-weight: bold; }`

// sourceMarkup is blink's HTMLViewSourceDocument of text, which is markup or
// else plain.
func sourceMarkup(address, text string, markup bool) string {
	s := &sourceLines{}
	s.base, _ = url.Parse(address)
	s.b.WriteString(`<!doctype html><html><head><meta name="color-scheme" content="light dark"><style>` + sourceStyle + `</style></head><body><div class="line-gutter-backdrop"></div>` +
		`<form autocomplete="off"><label class="line-wrap-control">Line wrap<input type="checkbox" aria-label="Line wrap"></label></form><div class="source-container"><table><tbody>`)
	if markup {
		z := xhtml.NewTokenizer(strings.NewReader(text))
		for done := false; !done; {
			kind := z.Next()
			raw := string(z.Raw())
			switch kind {
			case xhtml.ErrorToken:
				s.text(raw, "html-end-of-file", "")
				done = true
			case xhtml.DoctypeToken:
				s.text(raw, "html-doctype", "")
			case xhtml.CommentToken:
				if strings.HasPrefix(raw, "<?") {
					s.text(raw, "html-processing-instruction", "")
				} else {
					s.text(raw, "html-comment", "")
				}
			case xhtml.StartTagToken, xhtml.EndTagToken, xhtml.SelfClosingTagToken:
				s.tag(raw)
			default:
				s.text(raw, "", "")
			}
		}
	} else {
		s.text(text, "", "")
	}
	if s.row {
		s.b.WriteString(`</td></tr>`)
	}
	s.b.WriteString(`</tbody></table></div></body></html>`)
	return s.b.String()
}

// sourceLines writes the table of lines.
type sourceLines struct {
	b     strings.Builder
	base  *url.URL // where links lead from
	n     int
	row   bool // a line is open
	empty bool // and has nothing in it
	inTag bool
}

func (s *sourceLines) begin() {
	if s.row {
		return
	}
	s.n++
	s.row, s.empty = true, true
	fmt.Fprintf(&s.b, `<tr><td class="line-number" value="%d"></td><td class="line-content">`, s.n)
	if s.inTag {
		s.b.WriteString(`<span class="html-tag">`)
	}
}

func (s *sourceLines) end() {
	if s.empty {
		s.b.WriteString(`<br>`)
	}
	if s.inTag {
		s.b.WriteString(`</span>`)
	}
	s.b.WriteString(`</td></tr>`)
	s.row = false
}

// text writes t, which may go over many lines, in an element of that class, or
// a link if that isn't "".
func (s *sourceLines) text(t, class, link string) {
	if t == "" {
		return
	}
	t = strings.ReplaceAll(strings.ReplaceAll(t, "\r\n", "\n"), "\r", "\n")
	for i, line := range strings.Split(t, "\n") {
		if i > 0 {
			s.end()
		}
		s.begin()
		if line == "" {
			continue
		}
		s.empty = false
		switch line = html.EscapeString(line); {
		case link != "":
			fmt.Fprintf(&s.b, `<a class="%s" target="_blank" href="%s" rel="noreferrer noopener">%s</a>`, class, html.EscapeString(link), line)
		case class != "":
			fmt.Fprintf(&s.b, `<span class="%s">%s</span>`, class, line)
		default:
			s.b.WriteString(line)
		}
	}
}

// link is where ref in the source leads.
func (s *sourceLines) link(ref string) string {
	u, err := url.Parse(strings.TrimSpace(ref))
	if err != nil || s.base == nil {
		return ""
	}
	if u = s.base.ResolveReference(u); u.Scheme == "javascript" {
		return "about:blank"
	}
	return u.String()
}

const (
	sourceName  = "html-attribute-name"
	sourceValue = "html-attribute-value"
)

// tag writes a tag with its attributes.
func (s *sourceLines) tag(raw string) {
	s.begin()
	s.b.WriteString(`<span class="html-tag">`)
	s.inTag = true
	const space = " \t\r\n\f"
	at, done := 0, 0
	until := func(stop string) int { // the next of stop, or the end
		if i := strings.IndexAny(raw[at:], stop); i >= 0 {
			return at + i
		}
		return len(raw)
	}
	skip := func(what string) {
		for at < len(raw) && strings.IndexByte(what, raw[at]) >= 0 {
			at++
		}
	}
	at = until(space + "/>")
	if strings.HasPrefix(raw, "</") {
		at = 2
		at = until(space + "/>")
	}
	tag := strings.ToLower(raw[1:at])
	for {
		if skip(space + "/"); at >= len(raw) || raw[at] == '>' {
			break
		}
		from := at
		at++ // a name may begin with =
		at = until(space + "/>=")
		name := strings.ToLower(raw[from:at])
		s.text(raw[done:from], "", "")
		s.text(raw[from:at], sourceName, "")
		done = at
		if skip(space); at >= len(raw) || raw[at] != '=' {
			continue
		}
		at++
		skip(space)
		end := 0
		if at < len(raw) && (raw[at] == '"' || raw[at] == '\'') {
			quote := raw[at : at+1]
			at++
			from, end = at, until(quote)
			at = min(end+1, len(raw))
		} else {
			from, end = at, until(space+">")
			at = end
		}
		s.text(raw[done:from], "", "")
		s.value(tag, name, raw[from:end])
		done = end
	}
	s.text(raw[done:], "", "")
	if s.row {
		s.b.WriteString(`</span>`)
	}
	s.inTag = false
}

func (s *sourceLines) value(tag, name, v string) {
	switch name {
	case "srcset":
		for i, part := range strings.SplitAfter(v, ",") {
			ref, comma := strings.CutSuffix(part, ",")
			if f := strings.Fields(ref); len(f) > 0 {
				s.text(ref, sourceValue+" html-resource-link", s.link(html.UnescapeString(f[0])))
				if comma {
					s.text(",", sourceValue, "")
				}
			} else if part != "" || i == 0 {
				s.text(part, sourceValue, "")
			}
		}
	case "src", "href":
		ref := html.UnescapeString(v)
		class := " html-resource-link"
		if tag == "a" {
			class = " html-external-link"
		}
		s.text(v, sourceValue+class, s.link(ref))
		if u, err := url.Parse(s.link(ref)); tag == "base" && name == "href" && err == nil {
			s.base = u
		}
	default:
		s.text(v, sourceValue, "")
	}
}
