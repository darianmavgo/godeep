package devtools

import (
	"crypto/sha256"
	"encoding/binary"
	"slices"
	"strings"

	"github.com/darianmavgo/gomium/web/dom"
)

// patch makes a tree what new HTML says, and keeps the nodes that are the same in both,
// as Blink's DOMPatchSupport does: the client goes on showing them as they were.
type patch struct {
	e      editor
	unused map[digest]*summed // new nodes that aren't in the tree yet
}

func newPatch(e editor) *patch { return &patch{e, map[digest]*summed{}} }

type digest [sha256.Size]byte

// summed is a node, what it and all in it sum up to, and the same of its attributes.
type summed struct {
	n          *dom.Node
	all, attrs digest
	kids       []*summed
}

func (p *patch) sum(n *dom.Node, fresh bool) *summed {
	s := &summed{n: n}
	h := sha256.New()
	put := func(v string) {
		var size [8]byte
		binary.LittleEndian.PutUint64(size[:], uint64(len(v)))
		h.Write(size[:])
		h.Write([]byte(v))
	}
	put(string(rune('0' + nodeType(n))))
	put(n.NodeName())
	put(nodeValue(n))
	if n.Type == dom.TypeElement {
		for _, c := range n.Children {
			k := p.sum(c, fresh)
			h.Write(k.all[:])
			s.kids = append(s.kids, k)
		}
		if l := attributes(n); len(l) > 0 {
			s.attrs = sha256.Sum256([]byte(strings.Join(l, "\x00")))
			h.Write(s.attrs[:])
		}
	}
	h.Sum(s.all[:0])
	if fresh && p.unused[s.all] == nil {
		p.unused[s.all] = s
	}
	return s
}

// nodeValue is the nodeValue of n.
func nodeValue(n *dom.Node) string {
	if n.Type == dom.TypeText || n.Type == dom.TypeComment {
		return n.Text
	}
	return ""
}

func rootOf(doc *dom.Node) *dom.Node {
	for _, c := range doc.Children {
		if c.Type == dom.TypeElement {
			return c
		}
	}
	return nil
}

func (p *patch) document(doc *dom.Node, s string) error {
	var by *dom.Node
	if doc.IsXML() {
		by = dom.ParseXML(s, doc.Tag)
	} else {
		by, _ = dom.Parse(strings.NewReader(s))
	}
	if by == nil || rootOf(by) == nil || rootOf(doc) == nil {
		return nil
	}
	return p.one(p.sum(rootOf(doc), false), p.sum(rootOf(by), true))
}

// node puts what s says in the place of n. It returns what is first there then.
func (p *patch) node(n *dom.Node, s string) (*dom.Node, error) {
	in := n.Parent
	if n.Type == dom.TypeDocument || in != nil && in.Type == dom.TypeDocument {
		if in == nil {
			in = n
		}
		return nil, p.document(in, s)
	}
	if in == nil {
		return nil, nil
	}
	around := in
	if around.Type != dom.TypeElement {
		around = &dom.Node{Type: dom.TypeElement, Tag: "body", Owner: n.Document()}
	}
	var frag *dom.Node
	if n.IsXML() {
		frag = dom.ParseXML("<x xmlns=\"http://www.w3.org/1999/xhtml\">"+s+"</x>", n.Document().Tag)
		if frag != nil {
			frag = rootOf(frag)
		}
	} else {
		var err error
		if frag, err = dom.ParseFragment(around, s); err != nil {
			return nil, err
		}
	}
	if frag == nil {
		return nil, nil
	}
	at := slices.Index(in.Children, n)
	var prev *dom.Node
	if at > 0 {
		prev = in.Children[at-1]
	}
	var old, by []*summed
	for _, c := range in.Children {
		old = append(old, p.sum(c, false))
	}
	low := strings.ToLower(s)
	for _, c := range in.Children[:at] {
		by = append(by, p.sum(c, false))
	}
	for _, c := range frag.Children {
		// The parser adds an empty head or body to the other one.
		if (c.Tag == "head" || c.Tag == "body") && len(c.Children) == 0 && !strings.Contains(low, "</"+c.Tag+">") {
			continue
		}
		by = append(by, p.sum(c, true))
	}
	for _, c := range in.Children[at+1:] {
		by = append(by, p.sum(c, false))
	}
	if err := p.children(in, old, by); err != nil && n.Parent == in {
		// Then all of it is replaced, as far as that works.
		next := after(n)
		p.e.remove(n)
		for _, c := range slices.Clone(frag.Children) {
			p.e.insert(in, c, next)
		}
	}
	if prev != nil {
		return after(prev), nil
	}
	if len(in.Children) > 0 {
		return in.Children[0], nil
	}
	return nil, nil
}

func (p *patch) one(old, by *summed) error {
	if old.all == by.all {
		return nil
	}
	if nodeType(old.n) != nodeType(by.n) || old.n.NodeName() != by.n.NodeName() {
		return p.e.replace(by.n, old.n)
	}
	if nodeValue(old.n) != nodeValue(by.n) {
		if err := p.e.value(old.n, nodeValue(by.n)); err != nil {
			return err
		}
	}
	if old.n.Type != dom.TypeElement {
		return nil
	}
	if old.attrs != by.attrs {
		for _, k := range slices.Clone(old.n.AttrNames()) {
			if err := p.e.removeAttribute(old.n, k); err != nil {
				return err
			}
		}
		for _, k := range slices.Clone(by.n.AttrNames()) {
			if err := p.e.attribute(old.n, k, by.n.Attr[k]); err != nil {
				return err
			}
		}
	}
	err := p.children(old.n, old.kids, by.kids)
	delete(p.unused, by.all)
	return err
}

// diff pairs what is the same in both lists: each result has the index in the other
// list, or -1.
func diff(old, by []*summed) (ofOld, ofNew []int) {
	ofOld, ofNew = make([]int, len(old)), make([]int, len(by))
	for i := range ofOld {
		ofOld[i] = -1
	}
	for i := range ofNew {
		ofNew[i] = -1
	}
	for i := 0; i < len(old) && i < len(by) && old[i].all == by[i].all; i++ {
		ofOld[i], ofNew[i] = i, i
	}
	for i := 1; i <= len(old) && i <= len(by) && old[len(old)-i].all == by[len(by)-i].all; i++ {
		ofOld[len(old)-i], ofNew[len(by)-i] = len(by)-i, len(old)-i
	}
	where := func(l []*summed) map[digest][]int {
		m := map[digest][]int{}
		for i, s := range l {
			m[s.all] = append(m[s.all], i)
		}
		return m
	}
	inOld := where(old)
	for k, l := range where(by) {
		if o := inOld[k]; len(l) == 1 && len(o) == 1 {
			ofNew[l[0]], ofOld[o[0]] = o[0], l[0]
		}
	}
	for i := 0; i+1 < len(by); i++ {
		if ofNew[i] < 0 || ofNew[i+1] >= 0 {
			continue
		}
		if j := ofNew[i] + 1; j < len(old) && ofOld[j] < 0 && by[i+1].all == old[j].all {
			ofNew[i+1], ofOld[j] = j, i+1
		}
	}
	for i := len(by) - 1; i > 0; i-- {
		if ofNew[i] <= 0 || ofNew[i-1] >= 0 {
			continue
		}
		if j := ofNew[i] - 1; ofOld[j] < 0 && by[i-1].all == old[j].all {
			ofNew[i-1], ofOld[j] = j, i-1
		}
	}
	return ofOld, ofNew
}

func (p *patch) children(in *dom.Node, old, by []*summed) error {
	ofOld, ofNew := diff(old, by)
	is := func(n *dom.Node, tag string) bool { return n.Type == dom.TypeElement && n.NS == "" && n.Tag == tag }
	var head, body *summed
	merge := map[*summed]*summed{} // of the new to the old

	// Take away what doesn't stay.
	used := map[int]bool{}
	for i, o := range old {
		if ofOld[i] >= 0 {
			if !used[ofOld[i]] {
				used[ofOld[i]] = true
				continue
			}
			ofOld[i] = -1
		}
		// head and body can't be taken away.
		if is(o.n, "head") {
			head = o
			continue
		}
		if is(o.n, "body") {
			body = o
			continue
		}
		// One between two that stay is one that was changed.
		if p.unused[o.all] == nil && (i == 0 || ofOld[i-1] >= 0) && (i == len(old)-1 || ofOld[i+1] >= 0) {
			at := 0
			if i > 0 {
				at = ofOld[i-1] + 1
			}
			next := at + 1
			if i < len(old)-1 {
				next = ofOld[i+1]
			}
			if next-at == 1 && at < len(by) {
				merge[by[at]] = o
				continue
			}
		}
		if err := p.drop(o); err != nil {
			return err
		}
	}
	clear(used)
	for i := range by {
		if ofNew[i] < 0 {
			continue
		}
		if used[ofNew[i]] {
			ofNew[i] = -1
			continue
		}
		used[ofNew[i]] = true
		p.took(by[i])
	}
	for _, b := range by {
		if head != nil && is(b.n, "head") {
			merge[b] = head
		}
		if body != nil && is(b.n, "body") {
			merge[b] = body
		}
	}
	for _, b := range by {
		if o := merge[b]; o != nil {
			if err := p.one(o, b); err != nil {
				return err
			}
		}
	}
	child := func(i int) *dom.Node {
		if i < len(in.Children) {
			return in.Children[i]
		}
		return nil
	}
	for i, b := range by {
		if ofNew[i] >= 0 || merge[b] != nil {
			continue
		}
		if err := p.e.insert(in, b.n, child(i)); err != nil {
			return err
		}
		p.took(b)
	}
	// Those that stay go where they are now.
	for i, o := range old {
		if ofOld[i] < 0 {
			continue
		}
		at := child(ofOld[i])
		if o.n == at || is(o.n, "head") || is(o.n, "body") {
			continue
		}
		if err := p.e.insert(in, o.n, at); err != nil {
			return err
		}
	}
	return nil
}

// drop takes a node out of the tree. If the new HTML has the same elsewhere, the old one
// goes there.
func (p *patch) drop(o *summed) error {
	if err := p.e.remove(o.n); err != nil {
		return err
	}
	if b := p.unused[o.all]; b != nil && b.n.Parent != nil {
		if err := p.e.replace(o.n, b.n); err != nil {
			return err
		}
		b.n = o.n
		p.took(b)
		return nil
	}
	for _, k := range o.kids {
		if err := p.drop(k); err != nil {
			return err
		}
	}
	return nil
}

func (p *patch) took(s *summed) {
	delete(p.unused, s.all)
	for _, k := range s.kids {
		p.took(k)
	}
}
