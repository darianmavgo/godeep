package content

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
)

// A page with all that it shows as one file of MHTML (RFC 2557), as Blink's FrameSerializer and
// MHTMLArchive write it: the document as it is now without its scripts, the rules of its sheets
// as they are now, and the pictures and fonts that it has loaded.

// archivePart is a file in the archive.
type archivePart struct {
	id, mime, url string
	body          []byte
	from          *Page // that loads it, if body isn't there yet
}

type archive struct {
	parts []*archivePart
	seen  map[string]bool // the addresses that are in it, or not to be had
}

// Archive gives done the archive of p, the page of a tab. frame names that in it. It is called
// on another goroutine.
func (p *Page) Archive(frame string, done func([]byte)) {
	a := &archive{seen: map[string]bool{}}
	a.frame(p, frame, p.URL)
	head := "From: <Saved by Blink>\r\nSnapshot-Content-Location: " + address(p.URL) + "\r\nSubject: " + printable(p.Title) +
		"\r\nDate: " + time.Now().UTC().Format("Mon, 02 Jan 2006 15:04:05 GMT") + "\r\nMIME-Version: 1.0\r\nContent-Type: multipart/related;\r\n\ttype=\"" + p.archiveMime() + "\";\r\n\tboundary=\""
	var left atomic.Int32
	left.Store(1)
	one := func() {
		if left.Add(-1) == 0 {
			done(a.write(head))
		}
	}
	for _, part := range a.parts {
		u, err := url.Parse(part.url)
		if part.from == nil || err != nil {
			continue
		}
		left.Add(1)
		if err := part.from.LoadForTools(u, "force-cache", "include", false, func(res *fetch.Response, err error) {
			if err == nil && res != nil {
				part.mime, part.body = mimeOf(res.Header, part.mime), res.Body
			}
			one()
		}); err != nil {
			one()
		}
	}
	p.spawn(func(context.Context) { one() })
}

func address(s string) string { return cmp.Or(s, aboutBlank) }

func (p *Page) archiveMime() string {
	if strings.HasSuffix(p.mimeType, "xml") || strings.HasPrefix(p.mimeType, "image/") {
		return p.mimeType
	}
	return "text/html"
}

// frame adds the page in a frame, and then those of the frames in it.
func (a *archive) frame(p *Page, id, at string) {
	var parts []*archivePart // from the last on, as each comes before the others
	loaded := map[string]string{}
	for _, e := range p.NetworkSnapshot() {
		if (e.Kind == "image" || e.Kind == "font") && e.Error == "" && e.Status < 400 {
			at, _, _ := strings.Cut(e.URL, "#")
			loaded[at] = e.Kind
		}
	}
	file := func(at, kind string) {
		if whole, err := p.Resolve(at); err == nil && loaded[beforeHash(whole)] == kind && !a.seen[whole] && !strings.HasPrefix(whole, "data:") {
			a.seen[whole] = true
			parts = append(parts, &archivePart{url: whole, mime: map[string]string{"image": "image/png", "font": "font/woff2"}[kind], from: p})
		}
	}
	files := func(text string) {
		for _, at := range addressesIn(text) {
			file(at, "image")
			file(at, "font")
		}
	}
	var style func(sh *sheet, at string)
	style = func(sh *sheet, at string) {
		if at != "" {
			if a.seen[at] || strings.HasPrefix(at, "data:") {
				return
			}
			a.seen[at] = true
			rules := sh.list()
			if !sh.touched { // with the addresses as they are written
				rules = (&sheet{owner: sh.owner, text: sh.source(), imports: sh.imports}).list()
			}
			p.writeRules(rules)
			var b strings.Builder
			charset := strings.ToLower(cmp.Or(p.charset, "UTF-8"))
			b.WriteString("@charset \"" + charset + "\";\n\n")
			for i, r := range rules {
				if b.WriteString(p.sheets.wrote[r]); i < len(rules)-1 && p.sheets.wrote[r] != "" {
					b.WriteString("\n\n")
				}
			}
			parts = append(parts, &archivePart{url: at, mime: "text/css", body: []byte(encodeAs(p.charset, b.String(), func(s string) string { return fmt.Sprintf("\\%x ", []rune(s)[0]) }))})
		}
		for _, r := range sh.list() {
			if low := strings.ToLower(r); !strings.HasPrefix(low, "@import") && !strings.HasPrefix(low, "@page") && !strings.HasPrefix(low, "@keyframes") && !strings.HasPrefix(low, "@counter-style") && !strings.HasPrefix(low, "@property") {
				files(r)
			}
		}
		for _, im := range sh.imports {
			if im.sheet != nil && im.sheet.src != nil {
				if u := cmp.Or(im.sheet.src.asked, im.sheet.src.url); u != nil {
					style(im.sheet, u.String())
				}
			}
		}
	}
	defer func() { // the frames follow the page around them
		for _, n := range p.framesInOrder() {
			r := p.framed[n]
			if sub := p.FramePage(n); sub != nil {
				a.frame(sub, r.id, p.frameInfo(n, r).URL)
				continue
			}
			// It is empty, and so no page has been made for it.
			a.parts = append(a.parts, &archivePart{id: "<frame-" + r.id + "@mhtml.blink>", mime: "text/html", url: aboutBlank,
				body: []byte("<html><head><meta http-equiv=\"Content-Type\" content=\"text/html; charset=" + cmp.Or(p.charset, "UTF-8") + "\"></head><body></body></html>")})
		}
	}()
	main := &archivePart{id: "<frame-" + id + "@mhtml.blink>", mime: p.archiveMime(), url: address(at)}
	if strings.HasPrefix(main.mime, "image/") && main.mime != "image/svg+xml" {
		main.from = p
		a.parts = append(a.parts, main)
		return
	}
	p.settleStyles(nil)
	hasSheet := func(n *dom.Node) *sheet {
		if n.Tag != "link" || !hasWord(n.Get("rel"), "stylesheet") {
			return nil
		}
		return cmp.Or(p.sheets.of[n], p.sheets.lost[n]) // one that isn't to be had is empty
	}
	moved := map[*dom.Node]bool{} // frames that have their new address
	// more is what follows the start tag, by when the files of n are noted.
	more := func(n *dom.Node) (text string) {
		if n.NS != "" {
			files(n.Get("style"))
			return ""
		}
		if n.Tag == "head" {
			text = `<meta http-equiv="Content-Type" content="` + main.mime + "; charset=" + cmp.Or(p.charset, "UTF-8") + `"`
			if main.mime == "application/xhtml+xml" {
				text += " /"
			}
			text += ">"
			p.Doc.Walk(func(n *dom.Node) {
				if sh := p.sheets.of[n]; n.Tag == "style" && sh != nil && !sh.disabled {
					at := "cid:css-" + uuid() + "@mhtml.blink"
					text += `<link rel="stylesheet" type="text/css" href="` + at + `" />`
					style(sh, at)
				}
			})
		}
		files(n.Get("style"))
		switch n.Tag {
		case "body", "table", "tr", "td", "th", "tbody", "thead", "tfoot":
			if at := n.Get("background"); at != "" {
				file(at, "image")
			}
		case "img":
			at := n.Get("src")
			if n.Parent != nil && n.Parent.Tag == "picture" {
				at = p.imageSrc(n)
			}
			file(at, "image")
		case "input":
			if strings.EqualFold(n.Get("type"), "image") {
				file(n.Get("src"), "image")
			}
		case "object":
			file(n.Get("data"), "image")
		case "embed":
			file(n.Get("src"), "image")
		case "link":
			if sh := hasSheet(n); sh != nil {
				if at, err := p.Resolve(n.Get("href")); err == nil {
					style(sh, at)
				}
			}
		}
		return text
	}
	html := p.Doc.MarkedHTML(&dom.Marking{Shadows: true, Full: true, More: more,
		Skip: func(n *dom.Node) bool {
			if n.Type != dom.TypeElement {
				return false
			}
			switch {
			case n.Tag == "script":
				return true
			case n.NS != "":
				return n.HasAttr("hidden")
			case n.Tag == "noscript", n.Tag == "style", n.HasAttr("hidden"), n.Tag == "input" && strings.EqualFold(n.Get("type"), "hidden"):
				return true
			case n.Tag == "iframe":
				for up := n.Parent; up != nil; up = up.Parent {
					if up.Tag == "head" {
						return true
					}
				}
			case n.Tag == "meta":
				kind, said := n.Get("http-equiv"), strings.ToLower(n.Get("content"))
				return n.Get("charset") != "" || strings.EqualFold(kind, "content-type") && strings.Contains(said, "charset=") || kind == "Content-Security-Policy" && n.HasAttr("content")
			case n.Tag == "link":
				return hasWord(n.Get("rel"), "stylesheet") && hasSheet(n) == nil
			}
			return false
		},
		Attr: func(n *dom.Node, name, value string) (string, string, bool) {
			low, own := strings.ToLower(name), n.NS == ""
			switch {
			case own && n.Tag == "img" && (low == "srcset" || low == "sizes"), own && n.Tag == "a" && low == "ping",
				own && n.Tag == "template" && (name == "shadowmode" || name == "shadowdelegatesfocus"),
				own && n.Tag == "link" && low == "integrity" && hasSheet(n) != nil, strings.HasPrefix(low, "on"):
				return "", "", false
			case own && (n.Tag == "iframe" || n.Tag == "frame") && (low == "src" || low == "srcdoc"), own && n.Tag == "object" && low == "data":
				if r := p.framed[n]; r != nil {
					if moved[n] {
						return "", "", false
					}
					moved[n] = true
					return strings.TrimSuffix(name, "doc"), "cid:frame-" + r.id + "@mhtml.blink", true
				}
				if low == "srcdoc" {
					return "", "", false
				}
			}
			if !holdsAddress(n, low) {
				animates := !own && (n.Tag == "set" || strings.HasPrefix(n.Tag, "animate"))
				return name, value, !animates || !strings.Contains(strings.ToLower(value), javascriptScheme)
			}
			if u := strings.TrimLeft(strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(value), " "); len(u) >= len(javascriptScheme) && strings.EqualFold(u[:len(javascriptScheme)], javascriptScheme) {
				return "", "", false
			}
			if whole, err := p.Resolve(value); err == nil {
				value = whole
			}
			return name, value, true
		},
		Shadow: func(root *dom.Node) string {
			mode := cmp.Or(root.Attr["is"], root.Attr["mode"])
			if mode != "open" && mode != "closed" {
				return ""
			}
			start := `<template shadowmode="` + mode + `"`
			if root.HasAttr("delegates") {
				start += ` shadowdelegatesfocus=""`
			}
			return start + ">"
		},
	})
	main.body = []byte(encodeAs(p.charset, html, func(s string) string { return s }))
	slices.Reverse(parts)
	a.parts = append(append(a.parts, main), parts...)
}

func beforeHash(s string) string {
	s, _, _ = strings.Cut(s, "#")
	return s
}

// addressesIn are what is in url() in some CSS.
func addressesIn(text string) (l []string) {
	low := strings.ToLower(text)
	for i := 0; ; {
		k := strings.Index(low[i:], "url(")
		if k < 0 {
			return l
		}
		i += k + 4
		if at, end, ok := parseCSSURLToken(text, i); ok {
			l, i = append(l, at), end
		}
	}
}

// addressIn are the attributes of elements of HTML that hold addresses.
var addressIn = map[string]string{"a": "href", "area": "href", "base": "href", "link": "href", "body": "background", "table": "background", "td": "background", "th": "background",
	"tr": "background", "embed": "src", "iframe": "src longdesc", "frame": "src longdesc", "html": "manifest", "img": "src lowsrc longdesc", "input": "src formaction",
	"button": "formaction", "form": "action", "ins": "cite", "del": "cite", "q": "cite", "blockquote": "cite", "object": "codebase data", "script": "src", "source": "src",
	"audio": "src", "video": "src poster", "track": "src"}

func holdsAddress(n *dom.Node, name string) bool {
	if n.NS != "" {
		return n.Tag == "a" && name == "href"
	}
	return hasWord(addressIn[n.Tag], name) || n.Tag == "img" && name == "usemap" && !strings.HasPrefix(n.Get("usemap"), "#")
}

func uuid() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6], b[8] = b[6]&15|0x40, b[8]&63|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// write puts the parts after head.
func (a *archive) write(head string) []byte {
	b := make([]byte, 42)
	_, _ = rand.Read(b)
	for i, c := range b {
		b[i] = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"[c%62]
	}
	mark := "----MultipartBoundary--" + string(b) + "----"
	var out strings.Builder
	out.WriteString(head + mark + "\"\r\n\r\n")
	for _, p := range a.parts {
		if p.from != nil && p.body == nil {
			continue
		}
		how := "base64"
		if textInArchive(p.mime) {
			how = "quoted-printable"
		}
		out.WriteString("\r\n--" + mark + "\r\nContent-Type: " + p.mime + "\r\n")
		if p.id != "" {
			out.WriteString("Content-ID: " + p.id + "\r\n")
		}
		out.WriteString("Content-Transfer-Encoding: " + how + "\r\n")
		if !strings.HasPrefix(p.url, "about:") {
			out.WriteString("Content-Location: " + p.url + "\r\n")
		}
		out.WriteString("\r\n")
		if how == "base64" {
			for s := base64.StdEncoding.EncodeToString(p.body); ; {
				n := min(len(s), 76)
				if out.WriteString(s[:n] + "\r\n"); n == len(s) {
					break
				}
				s = s[n:]
			}
			continue
		}
		quotePrintable(&out, string(p.body), false)
	}
	out.WriteString("\r\n--" + mark + "--\r\n")
	return []byte(out.String())
}

// textInArchive reports whether files of a kind are quoted: base64 is for the others.
func textInArchive(kind string) bool {
	switch kind {
	case "image/svg+xml", "application/xml", "application/atom+xml", "application/rss+xml", "application/xhtml+xml", "application/json", "message/rfc822", "multipart/related",
		"application/ecmascript", "application/javascript", "application/x-ecmascript", "application/x-javascript":
		return true
	case "text/calendar", "text/vcard", "text/rtf", "text/csv", "text/tsv", "text/tab-separated-values":
		return false
	}
	return strings.HasPrefix(kind, "text/") || strings.HasPrefix(kind, "application/") && strings.HasSuffix(kind, "+json")
}

// printable is s for a header, encoded (RFC 2047) if it has to be.
func printable(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r > '~' }) {
		return s
	}
	var b strings.Builder
	quotePrintable(&b, s, true)
	return b.String()
}

// quotePrintable writes s as quoted-printable (RFC 2045), in lines of at most 76.
func quotePrintable(out *strings.Builder, s string, header bool) {
	const start, end = "=?utf-8?Q?", "?="
	limit, width := 76, 0
	if header {
		limit -= len(start) + len(end)
		out.WriteString(start)
	}
	ends := func(i int) int {
		switch {
		case s[i] == '\n':
			return 1
		case s[i] != '\r':
			return 0
		case i+1 < len(s) && s[i+1] == '\n':
			return 2
		}
		return 1
	}
	for i := 0; i < len(s); i++ {
		c, last := s[i], i == len(s)-1
		quoted := (c < ' ' || c > '~' || c == '=') && c != '\t'
		if c == '\t' || c == ' ' {
			quoted = header || last || ends(i+1) > 0
		}
		if !last {
			if n := ends(i); n > 0 {
				out.WriteString("\r\n")
				i += n - 1
				width = 0
				continue
			}
		}
		n := 1
		if quoted {
			n = 3
		}
		long := n
		if !last {
			long++ // for the = of a line that goes on
		}
		if width+long > limit {
			if header {
				out.WriteString(end + "\r\n " + start)
			} else {
				out.WriteString("=\r\n")
			}
			width = 0
		}
		if quoted {
			fmt.Fprintf(out, "=%02X", c)
		} else {
			out.WriteByte(c)
		}
		width += n
	}
	if header {
		out.WriteString(end)
	}
}
