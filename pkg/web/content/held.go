package content

import (
	"strings"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
)

// What follows a script that the parser waits for is not in the document until
// that script has run, as in any browser. The file is parsed at once, so that
// what it needs can download; then the rest is taken out again, and comes in
// piece by piece as the scripts run.

// heldPart are nodes of the file that come last in parent.
type heldPart struct {
	parent *dom.Node
	kids   []*dom.Node
}

// holdsUp reports whether the parser waits for the script n.
func holdsUp(n *dom.Node) bool {
	return isExecutableScript(n) && !afterParsing(n) && (isData(n) || !(n.HasAttr("async") && strings.TrimSpace(n.Get("src")) != ""))
}

// holdRest takes out what follows the first script that the parser waits for.
func (p *Page) holdRest() {
	var first *dom.Node
	p.Doc.Walk(func(n *dom.Node) {
		if first == nil && holdsUp(n) {
			first = n
		}
	})
	if first == nil {
		return
	}
	p.held = cutAfter(first)
	for n, s := range p.sheets.of {
		if !isConnected(n) {
			if p.heldSheets == nil {
				p.heldSheets = map[*dom.Node]*sheet{}
			}
			p.heldSheets[n] = s
			delete(p.sheets.of, n)
		}
	}
}

// cutAfter takes what follows n, in document order, out of the tree n is in.
// The parts are in that order.
func cutAfter(n *dom.Node) []heldPart {
	var parts []heldPart
	for ; n.Parent != nil; n = n.Parent {
		up, i := n.Parent, n.Index()+1
		if i == len(up.Children) {
			continue
		}
		rest := up.Children[i:]
		up.Children = up.Children[:i:i]
		for _, k := range rest {
			k.Parent = nil
		}
		up.MarkStyle(dom.StyleKids)
		parts = append(parts, heldPart{up, rest})
	}
	return parts
}

// wholeDoc visits the nodes of the document, and then those that are held.
func (p *Page) wholeDoc(fn func(*dom.Node)) {
	p.Doc.Walk(fn)
	for _, h := range p.held {
		for _, k := range h.kids {
			k.Walk(fn)
		}
	}
}

// bring puts what is held into the document, up to and with the node n, or all
// of it if n is nil. came gets each node that is put in, with what is in it.
func (p *Page) bring(n *dom.Node, came func(*dom.Node)) {
	if len(p.held) == 0 {
		return
	}
	held := p.held
	if n == nil {
		p.held = nil
		for _, h := range held {
			p.putIn(h.parent, h.kids, came)
		}
	} else {
		top := n
		for top.Parent != nil {
			top = top.Parent
		}
		j, i := findHeld(held, func(k *dom.Node) bool { return k == top })
		if j < 0 {
			return // it is in already, or a script has taken it
		}
		p.held = append(cutAfter(n), restOf(held, j, i)...)
		for _, h := range held[:j] {
			p.putIn(h.parent, h.kids, came)
		}
		p.putIn(held[j].parent, held[j].kids[:i+1], came)
	}
	for n, s := range p.heldSheets {
		if isConnected(n) {
			delete(p.heldSheets, n)
			p.sheets.of[n] = s
			p.sheetsChanged(n)
		}
	}
}

// openBody puts the body into the document, with nothing in it yet: a script in
// the head writes what belongs there, and that ends the head. What was to come in
// it is in the body now.
func (p *Page) openBody(came func(*dom.Node)) {
	held := p.held
	j, i := findHeld(held, func(k *dom.Node) bool { return k.Tag == "body" && k.NS == "" })
	if j < 0 {
		return
	}
	body := held[j].kids[i]
	var kids []*dom.Node
	for _, h := range held[:j] {
		kids = append(kids, h.kids...)
	}
	kids = append(kids, body.Children...)
	body.Children = nil
	for _, k := range kids {
		k.Parent = nil
	}
	p.held = append([]heldPart{{body, kids}}, restOf(held, j, i)...)
	p.putIn(held[j].parent, held[j].kids[:i+1], came)
}

// findHeld is the part and the place in it of the node that is asked for, or
// -1.
func findHeld(held []heldPart, is func(*dom.Node) bool) (part, at int) {
	for j, h := range held {
		for i, k := range h.kids {
			if is(k) {
				return j, i
			}
		}
	}
	return -1, -1
}

// restOf is what of held follows node i of part j.
func restOf(held []heldPart, j, i int) []heldPart {
	h := held[j]
	if i+1 == len(h.kids) {
		return held[j+1:]
	}
	return append([]heldPart{{h.parent, h.kids[i+1:]}}, held[j+1:]...)
}

// putIn adds kids at the end of parent, as the parser does.
func (p *Page) putIn(parent *dom.Node, kids []*dom.Node, came func(*dom.Node)) {
	if len(kids) == 0 {
		return
	}
	kids = append([]*dom.Node(nil), kids...) // the tree goes on with its own list
	add := func() bool {
		return parent.InsertBefore(&dom.Node{Type: dom.TypeFragment, Owner: parent.Document(), Children: kids}, nil) == nil
	}
	if p.JSDOM == nil {
		add()
	} else {
		p.JSDOM.Parsed(parent, kids, add)
	}
	for _, k := range kids {
		came(k)
	}
}

// blankFor is how long a page that has no body yet leaves the one before it on
// the screen.
const blankFor = 500 * time.Millisecond
