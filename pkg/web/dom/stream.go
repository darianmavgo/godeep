package dom

import (
	"slices"
	"strings"
	"unicode/utf8"

	"godeep/pkg/web/html"
)

// Stream parses a document that comes in parts, and says what each part adds to
// it. It never changes what it has given out: whoever has the document does that
// (Piece.Add), when they want it.
type Stream struct {
	line, column int // see Place
	in  *html.Stream
	doc *Node
	out []Piece

	mode html.Mode
}

// Piece is what the parser does next to the document. The pieces are in the order
// of the document.
type Piece struct {
	Parent *Node
	Before *Node // the child of Parent it goes before, if that is there; else it goes last
	Kids   []*Node
	Moved  bool // Kids were in the document already

	Text  string // more for the text Parent, which was given out as a child of In
	In    *Node
	Attrs [][2]string // more for the element Parent, if it hasn't got them

	Mode html.Mode // of the document Parent

	Shadow bool // there are templates of shadow trees in Kids
}

// NewStream returns the parser of a document, which has nothing in it yet.
func NewStream(scripting bool) *Stream {
	return &Stream{in: html.NewStream(scripting), doc: &Node{Type: TypeDocument}}
}

// NewWriter returns the parser of what scripts write to doc, which is empty. Its
// Write stops behind each script, and Rest is what it has left then.
func NewWriter(doc *Node) *Stream {
	s := &Stream{in: html.NewStream(true), doc: doc}
	s.in.Scripts = true
	return s
}

// Place is how far the parser has come (html.Stream.Place).
func (s *Stream) Place() (line, col int32) { return s.in.Place() }

// Rest takes what Write has left because it stopped behind a script.
func (s *Stream) Rest() string { return s.in.Rest() }

// Doc is the document.
func (s *Stream) Doc() *Node { return s.doc }

// Reached is the line and column up to which the text is parsed, from 0. The end of the
// document counts as a character, as in Chromium's recordings.
func (s *Stream) Reached() (line, column int) { return s.line, s.column }

// TextEnd is the place where a document ends that is parsed at once.
func TextEnd(text string) [2]int {
	var s Stream
	s.pass(text, true)
	return [2]int{s.line, s.column}
}

func (s *Stream) pass(text string, last bool) {
	if n := strings.Count(text, "\n"); n > 0 {
		s.line, s.column = s.line+n, 0
		text = text[strings.LastIndexByte(text, '\n')+1:]
	}
	s.column += utf8.RuneCountInString(text)
	if last {
		s.column++
	}
}

// Write parses the next part; last is that nothing follows it.
func (s *Stream) Write(text string, last bool) ([]Piece, error) {
	s.pass(text, last)
	err := s.in.Write(text, last)
	s.out = nil
	if m := s.in.Doc().Mode; m != s.mode {
		s.mode = m
		s.out = append(s.out, Piece{Parent: s.doc, Mode: m})
	}
	s.grown(s.in.Doc(), s.doc)
	return s.out, err
}

// whole are the elements that are only of use with all that is in them.
func whole(n *html.Node) bool {
	switch n.Data {
	case "script", "style", "title", "textarea", "template", "svg", "math", "select", "object", "video", "audio", "picture", "noscript", "iframe":
		return true
	}
	return false
}

// grown finds what is new in from, whose copy is to.
func (s *Stream) grown(from *html.Node, to *Node) {
	if to.Content != nil && to.Type == TypeElement {
		to = to.Content
	}
	var fresh []*Node
	var inside []*html.Node // new ones that have old ones in them
	add := func(before *Node) {
		if len(fresh) == 0 {
			return
		}
		p := Piece{Parent: to, Before: before, Kids: fresh}
		for _, k := range fresh {
			k.Walk(func(n *Node) { p.Shadow = p.Shadow || n.Tag == "template" && n.Get("shadowrootmode") != "" })
		}
		s.out = append(s.out, p)
		fresh = nil
		for _, n := range inside {
			s.grown(n, n.Copy.(*Node))
		}
		inside = nil
	}
	for c := from.FirstChild; c != nil; c = c.NextSibling {
		if c.Copy == nil {
			if n := s.copy(c, from, to, &inside); n != nil {
				n.Parent = nil
				fresh = append(fresh, n)
			}
			continue
		}
		n := c.Copy.(*Node)
		if c.CopyIn != from {
			add(nil)
			c.CopyIn = from
			s.out = append(s.out, Piece{Parent: to, Before: nextCopy(c), Kids: []*Node{n}, Moved: true})
		} else {
			add(n)
		}
		switch {
		case c.Type == html.TextNode:
			if len(c.Data) > c.Copied {
				s.out = append(s.out, Piece{Parent: n, Text: c.Data[c.Copied:], In: to})
				c.Copied = len(c.Data)
			}
		case c.Type == html.ElementNode:
			if len(c.Attr) > c.Copied {
				p := Piece{Parent: n}
				for _, a := range c.Attr[c.Copied:] {
					p.Attrs = append(p.Attrs, [2]string{a.Key, a.Val})
				}
				s.out = append(s.out, p)
				c.Copied = len(c.Attr)
			}
			s.grown(c, n)
		}
	}
	add(nil)
}

// nextCopy is the copy of the node behind c that is there.
func nextCopy(c *html.Node) *Node {
	for n := c.NextSibling; n != nil; n = n.NextSibling {
		if n.Copy != nil && n.CopyIn == c.Parent {
			return n.Copy.(*Node)
		}
	}
	return nil
}

// copy returns the copy of c, which had none, for the node to. inside gets the
// new nodes that have nodes in them which had one.
func (s *Stream) copy(c, from *html.Node, to *Node, inside *[]*html.Node) *Node {
	if c.Type == html.ElementNode && whole(c) && s.in.Open(c) {
		return nil
	}
	n := shallow(to.Owner, to, c)
	if to.Type == TypeDocument {
		n = shallow(to, to, c)
	}
	if n == nil {
		return nil
	}
	c.Copy, c.CopyIn, c.Copied = n, from, len(c.Data)
	if c.Type != html.ElementNode {
		return n
	}
	c.Copied = len(c.Attr)
	in, old := n, false
	if n.Content != nil {
		in = n.Content
	}
	for k := c.FirstChild; k != nil; k = k.NextSibling {
		old = old || k.Copy != nil
	}
	if old {
		*inside = append(*inside, c) // grown puts them in
		return n
	}
	for k := c.FirstChild; k != nil; k = k.NextSibling {
		if kn := s.copy(k, c, in, inside); kn != nil {
			in.Children = append(in.Children, kn)
		}
	}
	return n
}

// Add does p to the document.
func (p Piece) Add() {
	switch {
	case p.Mode != 0:
		p.Parent.Mode = p.Mode
	case p.Text != "":
		p.Parent.Text += p.Text
	case p.Attrs != nil:
		for _, a := range p.Attrs {
			if !p.Parent.HasAttr(a[0]) {
				p.Parent.SetAttr(a[0], a[1])
			}
		}
	default:
		before := p.Before
		if before != nil && before.Parent != p.Parent {
			before = nil
		}
		if p.Moved {
			for _, k := range p.Kids {
				_ = p.Parent.InsertBefore(k, before)
			}
			return
		}
		_ = p.Parent.InsertBefore(&Node{Type: TypeFragment, Owner: p.Parent.Document(), Children: slices.Clone(p.Kids)}, before)
		if p.Shadow {
			p.Parent.AttachShadowRoots()
		}
	}
}
