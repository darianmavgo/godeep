package devtools

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"godeep/pkg/web/dom"
)

// Editing the tree, which can be undone, as Blink's DOMEditor and InspectorHistory do.
// The document's scripts are told as of any other change: js/prelude/49_inspect.js does it.

// do has the page of n do op to it. What it gives depends on op.
func (t *Nodes) do(n *dom.Node, op string, args ...any) (any, error) {
	p := t.Page(n)
	if p == nil {
		p = t.s.page // n is nowhere now
	}
	if p == nil {
		return nil, errNoDocument
	}
	if err := p.EnsureJS(); err != nil {
		return nil, err
	}
	for i, a := range args {
		if c, ok := a.(*dom.Node); ok {
			if args[i] = 0; c != nil {
				args[i] = p.JSDOM.ID(c)
			}
		}
	}
	v, err := p.Runtime.Call("__inspect", append([]any{op, p.JSDOM.ID(n)}, args...)...)
	if err != nil {
		return nil, err
	}
	l, _ := v.([]any)
	if len(l) != 2 {
		return nil, fmt.Errorf("%s failed", op)
	}
	if s, _ := l[1].(string); s != "" {
		return nil, errors.New(s)
	}
	return l[0], nil
}

// scriptInt is a number that a script gave.
func scriptInt(v any) int {
	f, _ := strconv.ParseFloat(fmt.Sprint(v), 64)
	return int(f)
}

// step is something that was done and can be undone. A mark is where undo stops.
type step struct {
	undo, redo func() error
	mark       bool
	key        string  // steps in a row with the same one, if it has any, are one
	text       *change // that such a step makes
}

// change is a text that took the place of another one.
type change struct {
	old, new string
	leaves   bool // the step is none if they are the same in the end
}

// history is what was done, by the client's wishes.
type history struct {
	steps []step
	at    int // the steps before it are done
}

func (h *history) did(s step) {
	if h.at > 0 && s.key != "" && h.steps[h.at-1].key == s.key {
		last := h.steps[h.at-1].text
		if last.new = s.text.new; last.leaves && last.new == last.old {
			h.at--
		}
		h.steps = h.steps[:h.at]
		return
	}
	h.steps = append(h.steps[:h.at:h.at], s)
	h.at++
}

// Do does something that can be undone.
func (h *history) do(redo, undo func() error) error {
	if err := redo(); err != nil {
		return err
	}
	h.did(step{undo: undo, redo: redo})
	return nil
}

func (h *history) undo() error {
	for h.at > 0 && h.steps[h.at-1].mark {
		h.at--
	}
	for h.at > 0 {
		s := h.steps[h.at-1]
		if !s.mark {
			if err := s.undo(); err != nil {
				*h = history{}
				return err
			}
		}
		h.at--
		if s.mark {
			break
		}
	}
	return nil
}

func (h *history) redo() error {
	for h.at < len(h.steps) && h.steps[h.at].mark {
		h.at++
	}
	for h.at < len(h.steps) {
		s := h.steps[h.at]
		if !s.mark {
			if err := s.redo(); err != nil {
				*h = history{}
				return err
			}
		}
		h.at++
		if s.mark {
			break
		}
	}
	return nil
}

// Wrote notes a text that another domain has changed at the client's wish, so that DOM.undo
// and DOM.redo have it too. put writes one text in place of the other.
func (t *Nodes) Wrote(key string, c change, put func(old, new string) error) {
	is := &c
	t.past.did(step{
		key: key, text: is,
		undo: func() error { return put(is.new, is.old) },
		redo: func() error { return put(is.old, is.new) },
	})
}

// editor changes the tree and notes that in h.
type editor struct {
	t *Nodes
	h *history
}

// The client is told of each of the first steps by itself, as Chromium does, and of what
// comes after them at once: finding out what changed takes time in a large tree.
const toldAlone = 100

func (e editor) act(n *dom.Node, op string, args ...any) error {
	var moved *dom.Node
	if op == "insert" {
		moved, _ = args[0].(*dom.Node)
	}
	_, err := e.t.do(n, op, args...)
	if e.t.steps++; e.t.steps <= toldAlone {
		if b := e.t.byID[e.t.Known(n)]; op == "replace" && err == nil && b != nil && !b.asked && b.count > 0 { // one goes, and then one comes
			b.count--
			e.t.s.Event("DOM.childNodeCountUpdated", map[string]int{"nodeId": b.id, "childNodeCount": b.count})
		}
		e.t.moved = moved
		e.t.Follow()
		e.t.moved = nil
	}
	return err
}

func after(n *dom.Node) *dom.Node {
	if n.Parent != nil {
		if i := slices.Index(n.Parent.Children, n); i >= 0 && i+1 < len(n.Parent.Children) {
			return n.Parent.Children[i+1]
		}
	}
	return nil
}

func (e editor) insert(in, n, before *dom.Node) error {
	was, next := n.Parent, after(n)
	return e.h.do(func() error { return e.act(in, "insert", n, before) }, func() error {
		if err := e.act(in, "remove", n); err != nil || was == nil {
			return err
		}
		return e.act(was, "insert", n, next)
	})
}

func (e editor) remove(n *dom.Node) error {
	in, next := n.Parent, after(n)
	return e.h.do(func() error { return e.act(in, "remove", n) }, func() error { return e.act(in, "insert", n, next) })
}

func (e editor) replace(by, old *dom.Node) error {
	in := old.Parent
	if in == nil {
		return errors.New("The node to be replaced is in no other")
	}
	return e.h.do(func() error {
		if by.Parent != nil { // the client is told of that first
			if err := e.act(by.Parent, "remove", by); err != nil {
				return err
			}
		}
		return e.act(in, "replace", by, old)
	}, func() error { return e.act(in, "replace", old, by) })
}

func (e editor) attribute(n *dom.Node, k, v string) error {
	was, had := n.Marked(k)
	return e.h.do(func() error { return e.act(n, "setAttribute", k, v) }, func() error {
		if had {
			return e.act(n, "setAttribute", k, was)
		}
		return e.act(n, "removeAttribute", k)
	})
}

func (e editor) removeAttribute(n *dom.Node, k string) error {
	was, had := n.Marked(k)
	return e.h.do(func() error { return e.act(n, "removeAttribute", k) }, func() error {
		if !had {
			return nil
		}
		return e.act(n, "setAttribute", k, was)
	})
}

func (e editor) value(n *dom.Node, v string) error {
	was := n.Text
	return e.h.do(func() error { return e.act(n, "setValue", v) }, func() error { return e.act(n, "setValue", was) })
}

// editable is a node that the client may change.
func (d *tree) editable(id int) (*dom.Node, error) {
	n := d.t.Node(id)
	switch of, _ := PseudoOf(n); {
	case n == nil:
		return nil, errNoNode
	case n.ShadowHost != nil:
		return nil, errors.New("Cannot edit shadow roots")
	case inUA(n) != nil:
		return nil, errors.New("Cannot edit nodes from user-agent shadow trees")
	case of != nil:
		return nil, errors.New("Cannot edit pseudo elements")
	}
	return n, nil
}

func (d *tree) editableElement(id int) (*dom.Node, error) {
	n, err := d.t.Element(id)
	if err != nil {
		return nil, err
	}
	if inUA(n) != nil {
		return nil, errors.New("Cannot edit elements from user-agent shadow trees")
	}
	return d.editable(id)
}

func (d *tree) editor() editor { return editor{d.t, &d.t.past} }

// edits makes a command of fn, which changes the tree: the client is told of that first.
func (d *tree) edits(fn func(in edit) (any, error)) Command {
	return func(c *Call) (any, error) {
		var in edit
		if err := c.Bind(&in); err != nil {
			return nil, err
		}
		d.t.steps, d.t.editing = 0, true
		defer func() {
			d.t.editing = false
			d.t.changed() // for what was left out
		}()
		out, err := fn(in)
		d.t.Follow()
		if id, ok := out.(pushed); ok && err == nil {
			out = map[string]int{"nodeId": d.t.Push(id.n)}
		}
		return out, err
	}
}

// pushed is the result of a command: the nodeId of n.
type pushed struct{ n *dom.Node }

// edit is the parameters of the commands that edit.
type edit struct {
	ID     int     `json:"nodeId"`
	Name   *string `json:"name"`
	Value  string  `json:"value"`
	Text   string  `json:"text"`
	HTML   string  `json:"outerHTML"`
	Target int     `json:"targetNodeId"`
	Before int     `json:"insertBeforeNodeId"`
}

func (in edit) name() string {
	if in.Name == nil {
		return ""
	}
	return *in.Name
}

func (d *tree) setAttribute(in edit) (any, error) {
	n, err := d.editableElement(in.ID)
	if err != nil {
		return nil, err
	}
	return nil, d.editor().attribute(n, in.name(), in.Value)
}

func (d *tree) removeAttribute(in edit) (any, error) {
	n, err := d.editableElement(in.ID)
	if err != nil {
		return nil, err
	}
	return nil, d.editor().removeAttribute(n, in.name())
}

// setAttributes reads text as attributes in a tag, in place of the one with in.Name if
// that is given.
func (d *tree) setAttributes(in edit) (any, error) {
	n, err := d.editableElement(in.ID)
	if err != nil {
		return nil, err
	}
	tag := "span"
	if n.NS == "svg" || n.NS == "math" {
		tag = n.NS
	}
	var from *dom.Node
	around := &dom.Node{Type: dom.TypeElement, Tag: "body", Owner: n.Owner}
	if frag, err := dom.ParseFragment(around, "<"+tag+" "+in.Text+"></"+tag+">"); err == nil && len(frag.Children) > 0 && frag.Children[0].Type == dom.TypeElement {
		from = frag.Children[0]
	}
	if from == nil {
		return nil, errors.New("Could not parse value as attributes")
	}
	low := func(s string) string {
		if n.NS == "" && !n.IsXML() {
			return strings.ToLower(s)
		}
		return s
	}
	e, name := d.editor(), low(in.name())
	if len(from.Attr) == 0 && in.Name != nil {
		return nil, e.removeAttribute(n, name)
	}
	found := false
	for _, k := range from.AttrNames() {
		found = found || in.Name != nil && low(k) == name
		if err := e.attribute(n, low(k), from.Attr[k]); err != nil {
			return nil, err
		}
	}
	if !found && strings.TrimSpace(name) != "" {
		return nil, e.removeAttribute(n, name)
	}
	return nil, nil
}

func (d *tree) removeNode(in edit) (any, error) {
	n, err := d.editable(in.ID)
	if err != nil {
		return nil, err
	}
	if n.Parent == nil {
		return nil, errors.New("Cannot remove detached node")
	}
	return nil, d.editor().remove(n)
}

func (d *tree) setValue(in edit) (any, error) {
	n, err := d.editable(in.ID)
	if err != nil {
		return nil, err
	}
	if t := nodeType(n); t != 3 && t != 7 {
		return nil, errors.New("Can only set value of text nodes or processing instructions")
	}
	return nil, d.editor().value(n, in.Value)
}

func (d *tree) setName(in edit) (any, error) {
	n := d.t.Node(in.ID)
	if n == nil {
		return nil, errNoNode
	}
	if t := nodeType(n); t != 1 && t != 7 {
		return nil, errors.New("Not an element")
	}
	id, err := d.t.do(n, "create", in.name())
	if err != nil {
		return nil, err
	}
	p := d.t.Page(n)
	by := p.JSDOM.Node(scriptInt(id))
	if by == nil {
		return nil, errors.New("Not an element")
	}
	e := d.editor()
	for len(n.Children) > 0 {
		if err := e.insert(by, n.Children[0], nil); err != nil {
			return nil, err
		}
	}
	if n.Parent == nil {
		return pushed{by}, nil
	}
	if err := e.insert(n.Parent, by, after(n)); err != nil {
		return nil, err
	}
	if err := e.remove(n); err != nil {
		return nil, err
	}
	d.pushes(in.ID, by)
	return pushed{by}, nil
}

// pushes has the client know by, and what is in it if the client has asked for that of the
// node that it still knows as id.
func (d *tree) pushes(id int, by *dom.Node) {
	d.t.Follow()
	b := d.t.byID[id]
	if to := d.t.Push(by); to != 0 && b != nil && b.asked {
		d.t.children(d.t.byID[to], 1, false)
	}
}

func (d *tree) setHTML(in edit) (any, error) {
	if in.ID == 0 {
		if !d.t.on {
			return nil, errOff
		}
		if d.s.page == nil {
			return nil, errNoDocument
		}
		return nil, newPatch(d.editor()).document(d.s.page.Doc, in.HTML)
	}
	n, err := d.editable(in.ID)
	if err != nil {
		return nil, err
	}
	// It is one step, though it may be many.
	own := &history{}
	by, err := newPatch(editor{d.t, own}).node(n, in.HTML)
	if err != nil {
		return nil, err
	}
	d.t.past.did(step{undo: own.undo, redo: own.redo})
	if by != nil {
		d.pushes(in.ID, by)
	}
	return nil, nil
}

// target is where copyTo and moveTo put something.
func (d *tree) target(in edit) (n, to, before *dom.Node, err error) {
	if n, err = d.editable(in.ID); err != nil {
		return
	}
	to, err = d.editableElement(in.Target)
	return
}

func (d *tree) before(in edit, to *dom.Node) (*dom.Node, error) {
	if in.Before == 0 {
		return nil, nil
	}
	n, err := d.editable(in.Before)
	if err == nil && n.Parent != to {
		err = errors.New("Anchor node must be child of the target element")
	}
	return n, err
}

func (d *tree) copyTo(in edit) (any, error) {
	n, to, _, err := d.target(in)
	if err != nil {
		return nil, err
	}
	before, err := d.before(in, to)
	if err != nil {
		return nil, err
	}
	c := n.Clone(true)
	if err := d.editor().insert(to, c, before); err != nil {
		return nil, err
	}
	return pushed{c}, nil
}

func (d *tree) moveTo(in edit) (any, error) {
	n, to, _, err := d.target(in)
	if err != nil {
		return nil, err
	}
	if n.Contains(to) {
		return nil, errors.New("Unable to move node into self or descendant")
	}
	before, err := d.before(in, to)
	if err != nil {
		return nil, err
	}
	if before == n {
		before = after(n)
	}
	if err := d.editor().insert(to, n, before); err != nil {
		return nil, err
	}
	return pushed{n}, nil
}

var errNotOn = errors.New("DOM agent is not enabled")

func (d *tree) undo(edit) (any, error) {
	if !d.t.on {
		return nil, errNotOn
	}
	return nil, d.t.past.undo()
}

func (d *tree) redo(edit) (any, error) {
	if !d.t.on {
		return nil, errNotOn
	}
	return nil, d.t.past.redo()
}

func (d *tree) mark(*Call) (any, error) {
	if !d.t.on {
		return nil, errNotOn
	}
	d.t.past.did(step{mark: true})
	return nil, nil
}
