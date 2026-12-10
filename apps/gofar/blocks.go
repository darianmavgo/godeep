package gofar

import (
	"image"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// MaxLayers is how many layers of HTML tags GoFar lays out as boxes,
// counted from <body>'s children (layer 1). An element deeper than that
// gets no box of its own: its text, links and images flow into its
// layer-4 ancestor, with a line break where a block of it began. So deep
// markup still reads, and the page is never more than four boxes deep
// (godeep's UI cap is five; the window is the fifth).
//
// Tags the HTML parser makes up (<tbody>) and inline tags (<a>, <em>,
// <code>, …) are not layers.
const MaxLayers = 4

// BlockKind is how a block is drawn.
type BlockKind int

const (
	BlockBox     BlockKind = iota // a container: <div>, <section>, <main>, an unknown tag
	BlockText                     // a run of inline content (an anonymous box)
	BlockHeading                  // <h1>…<h6>: Level
	BlockList                     // <ul>, <ol>: Ordered
	BlockItem                     // <li>: Index (1-based) in an ordered list
	BlockPre                      // <pre>: Spans keep their line breaks
	BlockQuote                    // <blockquote>
	BlockTable                    // <table>: its children are rows
	BlockRow                      // <tr>: its children are cells
	BlockCell                     // <td>, <th>: Header
	BlockImage                    // <img>: Src, Alt, Image once loaded
	BlockRule                     // <hr>
)

// Block is one box of a page.
type Block struct {
	Kind     BlockKind
	Tag      string
	Layer    int // 1 for <body>'s children; 0 for the root and anonymous text
	Level    int // heading level
	Ordered  bool
	Index    int
	Header   bool
	Children []*Block
	Spans    []Span // BlockText and BlockPre

	Src, Alt string
	W, H     int         // width and height attributes, 0: none
	Image    image.Image // set by Open when it could load Src
}

// Span is a run of inline text in one style.
type Span struct {
	Text   string
	Href   string // a link's href as written (resolve it against the page)
	Bold   bool
	Italic bool
	Code   bool
	Break  bool // a line break before Text
}

// inlineStyle is the style an inline walk carries.
type inlineStyle struct {
	href               string
	bold, italic, code bool
	pre                bool
}

var (
	skipTags = map[string]bool{
		"head": true, "script": true, "style": true, "noscript": true, "template": true,
		"svg": true, "math": true, "iframe": true, "object": true, "embed": true, "canvas": true,
		"video": true, "audio": true, "input": true, "select": true, "textarea": true,
		"link": true, "meta": true, "base": true, "dialog": true, "map": true, "area": true,
	}
	// Inline tags don't make boxes or count as layers. <font> and
	// <center> are 1990s HTML: kept as plain inline and box, no effect.
	inlineTags = map[string]bool{
		"a": true, "span": true, "b": true, "strong": true, "i": true, "em": true,
		"code": true, "kbd": true, "samp": true, "var": true, "small": true, "sub": true,
		"sup": true, "abbr": true, "time": true, "label": true, "mark": true, "u": true,
		"s": true, "del": true, "ins": true, "cite": true, "q": true, "dfn": true,
		"bdi": true, "bdo": true, "wbr": true, "data": true, "output": true, "button": true,
		"font": true, "picture": true, "source": true, "slot": true, "tt": true,
	}
	// Transparent tags are walked through without a box or a layer.
	transparentTags = map[string]bool{"html": true, "body": true, "tbody": true, "thead": true, "tfoot": true}
)

// BuildBlocks lays out an HTML page as blocks, MaxLayers deep. The root
// is a BlockBox at layer 0 (the <body>).
func BuildBlocks(root *html.Node) *Block {
	page := &Block{Kind: BlockBox, Tag: "body"}
	walkBlocks(root, page, inlineStyle{})
	return page
}

// walkBlocks adds n's children to parent.
func walkBlocks(n *html.Node, parent *Block, st inlineStyle) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		switch c.Type {
		case html.TextNode:
			addText(parent, c.Data, st)
		case html.ElementNode:
			addElement(c, parent, st)
		}
	}
}

func addElement(n *html.Node, parent *Block, st inlineStyle) {
	tag := n.Data
	if skipTags[tag] || hiddenNode(n) {
		return
	}
	switch {
	case transparentTags[tag]:
		header := tag == "thead"
		if header {
			before := len(parent.Children)
			walkBlocks(n, parent, st)
			for _, r := range parent.Children[before:] {
				markHeader(r)
			}
			return
		}
		walkBlocks(n, parent, st)
		return
	case tag == "br":
		parent.inline().Spans = append(parent.inline().Spans, Span{Break: true})
		return
	case tag == "img":
		addImage(n, parent)
		return
	case inlineTags[tag]:
		walkBlocks(n, parent, inlineStyleOf(n, st))
		return
	}
	layer := parent.Layer + 1
	if layer > MaxLayers {
		// Too deep for a box: flow it into the parent, a line apart.
		t := parent.inline()
		if len(t.Spans) > 0 {
			t.Spans = append(t.Spans, Span{Break: true})
		}
		if tag == "pre" {
			st.pre, st.code = true, true
		}
		walkBlocks(n, parent, st)
		if t := parent.lastText(); t != nil && len(t.Spans) > 0 {
			t.Spans = append(t.Spans, Span{Break: true})
		}
		return
	}
	b := &Block{Kind: BlockBox, Tag: tag, Layer: layer}
	switch tag {
	case "h1", "h2", "h3", "h4", "h5", "h6":
		b.Kind, b.Level = BlockHeading, int(tag[1]-'0')
	case "ul", "ol", "menu":
		b.Kind, b.Ordered = BlockList, tag == "ol"
	case "li":
		b.Kind = BlockItem
		if parent.Kind == BlockList && parent.Ordered {
			n := 1
			for _, s := range parent.Children {
				if s.Kind == BlockItem {
					n++
				}
			}
			b.Index = n
		}
	case "pre":
		b.Kind = BlockPre
		st.pre, st.code = true, true
	case "blockquote":
		b.Kind = BlockQuote
	case "table":
		b.Kind = BlockTable
	case "tr":
		b.Kind = BlockRow
	case "td", "th":
		b.Kind, b.Header = BlockCell, tag == "th"
	case "hr":
		b.Kind = BlockRule
	case "caption":
		b.Kind = BlockHeading
		b.Level = 6
	}
	parent.Children = append(parent.Children, b)
	walkBlocks(n, b, st)
	if b.Kind == BlockPre {
		// Pre keeps its own text in one run.
		b.Spans = nil
		for _, c := range b.Children {
			b.Spans = append(b.Spans, c.Spans...)
		}
		b.Children = nil
	}
	b.trim()
}

func markHeader(row *Block) {
	for _, c := range row.Children {
		if c.Kind == BlockCell {
			c.Header = true
		}
	}
}

func addImage(n *html.Node, parent *Block) {
	src := attr(n, "src")
	if src == "" {
		src = firstSrcset(attr(n, "srcset"))
	}
	if src == "" {
		return
	}
	w, _ := strconv.Atoi(attr(n, "width"))
	h, _ := strconv.Atoi(attr(n, "height"))
	// An image is a box of its own wherever it is (deep ones too): it
	// ends the text run before it.
	parent.Children = append(parent.Children, &Block{
		Kind: BlockImage, Tag: "img", Layer: min(parent.Layer+1, MaxLayers),
		Src: src, Alt: attr(n, "alt"), W: w, H: h,
	})
}

// firstSrcset is the first URL of a srcset.
func firstSrcset(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	first, _, _ := strings.Cut(s, ",")
	f := strings.Fields(first)
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

func inlineStyleOf(n *html.Node, st inlineStyle) inlineStyle {
	switch n.Data {
	case "a":
		if h := attr(n, "href"); h != "" && !strings.HasPrefix(strings.ToLower(h), "javascript:") {
			st.href = h
		}
	case "b", "strong":
		st.bold = true
	case "i", "em", "cite", "dfn":
		st.italic = true
	case "code", "kbd", "samp", "var", "tt":
		st.code = true
	}
	return st
}

func addText(parent *Block, s string, st inlineStyle) {
	if !st.pre {
		s = collapseSpace(s)
		if s == "" {
			return
		}
		// One space between runs: drop this one's if the last ends in one.
		if t := parent.lastText(); s[0] == ' ' && (t == nil || endsInSpace(t.Spans)) {
			s = s[1:]
			if s == "" {
				return
			}
		}
	}
	t := parent.inline()
	t.Spans = append(t.Spans, Span{Text: s, Href: st.href, Bold: st.bold, Italic: st.italic, Code: st.code})
}

// collapseSpace turns each run of white space into one space, keeping
// one at either end if there was one.
func collapseSpace(s string) string {
	var sb strings.Builder
	space := false
	for _, r := range s {
		switch r {
		case ' ', '\t', '\n', '\r', '\f':
			space = true
			continue
		}
		if space {
			sb.WriteByte(' ')
			space = false
		}
		sb.WriteRune(r)
	}
	if space {
		sb.WriteByte(' ')
	}
	return sb.String()
}

func endsInSpace(sp []Span) bool {
	if len(sp) == 0 {
		return true
	}
	last := sp[len(sp)-1]
	return (last.Break && last.Text == "") || strings.HasSuffix(last.Text, " ")
}

// inline is the text run new inline content goes in: the parent's last
// child when it is one, else a new one.
func (b *Block) inline() *Block {
	if t := b.lastText(); t != nil {
		return t
	}
	t := &Block{Kind: BlockText, Layer: b.Layer}
	b.Children = append(b.Children, t)
	return t
}

func (b *Block) lastText() *Block {
	if n := len(b.Children); n > 0 && b.Children[n-1].Kind == BlockText {
		return b.Children[n-1]
	}
	return nil
}

// trim drops b's empty text runs and the spaces and breaks at their ends.
func (b *Block) trim() {
	kept := b.Children[:0]
	for _, c := range b.Children {
		if c.Kind == BlockText {
			c.Spans = trimSpans(c.Spans)
			if len(c.Spans) == 0 {
				continue
			}
		}
		kept = append(kept, c)
	}
	b.Children = kept
	if b.Kind == BlockPre {
		b.Spans = trimPre(b.Spans)
	}
}

func trimSpans(sp []Span) []Span {
	blank := func(s Span) bool { return strings.TrimSpace(s.Text) == "" }
	for len(sp) > 0 && blank(sp[0]) {
		sp = sp[1:]
	}
	for len(sp) > 0 && blank(sp[len(sp)-1]) {
		sp = sp[:len(sp)-1]
	}
	if len(sp) == 0 {
		return nil
	}
	out := make([]Span, 0, len(sp))
	for _, s := range sp {
		if s.Break && s.Text == "" && len(out) > 0 && out[len(out)-1].Break && out[len(out)-1].Text == "" {
			continue // one break, not a column of them
		}
		if len(out) > 0 && endsInSpace(out) {
			s.Text = strings.TrimLeft(s.Text, " ")
		}
		out = append(out, s)
	}
	out[0].Text = strings.TrimLeft(out[0].Text, " ")
	out[0].Break = false
	last := &out[len(out)-1]
	last.Text = strings.TrimRight(last.Text, " ")
	return out
}

func trimPre(sp []Span) []Span {
	if len(sp) > 0 {
		sp[0].Text = strings.TrimPrefix(sp[0].Text, "\n")
		last := &sp[len(sp)-1]
		last.Text = strings.TrimRight(last.Text, "\n ")
	}
	return sp
}

// Text is b's inline text, without styles.
func (b *Block) Text() string {
	var sb strings.Builder
	for _, s := range b.Spans {
		if s.Break {
			sb.WriteByte('\n')
		}
		sb.WriteString(s.Text)
	}
	for _, c := range b.Children {
		if sb.Len() > 0 && c.Kind != BlockText {
			sb.WriteByte(' ')
		}
		sb.WriteString(c.Text())
	}
	return strings.TrimSpace(sb.String())
}

// Walk calls fn for b and every block in it, depth first.
func (b *Block) Walk(fn func(*Block)) {
	fn(b)
	for _, c := range b.Children {
		c.Walk(fn)
	}
}

// Depth is how many box layers deep b goes (anonymous text runs don't
// count): never more than MaxLayers.
func (b *Block) Depth() int {
	d := 0
	for _, c := range b.Children {
		if c.Kind != BlockText {
			d = max(d, c.Depth())
		}
	}
	if b.Layer > 0 {
		return max(d, b.Layer)
	}
	return d
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return strings.TrimSpace(a.Val)
		}
	}
	return ""
}

func hiddenNode(n *html.Node) bool {
	for _, a := range n.Attr {
		k := strings.ToLower(a.Key)
		v := strings.ToLower(strings.ReplaceAll(a.Val, " ", ""))
		if k == "hidden" || (k == "aria-hidden" && v == "true") {
			return true
		}
		if k == "style" && (strings.Contains(v, "display:none") || strings.Contains(v, "visibility:hidden")) {
			return true
		}
	}
	return false
}
