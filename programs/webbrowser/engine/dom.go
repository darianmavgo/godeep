package engine

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"io"
	"net/url"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// Loader fetches the bytes of a resource URL (http, https, file, or a
// resolved relative URL). It must return promptly when ctx is cancelled.
type Loader func(ctx context.Context, u string) ([]byte, error)

// Document is a parsed page with its style rules.
type Document struct {
	ctx     context.Context
	URL     *url.URL
	Root    *html.Node // the document node
	XML     bool
	Title   string
	rules   *ruleSet
	matcher *matcher
	load    Loader
	fonts   *fontSet
	env     styleEnv
	images  map[string]*imageEntry
	styles  map[*html.Node]*Style
	sheets  int
	quirks  bool
}

// errNoLoader is returned for resources when no loader is configured.
var errNoLoader = errors.New("engine: no loader")

// fetch loads a URL, decoding data: URLs itself.
func (d *Document) fetch(u string) ([]byte, error) {
	if strings.HasPrefix(u, "data:") {
		return decodeDataURL(u)
	}
	if d.load == nil {
		return nil, errNoLoader
	}
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	return d.load(d.ctx, u)
}

func decodeDataURL(u string) ([]byte, error) {
	rest := strings.TrimPrefix(u, "data:")
	i := strings.IndexByte(rest, ',')
	if i < 0 {
		return nil, errors.New("engine: bad data URL")
	}
	meta, payload := rest[:i], rest[i+1:]
	if strings.HasSuffix(strings.ToLower(meta), ";base64") {
		payload, _ = url.PathUnescape(payload)
		payload = strings.Map(func(r rune) rune {
			if isHTMLSpace(r) {
				return -1
			}
			return r
		}, payload)
		if b, err := base64.StdEncoding.DecodeString(payload); err == nil {
			return b, nil
		}
		return base64.RawStdEncoding.DecodeString(strings.TrimRight(payload, "="))
	}
	s, err := url.PathUnescape(payload)
	if err != nil {
		return []byte(payload), nil
	}
	return []byte(s), nil
}

// resolve resolves ref against base.
func resolveURL(base *url.URL, ref string) string {
	ref = strings.TrimSpace(ref)
	if strings.HasPrefix(ref, "data:") {
		return ref
	}
	if base == nil {
		return ref
	}
	r, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	return base.ResolveReference(r).String()
}

// parseDocument parses src as HTML, or as XHTML when isXML.
func parseDocument(src []byte, isXML bool) (*html.Node, []string, bool, error) {
	if isXML {
		root, pis, err := parseXHTML(src)
		if err == nil {
			return root, pis, true, nil
		}
	}
	root, err := html.Parse(bytes.NewReader(src))
	return root, nil, false, err
}

// parseXHTML builds an html.Node tree from XML. It returns the hrefs of
// xml-stylesheet processing instructions too.
func parseXHTML(src []byte) (*html.Node, []string, error) {
	dec := xml.NewDecoder(bytes.NewReader(src))
	dec.Strict = false
	dec.AutoClose = xml.HTMLAutoClose
	dec.Entity = xml.HTMLEntity
	doc := &html.Node{Type: html.DocumentNode}
	cur := doc
	var pis []string
	sawRoot := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := &html.Node{Type: html.ElementNode, Data: t.Name.Local, Namespace: t.Name.Space}
			if t.Name.Space == "http://www.w3.org/1999/xhtml" {
				n.Namespace = ""
			}
			for _, a := range t.Attr {
				key := a.Name.Local
				switch a.Name.Space {
				case "", "http://www.w3.org/1999/xhtml":
				case "xmlns":
					continue
				case "http://www.w3.org/XML/1998/namespace", "xml":
					key = "xml:" + key
				default:
					key = a.Name.Space + ":" + key
				}
				if a.Name.Space == "" && key == "xmlns" {
					continue
				}
				n.Attr = append(n.Attr, html.Attribute{Key: key, Val: a.Value})
			}
			cur.AppendChild(n)
			cur = n
			sawRoot = true
		case xml.EndElement:
			if cur.Parent != nil {
				cur = cur.Parent
			}
		case xml.CharData:
			if cur == doc {
				continue
			}
			if lc := cur.LastChild; lc != nil && lc.Type == html.TextNode {
				lc.Data += string(t)
			} else {
				cur.AppendChild(&html.Node{Type: html.TextNode, Data: string(t)})
			}
		case xml.Comment:
			cur.AppendChild(&html.Node{Type: html.CommentNode, Data: string(t)})
		case xml.ProcInst:
			if t.Target == "xml-stylesheet" && !sawRoot {
				pi := string(t.Inst)
				typ := piAttr(pi, "type")
				if (typ == "" || strings.EqualFold(typ, "text/css")) && piAttr(pi, "alternate") != "yes" {
					if h := piAttr(pi, "href"); h != "" {
						pis = append(pis, h)
					}
				}
			}
		}
	}
	if !sawRoot {
		return nil, nil, errors.New("engine: empty XML document")
	}
	return doc, pis, nil
}

func piAttr(pi, name string) string {
	i := strings.Index(pi, name+"=")
	if i < 0 {
		return ""
	}
	rest := pi[i+len(name)+1:]
	if rest == "" {
		return ""
	}
	q := rest[0]
	if q != '"' && q != '\'' {
		return ""
	}
	j := strings.IndexByte(rest[1:], q)
	if j < 0 {
		return ""
	}
	return rest[1 : 1+j]
}

// --- stylesheets ---

// mediaMatches evaluates a media query list for a screen viewport.
func (d *Document) mediaMatches(vals []cv) bool {
	vals = trimWS(vals)
	if len(vals) == 0 {
		return true
	}
	var queries [][]cv
	start := 0
	for i := 0; i <= len(vals); i++ {
		if i == len(vals) || vals[i].Kind == tComma && !vals[i].Block {
			queries = append(queries, nonWS(vals[start:i]))
			start = i + 1
		}
	}
	for _, q := range queries {
		if d.queryMatches(q) {
			return true
		}
	}
	return false
}

func (d *Document) queryMatches(q []cv) bool {
	if len(q) == 0 {
		return false
	}
	not := false
	i := 0
	if k, ok := kwOf(q[0]); ok && (k == "not" || k == "only") {
		not = k == "not"
		i++
	}
	result := true
	expectAnd := false
	for ; i < len(q); i++ {
		v := q[i]
		if expectAnd {
			if k, ok := kwOf(v); ok && k == "and" {
				expectAnd = false
				continue
			}
			return false
		}
		switch {
		case v.Kind == tIdent && !v.Block:
			switch strings.ToLower(v.Value) {
			case "all", "screen":
			case "print", "speech", "aural", "braille", "embossed", "handheld", "projection", "tty", "tv":
				result = false
			default:
				return false
			}
		case v.Block && v.Kind == tLParen:
			m, ok := d.featureMatches(v.Children)
			if !ok {
				return false
			}
			result = result && m
		default:
			return false
		}
		expectAnd = true
	}
	return result != not
}

func (d *Document) featureMatches(vals []cv) (bool, bool) {
	vals = nonWS(vals)
	if len(vals) == 0 {
		return false, false
	}
	name, ok := kwOf(vals[0])
	if !ok {
		return false, false
	}
	if len(vals) == 1 {
		switch name {
		case "color", "width", "height", "grid", "orientation":
			return name != "grid", true
		}
		return false, true
	}
	if len(vals) != 3 || vals[1].Kind != tColon {
		return false, false
	}
	v := vals[2]
	cmp := func(x float64, base string) (bool, bool) {
		var lim float64
		switch {
		case v.Kind == tNumber && (name == "color" || name == "min-color" || name == "max-color" || strings.HasSuffix(name, "grid") || strings.HasSuffix(name, "monochrome")):
			lim = v.Num
		default:
			dd, ok := parseLen(v, false, false)
			if !ok {
				return false, false
			}
			lim = toPx(dd, 16, nil, &d.env)
		}
		switch {
		case strings.HasPrefix(base, "min-"):
			return x >= lim, true
		case strings.HasPrefix(base, "max-"):
			return x <= lim, true
		}
		return x == lim, true
	}
	switch name {
	case "width", "min-width", "max-width", "device-width", "min-device-width", "max-device-width":
		return cmp(d.env.vw, name)
	case "height", "min-height", "max-height", "device-height", "min-device-height", "max-device-height":
		return cmp(d.env.vh, name)
	case "color", "min-color", "max-color":
		return cmp(8, name)
	case "monochrome", "min-monochrome", "max-monochrome", "grid":
		return cmp(0, name)
	case "orientation":
		k, _ := kwOf(v)
		if d.env.vh >= d.env.vw {
			return k == "portrait", true
		}
		return k == "landscape", true
	}
	return false, true
}

// addSheet parses CSS and adds its rules.
func (d *Document) addSheet(src string, base *url.URL, o origin, depth int) {
	if depth > 8 || d.ctx.Err() != nil {
		return
	}
	src = strings.TrimPrefix(src, "\uFEFF")
	d.sheets++
	d.addRules(parseRules(tokenize(src), true), base, o, depth, true)
}

func (d *Document) addRules(rules []rule, base *url.URL, o origin, depth int, top bool) {
	importsAllowed := top
	for _, r := range rules {
		switch r.At {
		case "":
			importsAllowed = false
			if !r.HasBody {
				continue
			}
			sels, ok := parseSelectorList(r.Prelude)
			if !ok {
				continue
			}
			var decls []decl
			for _, dc := range parseDeclarations(r.Block) {
				decls = append(decls, expandDecl(dc)...)
			}
			// Resolve URLs against the sheet's base now.
			for i := range decls {
				decls[i].val = absolutize(decls[i].val, base)
			}
			for _, s := range sels {
				d.rules.add(s, decls, o)
			}
		case "charset":
		case "import":
			if !importsAllowed || r.HasBody {
				continue
			}
			pre := nonWS(r.Prelude)
			if len(pre) == 0 {
				continue
			}
			var href string
			switch {
			case pre[0].Kind == tString:
				href = pre[0].Value
			default:
				u, ok := parseURL(pre[0])
				if !ok {
					continue
				}
				href = string(u)
			}
			// Media list follows the URL.
			media := afterN(r.Prelude, 1)
			if !d.mediaMatches(media) {
				continue
			}
			abs := resolveURL(base, href)
			b, err := d.fetch(abs)
			if err != nil {
				continue
			}
			nb, _ := url.Parse(abs)
			d.addSheet(string(b), nb, o, depth+1)
		case "media":
			importsAllowed = false
			if r.HasBody && d.mediaMatches(r.Prelude) {
				d.addRules(parseRulesCV(r.Block, false), base, o, depth, false)
			}
		case "supports":
			importsAllowed = false
			if r.HasBody {
				d.addRules(parseRulesCV(r.Block, false), base, o, depth, false)
			}
		case "font-face":
			importsAllowed = false
			if r.HasBody {
				d.addFontFace(parseDeclarations(r.Block), base)
			}
		case "namespace":
		default:
			importsAllowed = false
		}
	}
}

func absolutize(v any, base *url.URL) any {
	switch x := v.(type) {
	case urlV:
		return urlV(resolveURL(base, string(x)))
	case []contentItem:
		out := make([]contentItem, len(x))
		copy(out, x)
		for i := range out {
			if out[i].kind == "url" {
				out[i].str = resolveURL(base, out[i].str)
			}
		}
		return out
	}
	return v
}

// parseRulesCV parses rules out of already-parsed component values.
func parseRulesCV(vals []cv, top bool) []rule {
	var out []rule
	i := 0
	for i < len(vals) {
		v := vals[i]
		switch {
		case !v.Block && v.Kind == tWhitespace:
			i++
		case !v.Block && (v.Kind == tCDO || v.Kind == tCDC) && top:
			i++
		case !v.Block && v.Kind == tAtKeyword:
			r := rule{At: strings.ToLower(v.Value)}
			i++
			for i < len(vals) {
				x := vals[i]
				if !x.Block && x.Kind == tSemicolon {
					i++
					break
				}
				if x.Block && x.Kind == tLBrace {
					r.Block, r.HasBody = x.Children, true
					i++
					break
				}
				r.Prelude = append(r.Prelude, x)
				i++
			}
			out = append(out, r)
		default:
			var r rule
			done := false
			for i < len(vals) {
				x := vals[i]
				i++
				if x.Block && x.Kind == tLBrace {
					r.Block, r.HasBody = x.Children, true
					done = true
					break
				}
				r.Prelude = append(r.Prelude, x)
			}
			if done {
				out = append(out, r)
			}
		}
	}
	return out
}

// parseRules parses a stylesheet's tokens into rules.
func parseRules(toks []token, top bool) []rule {
	p := &parser{toks: toks}
	var vals []cv
	for p.peek().Kind != tEOF {
		vals = append(vals, p.componentValue())
	}
	return parseRulesCV(vals, top)
}

// collectSheets walks the document in tree order adding <style> and
// <link rel=stylesheet> sheets.
func (d *Document) collectSheets(n *html.Node, pis []string) {
	for _, h := range pis {
		abs := resolveURL(d.URL, h)
		if b, err := d.fetch(abs); err == nil {
			u, _ := url.Parse(abs)
			d.addSheet(string(b), u, originAuthor, 0)
		}
	}
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Namespace == "" {
			switch strings.ToLower(n.Data) {
			case "style":
				typ, _ := attr(n, "type")
				media, _ := attr(n, "media")
				if (typ == "" || strings.EqualFold(strings.TrimSpace(typ), "text/css")) && d.mediaMatches(parseComponentValues(media)) {
					var b strings.Builder
					for c := n.FirstChild; c != nil; c = c.NextSibling {
						if c.Type == html.TextNode {
							b.WriteString(c.Data)
						}
					}
					d.addSheet(b.String(), d.URL, originAuthor, 0)
				}
			case "link":
				rel, _ := attr(n, "rel")
				href, ok := attr(n, "href")
				rels := strings.Fields(strings.ToLower(rel))
				if ok && oneOf("stylesheet", rels) && !oneOf("alternate", rels) {
					typ, _ := attr(n, "type")
					media, _ := attr(n, "media")
					if (typ == "" || strings.EqualFold(typ, "text/css")) && d.mediaMatches(parseComponentValues(media)) {
						abs := resolveURL(d.URL, href)
						if b, err := d.fetch(abs); err == nil {
							u, _ := url.Parse(abs)
							d.addSheet(string(b), u, originAuthor, 0)
						}
					}
				}
			case "title":
				if d.Title == "" {
					d.Title = strings.TrimSpace(textContent(n))
				}
			case "base":
				if h, ok := attr(n, "href"); ok {
					if u, err := url.Parse(resolveURL(d.URL, h)); err == nil {
						d.URL = u
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
}

func textContent(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

// --- presentational hints ---

func (d *Document) presentational(n *html.Node) []decl {
	if n.Namespace != "" {
		return nil
	}
	var out []decl
	add := func(prop string, v any) { out = append(out, decl{prop: prop, val: v}) }
	lenAttr := func(name, prop string, pct bool) {
		if v, ok := attr(n, name); ok {
			if d, ok := parseHTMLLength(v, pct); ok {
				add(prop, d)
			}
		}
	}
	colorAttr := func(name, prop string) {
		if v, ok := attr(n, name); ok {
			if c, ok := parseLegacyColor(v); ok {
				add(prop, c)
			}
		}
	}
	tag := strings.ToLower(n.Data)
	switch tag {
	case "body":
		colorAttr("bgcolor", "background-color")
		colorAttr("text", "color")
		if v, ok := attr(n, "background"); ok {
			add("background-image", urlV(resolveURL(d.URL, v)))
		}
	case "table":
		colorAttr("bgcolor", "background-color")
		lenAttr("width", "width", true)
		lenAttr("height", "height", true)
		if v, ok := attr(n, "cellspacing"); ok {
			if dd, ok := parseHTMLLength(v, false); ok {
				add("border-spacing", pair{dd, dd})
			}
		}
		if v, ok := attr(n, "border"); ok {
			w := 1.0
			if x, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				w = float64(x)
			}
			for _, sd := range []string{"top", "right", "bottom", "left"} {
				add("border-"+sd+"-width", dim{w, "px"})
				add("border-"+sd+"-style", kw("outset"))
				add("border-"+sd+"-color", colorV{128, 128, 128, 255})
			}
		}
		if v, ok := attr(n, "align"); ok {
			switch strings.ToLower(v) {
			case "center":
				add("margin-left", kw("auto"))
				add("margin-right", kw("auto"))
			case "left", "right":
				add("float", kw(strings.ToLower(v)))
			}
		}
	case "td", "th":
		colorAttr("bgcolor", "background-color")
		lenAttr("width", "width", true)
		lenAttr("height", "height", true)
		if v, ok := attr(n, "align"); ok {
			add("text-align", kw(strings.ToLower(v)))
		}
		if v, ok := attr(n, "valign"); ok {
			add("vertical-align", kw(strings.ToLower(v)))
		}
		if hasAttr(n, "nowrap") {
			add("white-space", kw("nowrap"))
		}
		// cellpadding / border from the table.
		for t := n.Parent; t != nil; t = t.Parent {
			if t.Type == html.ElementNode && strings.EqualFold(t.Data, "table") {
				if v, ok := attr(t, "cellpadding"); ok {
					if dd, ok := parseHTMLLength(v, false); ok {
						for _, sd := range []string{"top", "right", "bottom", "left"} {
							add("padding-"+sd, dd)
						}
					}
				}
				if v, ok := attr(t, "border"); ok && strings.TrimSpace(v) != "0" {
					for _, sd := range []string{"top", "right", "bottom", "left"} {
						add("border-"+sd+"-width", dim{1, "px"})
						add("border-"+sd+"-style", kw("inset"))
						add("border-"+sd+"-color", colorV{128, 128, 128, 255})
					}
				}
				break
			}
		}
	case "tr", "thead", "tbody", "tfoot":
		colorAttr("bgcolor", "background-color")
		lenAttr("height", "height", true)
		if v, ok := attr(n, "align"); ok {
			add("text-align", kw(strings.ToLower(v)))
		}
		if v, ok := attr(n, "valign"); ok {
			add("vertical-align", kw(strings.ToLower(v)))
		}
	case "col", "colgroup":
		lenAttr("width", "width", true)
	case "img", "object", "embed", "iframe", "video", "canvas", "input":
		lenAttr("width", "width", true)
		lenAttr("height", "height", true)
		if v, ok := attr(n, "border"); ok && tag != "input" {
			if dd, ok := parseHTMLLength(v, false); ok {
				for _, sd := range []string{"top", "right", "bottom", "left"} {
					add("border-"+sd+"-width", dd)
					add("border-"+sd+"-style", kw("solid"))
				}
			}
		}
		if v, ok := attr(n, "hspace"); ok {
			if dd, ok := parseHTMLLength(v, false); ok {
				add("margin-left", dd)
				add("margin-right", dd)
			}
		}
		if v, ok := attr(n, "vspace"); ok {
			if dd, ok := parseHTMLLength(v, false); ok {
				add("margin-top", dd)
				add("margin-bottom", dd)
			}
		}
		if v, ok := attr(n, "align"); ok {
			switch strings.ToLower(v) {
			case "left", "right":
				add("float", kw(strings.ToLower(v)))
			case "middle", "center":
				add("vertical-align", kw("middle"))
			case "top", "bottom":
				add("vertical-align", kw(strings.ToLower(v)))
			}
		}
	case "font":
		colorAttr("color", "color")
		if v, ok := attr(n, "face"); ok {
			add("font-family", fontFamilies(strings.Split(v, ",")))
		}
		if v, ok := attr(n, "size"); ok {
			if s, ok := legacyFontSize(v); ok {
				add("font-size", kw(s))
			}
		}
	case "p", "div", "h1", "h2", "h3", "h4", "h5", "h6", "caption":
		if v, ok := attr(n, "align"); ok {
			v = strings.ToLower(v)
			if tag == "caption" {
				if v == "bottom" {
					add("caption-side", kw("bottom"))
				}
			} else if oneOf(v, []string{"left", "right", "center", "justify"}) {
				add("text-align", kw(v))
			}
		}
	case "hr":
		lenAttr("width", "width", true)
		if v, ok := attr(n, "size"); ok {
			if dd, ok := parseHTMLLength(v, false); ok {
				add("height", dim{dd.V - 2, "px"})
			}
		}
		colorAttr("color", "border-top-color")
	case "ul", "ol", "li":
		if v, ok := attr(n, "type"); ok {
			m := map[string]string{"1": "decimal", "a": "lower-alpha", "A": "upper-alpha", "i": "lower-roman",
				"I": "upper-roman", "disc": "disc", "circle": "circle", "square": "square"}
			if t, ok := m[v]; ok {
				add("list-style-type", kw(t))
			} else if t, ok := m[strings.ToLower(v)]; ok {
				add("list-style-type", kw(t))
			}
		}
	}
	if v, ok := attr(n, "dir"); ok {
		v = strings.ToLower(strings.TrimSpace(v))
		if v == "ltr" || v == "rtl" {
			add("direction", kw(v))
			if tag != "bdi" {
				add("unicode-bidi", kw("isolate"))
			}
		}
	}
	if hasAttr(n, "hidden") {
		add("display", kw("none"))
	}
	return out
}

func legacyFontSize(v string) (string, bool) {
	v = strings.TrimSpace(v)
	rel := 0
	if strings.HasPrefix(v, "+") || strings.HasPrefix(v, "-") {
		rel = 1
		if v[0] == '-' {
			rel = -1
		}
		v = v[1:]
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return "", false
	}
	if rel != 0 {
		n = 3 + rel*n
	}
	n = max(1, min(7, n))
	return []string{"", "x-small", "small", "medium", "large", "x-large", "xx-large", "xxx-large"}[n], true
}

func parseHTMLLength(v string, pct bool) (dim, bool) {
	v = strings.TrimSpace(v)
	i := 0
	for i < len(v) && (v[i] >= '0' && v[i] <= '9' || v[i] == '.') {
		i++
	}
	if i == 0 {
		return dim{}, false
	}
	f, err := strconv.ParseFloat(v[:i], 64)
	if err != nil {
		return dim{}, false
	}
	if pct && i < len(v) && v[i] == '%' {
		return dim{f, "%"}, true
	}
	return dim{f, "px"}, true
}

func parseLegacyColor(v string) (colorV, bool) {
	v = strings.TrimSpace(v)
	if v == "" || strings.EqualFold(v, "transparent") {
		return colorV{}, false
	}
	if c, ok := namedColors[strings.ToLower(v)]; ok {
		return colorV{uint8(c >> 16), uint8(c >> 8), uint8(c), 255}, true
	}
	if len(v) == 4 && v[0] == '#' {
		if c, ok := parseHexColor(v[1:]); ok {
			return c.(colorV), true
		}
	}
	// The HTML "rules for parsing a legacy colour value".
	s := strings.TrimPrefix(v, "#")
	b := []byte(s)
	for i, c := range b {
		if !isHex(rune(c)) {
			b[i] = '0'
		}
	}
	for len(b) == 0 || len(b)%3 != 0 {
		b = append(b, '0')
	}
	l := len(b) / 3
	parts := [3][]byte{b[:l], b[l : 2*l], b[2*l:]}
	if l > 8 {
		for i := range parts {
			parts[i] = parts[i][l-8:]
		}
		l = 8
	}
	for l > 2 && parts[0][0] == '0' && parts[1][0] == '0' && parts[2][0] == '0' {
		for i := range parts {
			parts[i] = parts[i][1:]
		}
		l--
	}
	var c [3]uint8
	for i := range parts {
		p := parts[i]
		if len(p) > 2 {
			p = p[:2]
		}
		n, _ := strconv.ParseUint(string(p), 16, 8)
		c[i] = uint8(n)
	}
	return colorV{c[0], c[1], c[2], 255}, true
}
