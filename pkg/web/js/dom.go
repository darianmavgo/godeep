package js

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"weak"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/forms"
	"godeep/pkg/web/html"
	"godeep/pkg/web/v8/value"
	"godeep/pkg/web/xpath"
)

// Host is what the document binding needs from the page around it.
type Host interface {
	// Rect is the border box of n in CSS pixels relative to the viewport,
	// after bringing style and layout up to date. ok is false when n has
	// no box (display:none, not in the document).
	Rect(n *dom.Node) (x, y, w, h float64, ok bool)
	// ElementAt is the element that is shown at a point of the viewport, nil
	// if the point is outside it.
	ElementAt(x, y float64) *dom.Node
	// TextRects is where the UTF-16 units from to to of the text node n are,
	// as x, y, w and h of each line, relative to the viewport.
	TextRects(n *dom.Node, from, to int) []float64
	// ComputedStyle returns a computed property value of n.
	ComputedStyle(n *dom.Node, prop string) string
	// ComputedValue is the value before layout, as computedStyleMap() has it.
	ComputedValue(n *dom.Node, prop string) string
	// ComputedPart is that of its pseudo-element ::before or ::after.
	ComputedPart(n *dom.Node, pseudo, prop string) string
	// Viewport is the layout viewport size in CSS pixels and the scroll offset.
	Viewport() (w, h, scrollX, scrollY float64)
	// ScrollTo scrolls the viewport.
	ScrollTo(x, y float64)
	// Changed is told when the document changed, so style and layout are stale.
	Changed()
}

// givenAttrs is a host whose policies may be against attributes.
type givenAttrs interface {
	// AttrGiven is told of what a script sets the attribute k, style, that of an
	// event or a frame's allow, of n to, just before it is; own if through element.style. It reports
	// whether that matters even if the text is the same.
	AttrGiven(n *dom.Node, k, v string, own bool) bool
	// AttrsParsed is told that a script had text parsed into k.
	AttrsParsed(k *dom.Node)
	// StylesCopied is told that c is a copy of n.
	StylesCopied(n, c *dom.Node)
	InlineStyle(n *dom.Node) string
}

func (d *DOM) inlineStyle(n *dom.Node) string {
	if g, ok := d.host.(givenAttrs); ok {
		return g.InlineStyle(n)
	}
	return n.Get("style")
}

// DOM binds a document to a runtime. Nodes cross into JavaScript as integer
// ids, and a node has one wrapper object; see nodeTable.
type DOM struct {
	place      int    // where the sibling found last is in its parent
	framesTold func() // host.FramesTold, or nil
	r          *Runtime
	host       Host
	doc        *dom.Node
	bridges    []*Bridge      // to the frames that scripts use the documents of
	molds      map[kind]*mold // of the wrappers
	odd        bool           // see newKey in the prelude
	above      *Bridge        // to the page around this one, likewise
	nodes      nodeTable
	selCache   map[string][]css.Selector
	xpaths     map[string]*xpath.Expr
	writers    map[*dom.Node]*dom.Stream         // of the documents that scripts write
	prefixes   map[weak.Pointer[dom.Node]]string // of elements of HTML, SVG and MathML that have one

	idxValid bool
	idxSize  int // elements in the last index
	walked   int // elements visited without it since the last change
	byID     map[string][]*dom.Node
	byClass  map[string][]*dom.Node // in quirks mode by the names in small letters, like quirkID
	quirkID  map[string][]*dom.Node // nil in other modes
	byTag    map[string][]*dom.Node

	// names has every id and name attribute that was ever in the document or
	// may get there, so that a look at a window property that does not exist
	// costs little.
	names map[string]struct{}
	// Those that can be properties of the document too. Scripts are told of them;
	// before the prelude asks, they wait in newNames.
	docNames map[string]struct{}
	newNames []string
	tells    bool

	shadows bool // there are or were shadow roots
	filled  shownState

	slots dom.SlotChanges // since a script was last told

	// Before is told of what a script is about to do to n: "insert" something into it, "remove"
	// it or change an "attr" of it; and of "data", its text, when that has changed. It is
	// for breakpoints, and nil without one.
	Before func(what string, n *dom.Node)
	// Moves is whether moveBefore is at work.
	Moves bool
	// Made is told of each node that a script has made, nil without one who asks.
	Made func(*dom.Node)
}

// learn adds the ids and names of the elements below n to d.names.
func (d *DOM) learn(n *dom.Node) {
	d.scan(n)
	d.tellNames()
}

// nameDoc takes note of the names by which e is a property of the document.
func (d *DOM) nameDoc(e *dom.Node) {
	id := ""
	switch e.Tag {
	case "form", "img", "iframe", "embed":
	case "object":
		id = e.Get("id")
	default:
		return
	}
	name := e.Get("name")
	if e.Tag == "img" && name != "" {
		id = e.Get("id")
	}
	for _, s := range [...]string{name, id} {
		if _, ok := d.docNames[s]; s != "" && !ok {
			d.docNames[s] = struct{}{}
			d.newNames = append(d.newNames, s)
		}
	}
}

func (d *DOM) tellNames() {
	if !d.tells || len(d.newNames) == 0 {
		return
	}
	l := make([]any, len(d.newNames))
	for i, s := range d.newNames {
		l[i] = s
	}
	d.newNames = nil
	_, _ = d.r.Call("__docNames", l)
}

func (d *DOM) scan(n *dom.Node) {
	walkElements(n, func(e *dom.Node) bool {
		for _, k := range [...]string{"id", "name"} {
			if s := e.Get(k); s != "" {
				d.names[s] = struct{}{}
			}
		}
		d.nameDoc(e)
		if isHTML(e, "selectedcontent") {
			d.firstShown()
		}
		if e.Content != nil {
			d.scan(e.Content)
		}
		return true
	})
}

// registerNamed defines __namedProps(o, find), which gives o the elements of
// the document as properties. find returns the value for a name in use.
func (d *DOM) registerNamed() {
	iso := d.r.v8iso
	if iso == nil {
		return
	}
	iso.RegisterHostFunc("__namedProps", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) < 2 || a[0].Kind() != value.KindObject || !a[1].IsCallable() {
			return value.Undefined(), nil
		}
		o, find := a[0].Obj(), a[1]
		o.Exotic = true
		o.Moved()
		o.Data = &value.Named{Get: func(ctx context.Context, name string) (value.Value, bool, error) {
			if _, ok := d.names[name]; !ok && (name == "" || name[0] < '0' || name[0] > '9') { // a number is a frame
				return value.Undefined(), false, nil
			}
			v, err := iso.CallReader(ctx, find, value.Undefined(), []value.Value{value.FromString(name)})
			return v, err == nil && v.Kind() != value.KindUndefined, err
		}}
		return value.Undefined(), nil
	})
}

// registerLegacy defines __legacy(iface, count, at, set, find), which makes
// what __own(o, that) gives an object of the interface: its elements as
// properties, by number and, with find, by name. Host scripts don't see them.
func (d *DOM) registerLegacy() {
	iso := d.r.v8iso
	if iso == nil {
		return
	}
	iso.RegisterHostFunc("__legacy", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) < 5 {
			return value.Undefined(), nil
		}
		count, at, set, find := a[1], a[2], a[3], a[4]
		l := &value.Legacy{Iface: a[0].Str(), Off: iso.FromHost}
		l.Len = func(ctx context.Context, o *value.Object) (int, error) {
			v, err := iso.CallReader(ctx, count, value.Undefined(), []value.Value{o.Self()})
			return int(v.ToNumber()), err
		}
		l.At = func(ctx context.Context, o *value.Object, i int) (value.Value, error) {
			return iso.CallReader(ctx, at, value.Undefined(), []value.Value{o.Self(), value.Smi(int32(i))})
		}
		if set.IsCallable() {
			l.Set = func(ctx context.Context, o *value.Object, i int, v value.Value) error {
				_, err := iso.Call(ctx, set, value.Undefined(), []value.Value{o.Self(), value.NumberValue(float64(i)), v})
				return err
			}
		}
		if find.IsCallable() {
			l.Get = func(ctx context.Context, o *value.Object, name string) (value.Value, bool, error) {
				if _, ok := d.names[name]; !ok {
					return value.Undefined(), false, nil
				}
				v, err := iso.CallReader(ctx, find, value.Undefined(), []value.Value{o.Self(), value.FromString(name)})
				return v, err == nil && v.IsObject(), err
			}
		}
		return value.FromObject(&value.Object{Tree: iso.Shapes(), Shape: iso.Shapes().Root, Data: l}), nil
	})
	iso.RegisterHostFunc("__own", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) > 1 && a[0].Kind() == value.KindObject && a[1].Kind() == value.KindObject {
			o := a[0].Obj()
			o.Define(value.LegacyKey, a[1], 0)
			o.Exotic = true
			o.Moved()
		}
		return value.Undefined(), nil
	})
}

// BindDOM exposes doc to scripts as the global document.
func BindDOM(r *Runtime, doc *dom.Node, host Host) *DOM {
	d := &DOM{r: r, host: host, doc: doc, selCache: map[string][]css.Selector{}, names: map[string]struct{}{}, docNames: map[string]struct{}{}}
	r.dom = d
	if h, ok := host.(interface{ FramesTold() }); ok {
		d.framesTold = h.FramesTold
	}
	d.learn(doc)
	doc.Walk(func(n *dom.Node) { d.shadows = d.shadows || n.ShadowRoot != nil })
	d.startShown()
	r.Register("__dom", d.call)
	d.registerFast()
	d.registerNamed()
	d.registerLegacy()
	d.registerWrappers()
	return d
}

func (d *DOM) invalidateIdx() {
	d.idxValid = false
	d.walked = 0
	if d.framesTold != nil {
		d.framesTold()
	}
	if len(d.bridges) > 0 { // a frame may be out of the page now
		if h, ok := d.host.(interface{ FramesMoved() }); ok {
			h.FramesMoved()
		}
	}
}

// useIdx reports whether a search below n should use the index. A change
// makes it stale and it covers the whole document, so it is only made again
// once walks since the change have visited as many elements as it holds.
func (d *DOM) useIdx(n *dom.Node) bool {
	if !d.inDoc(n) || !d.idxValid && d.walked < d.idxSize {
		return false
	}
	d.ensureIdx()
	return true
}

// walk is walkElements, counted for useIdx.
func (d *DOM) walk(n *dom.Node, fn func(*dom.Node) bool) {
	walkElements(n, func(e *dom.Node) bool {
		d.walked++
		return fn(e)
	})
}

func (d *DOM) ensureIdx() {
	if d.idxValid {
		return
	}
	d.idxSize = 0
	if d.byID == nil {
		d.byID = map[string][]*dom.Node{}
		d.byClass = map[string][]*dom.Node{}
		d.byTag = map[string][]*dom.Node{}
	} else {
		clear(d.byID)
		clear(d.byClass)
		clear(d.byTag)
	}
	d.quirkID = nil
	quirks := d.doc.Quirks()
	if quirks {
		d.quirkID = map[string][]*dom.Node{}
	}
	walkElements(d.doc, func(e *dom.Node) bool {
		d.idxSize++
		if e.Tag != "" {
			tag := e.Tag
			if e.NS != "" { // a selector has it without capitals or prefix
				tag = strings.ToLower(tag)
				if l := dom.Local(tag); l != tag {
					d.byTag[l] = append(d.byTag[l], e)
				}
			}
			d.byTag[tag] = append(d.byTag[tag], e)
		}
		if id := e.Get("id"); id != "" {
			d.byID[id] = append(d.byID[id], e)
			if quirks {
				id = dom.SmallName(id)
				d.quirkID[id] = append(d.quirkID[id], e)
			}
		}
		if cls := e.ClassNames(); cls != "" {
			i := 0
			for i < len(cls) {
				for i < len(cls) && (cls[i] == ' ' || cls[i] == '\t' || cls[i] == '\n' || cls[i] == '\r' || cls[i] == '\f') {
					i++
				}
				start := i
				for i < len(cls) && !(cls[i] == ' ' || cls[i] == '\t' || cls[i] == '\n' || cls[i] == '\r' || cls[i] == '\f') {
					i++
				}
				if i > start {
					w := cls[start:i]
					d.byClass[w] = append(d.byClass[w], e)
				}
			}
		}
		return true
	})
	d.idxValid = true
}

func (d *DOM) inDoc(n *dom.Node) bool {
	if n == d.doc {
		return true
	}
	for p := n; p != nil; p = p.Parent {
		if p == d.doc {
			return true
		}
	}
	return false
}

func isDescendant(e, root *dom.Node) bool {
	for p := e.Parent; p != nil; p = p.Parent {
		if p == root {
			return true
		}
	}
	return false
}

func (d *DOM) selectorCandidates(sel css.Selector) ([]*dom.Node, bool) {
	if len(sel.Parts) == 0 {
		return nil, false
	}
	last := sel.Parts[len(sel.Parts)-1]
	if last.ID != "" {
		if d.quirkID != nil {
			return d.quirkID[dom.SmallName(last.ID)], true
		}
		return d.byID[last.ID], true
	}
	if len(last.Classes) > 0 {
		best := d.byClass[d.doc.FoldName(last.Classes[0])]
		for _, cl := range last.Classes[1:] {
			if cand := d.byClass[d.doc.FoldName(cl)]; len(cand) < len(best) {
				best = cand
			}
		}
		return best, true
	}
	if last.Tag != "" && last.Tag != "*" {
		return d.byTag[last.Tag], true
	}
	return nil, false
}

// ID returns the script id of n (0 for nil), assigning one if needed.
func (d *DOM) ID(n *dom.Node) int {
	if n == nil {
		return 0
	}
	return d.ref(n).id
}

// Node returns the node with script id id, or nil if there is none any more.
func (d *DOM) Node(id int) *dom.Node { return d.nodes.get(id) }

func (d *DOM) idList(ns []*dom.Node) []any {
	out := make([]any, len(ns))
	for i, n := range ns {
		out[i] = d.ID(n)
	}
	return out
}

// domError carries a DOMException name to the prelude, which rethrows it.
func domError(name, msg string) error { return fmt.Errorf("DOMException:%s:%s", name, msg) }

func asDOMError(err error) error {
	var de *dom.Error
	if errors.As(err, &de) {
		return domError(de.Name, de.Message)
	}
	return err
}

var nodeTypes = map[dom.Type]int{
	dom.TypeElement: 1, dom.TypeText: 3, dom.TypeComment: 8, dom.TypeDocument: 9, dom.TypeDoctype: 10, dom.TypeFragment: 11,
}

// watcher is the first node from up on whose observers want to hear of a
// change of the given kind to n.
func (d *DOM) watcher(n, up *dom.Node, kind uint8) *dom.Node {
	for ; up != nil; up = up.Parent {
		r, _ := up.Script.(*nodeRef)
		for r != nil && r.d != d {
			r = r.other
		}
		if r != nil && (r.below&kind != 0 || up == n && r.own&kind != 0) {
			return up
		}
	}
	return nil
}

func (d *DOM) call(a []any) (res any, err error) {
	defer func() {
		if p := recover(); p != nil {
			res, err = nil, fmt.Errorf("__dom %v: %v", a[0], p)
		}
	}()
	if len(a) == 0 {
		return nil, errors.New("__dom: no op")
	}
	op := toStr(a[0])
	arg := func(i int) any {
		if i+1 < len(a) {
			return a[i+1]
		}
		return nil
	}
	node := func(i int) *dom.Node { return d.Node(toInt(arg(i))) }
	n := node(0)
	if d.Before != nil && n != nil {
		defer d.before(op, n, node(1), a)()
	}
	if d.Made != nil {
		defer func() { d.made(op, n, res) }()
	}
	switch op {
	case "doc":
		return d.ID(d.doc), nil
	case "docNames": // what has come so far, and __docNames from now on
		out := make([]any, len(d.newNames))
		for i, s := range d.newNames {
			out[i] = s
		}
		d.newNames, d.tells = nil, true
		return out, nil
	case "info": // [nodeType, nodeName-ish tag, namespace]
		if n == nil {
			return nil, errors.New("no such node")
		}
		return []any{nodeType(n), n.Tag, n.NS}, nil
	case "doctype": // [name, public name, system name]
		return []any{n.Tag, n.Attr["public"], n.Attr["system"]}, nil
	case "newDoctype":
		return d.ID(dom.NewDoctype(d.owner(node(0)), toStr(arg(1)), toStr(arg(2)), toStr(arg(3)))), nil
	case "quirks":
		return n.Quirks(), nil
	case "mayInsert": // what insert would say
		if err := n.CheckInsert(node(1), node(2)); err != nil {
			return nil, asDOMError(err)
		}
		return nil, nil
	case "parent":
		return d.ID(n.Parent), nil
	case "children":
		return d.idList(n.Children), nil
	case "count":
		return len(n.Children), nil
	case "child":
		i := toInt(arg(1))
		if i < 0 || i >= len(n.Children) {
			return 0, nil
		}
		return d.ID(n.Children[i]), nil
	case "first":
		if len(n.Children) == 0 {
			return 0, nil
		}
		return d.ID(n.Children[0]), nil
	case "last":
		if len(n.Children) == 0 {
			return 0, nil
		}
		return d.ID(n.Children[len(n.Children)-1]), nil
	case "next":
		return d.ID(n.Sibling(1)), nil
	case "prev":
		return d.ID(n.Sibling(-1)), nil
	case "elements": // element children
		var out []*dom.Node
		for _, c := range n.Children {
			if c.Type == dom.TypeElement {
				out = append(out, c)
			}
		}
		return d.idList(out), nil
	case "text":
		return n.TextContent(), nil
	case "setText":
		d.setText(n, toStr(arg(1)))
		return nil, nil
	case "data":
		return n.Text, nil
	case "setData":
		if s := toStr(arg(1)); s != n.Text {
			n.Text = s
			if n.Type != dom.TypeComment {
				d.textChanged(n.Up())
			}
		}
		return nil, nil
	case "getAttr":
		if v, ok := n.Marked(attrKey(n, toStr(arg(1)))); ok {
			return v, nil
		}
		return nil, nil
	case "live": // what a form control holds
		if k := toStr(arg(1)); n.HasAttr(k) {
			return n.Get(k), nil
		}
		return nil, nil
	case "setLive": // name, value or null
		k, on := toStr(arg(1)), arg(2) != nil
		v := ""
		if on {
			v = toStr(arg(2))
		}
		n.SetLive(k, v, on)
		if k == "value" {
			n.State &^= dom.Typed
		}
		d.attrChanged(n, k)
		return nil, nil
	case "setChecked":
		n.SetChecked(arg(1) == true)
		d.attrChanged(n, "checked")
		return nil, nil
	case "onInGroup": // the radio button that n turns off
		return d.ID(n.OnInGroup()), nil
	case "form":
		return d.ID(n.Form()), nil
	case "selectOf": // an option
		return d.ID(dom.SelectOf(n)), nil
	case "labels":
		return d.idList(n.Labels()), nil
	case "listed": // the fields in a fieldset
		var l []*dom.Node
		d.walk(n, func(c *dom.Node) bool {
			if c.Listed() {
				l = append(l, c)
			}
			return true
		})
		return d.idList(l), nil
	case "controls": // of a form
		return d.idList(n.Controls()), nil
	case "called", "calledIn", "calledPictures": // the fields of a form with a name or id, or else the pictures
		name := toStr(arg(1))
		l := n.Controls()
		not := func(c *dom.Node) bool { return name == "" || c.Get("id") != name && c.Get("name") != name }
		l = slices.DeleteFunc(l, not)
		if op == "calledPictures" {
			l = nil
		}
		if len(l) == 0 && op != "calledIn" {
			n.Root().Walk(func(c *dom.Node) {
				if c.Type == dom.TypeElement && c.NS == "" && c.Tag == "img" && !not(c) && c.Form() == n {
					l = append(l, c)
				}
			})
		}
		return d.idList(l), nil
	case "optionText":
		return dom.OptionText(n), nil
	case "options":
		return d.idList(n.Options()), nil
	case "chosen":
		return d.idList(slices.DeleteFunc(n.Options(), func(o *dom.Node) bool { return !o.HasAttr("selected") })), nil
	case "choose": // the option arg(1) of a select, or none
		n.Choose(node(1))
		d.attrChanged(n, "selected")
		return nil, nil
	case "startSelected":
		n.Start(arg(1) == true)
		return nil, nil
	case "mixed":
		return n.State&dom.Mixed != 0, nil
	case "setSelected":
		n.SetSelected(arg(1) == true)
		d.attrChanged(n, "selected")
		return nil, nil
	case "areaText":
		return n.AreaText(), nil
	case "markedText":
		return n.MarkedText(), nil
	case "setTop":
		order := toInt(arg(1))
		kind := toInt(arg(2))
		n.Top = int32(order)
		n.Opener = node(3)
		n.State &^= dom.Modal | dom.Popped | dom.Full
		switch kind {
		case 1:
			n.State |= dom.Modal
		case 2:
			n.State |= dom.Popped
		case 3:
			n.State |= dom.Full
		}
		n.MarkStyle(dom.StyleAttr)
		d.attrChanged(n, "open")
		return nil, nil
	case "editMove": // from the place arg(2) in the node arg(1), which is edited in n
		if host, ok := d.host.(interface {
			EditMove(root, n *dom.Node, off int, how string) (*dom.Node, int)
		}); ok {
			to, off := host.EditMove(n, d.Node(toInt(arg(1))), toInt(arg(2)), toStr(arg(3)))
			return []any{d.ID(to), off}, nil
		}
		return []any{toInt(arg(1)), toInt(arg(2))}, nil
	case "textPoint": // the place in the text at a point of the window
		if host, ok := d.host.(interface {
			TextPoint(x, y float64) (*dom.Node, int)
		}); ok {
			at, off := host.TextPoint(toFloat(arg(1)), toFloat(arg(2)))
			return []any{d.ID(at), off}, nil
		}
		return []any{0, 0}, nil
	case "fieldCommand":
		host, ok := d.host.(interface {
			FieldCommand(n *dom.Node, kind, text string) bool
		})
		return ok && host.FieldCommand(n, toStr(arg(1)), toStr(arg(2))), nil
	case "editContext": // the element has one, or not
		if n != nil {
			n.EditContext = arg(1) == true
		}
		return nil, nil
	case "designMode":
		if arg(1) == true {
			n.SetAttr("designmode", "on")
		} else {
			n.RemoveAttr("designmode")
		}
		return nil, nil
	case "select": // from the place arg(1) in n to arg(3) in the node arg(2), or nothing
		if host, ok := d.host.(interface {
			SetSelected(*dom.Node, int, *dom.Node, int) bool
		}); ok {
			if to := d.Node(toInt(arg(2))); to != nil {
				host.SetSelected(n, toInt(arg(1)), to, toInt(arg(3)))
			} else {
				host.SetSelected(nil, 0, nil, 0)
			}
		}
		return nil, nil
	case "lights": // the highlights are others than when they were last asked for
		if host, ok := d.host.(interface{ LightsChanged() }); ok {
			host.LightsChanged()
		}
		return nil, nil
	case "fieldValue": // of an input, without what doesn't fit its type
		return forms.Value(n), nil
	case "inputType":
		return forms.Type(n), nil
	case "fieldNumber": // as a number, or null
		if v, ok := forms.AsNumber(n); ok {
			return v, nil
		}
		return nil, nil
	case "fieldDate": // in milliseconds since 1970, or null
		if v, ok := forms.AsDate(n); ok {
			return v, nil
		}
		return nil, nil
	case "numberText": // the value for a number, or with true for a date
		v := toFloat(arg(1))
		return forms.NumberText(n, v, arg(2) == true), nil
	case "step": // the value that many steps on, null for none, or false if the field has no steps
		if forms.RangeOf(n).Any {
			return false, nil
		}
		by := toFloat(arg(1))
		if v, same := forms.Moved(n, by); !same {
			return v, nil
		}
		return nil, nil
	case "fieldSelection", "setFieldSelection": // [from, to, backward] of the text of a field
		host, ok := d.host.(interface {
			FieldSelection(*dom.Node) (from, to int, back bool)
			SetFieldSelection(n *dom.Node, from, to int, back bool)
		})
		if !ok {
			return []any{0, 0, false}, nil
		}
		if op == "setFieldSelection" {
			back, _ := arg(3).(bool)
			host.SetFieldSelection(n, toInt(arg(1)), toInt(arg(2)), back)
			return nil, nil
		}
		from, to, back := host.FieldSelection(n)
		return []any{from, to, back}, nil
	case "selectedText", "innerText":
		if host, ok := d.host.(interface {
			OwnSelectedText() string
			InnerText(*dom.Node) string
		}); ok {
			if op == "innerText" {
				return host.InnerText(n), nil
			}
			return host.OwnSelectedText(), nil
		}
		return n.TextContent(), nil
	case "setChosen": // what a file field says that it holds
		n.Chosen, _ = arg(1).(string)
		n.MarkStyle(dom.StyleAttr)
		return nil, nil
	case "setMixed":
		to := n.State &^ dom.Mixed
		if on, _ := arg(1).(bool); on {
			to |= dom.Mixed
		}
		if to != n.State {
			n.State = to
			n.MarkStyle(dom.StyleAttr)
			d.attrChanged(n, "checked")
		}
		return nil, nil
	case "inlineStyle": // the attribute style as far as it counts
		return d.inlineStyle(n), nil
	case "hasAttr":
		_, ok := n.Marked(attrKey(n, toStr(arg(1))))
		return ok, nil
	case "setAttr":
		d.setAttr(n, attrKey(n, toStr(arg(1))), toStr(arg(2)), arg(3) == true)
		return nil, nil
	case "removeAttr":
		d.dropAttr(n, attrKey(n, toStr(arg(1))))
		return nil, nil
	case "classOp": // id, op("add"|"remove"|"toggle"|"contains"), token
		if n == nil || n.Type != dom.TypeElement {
			return false, nil
		}
		cop := toStr(arg(1))
		tok := toStr(arg(2))
		yes, _ := d.classOp(n, cop, tok)
		return yes, nil

	case "attrs": // [name, value, name, value, ...]
		var out []any
		for _, k := range n.MarkedNames() {
			v, _ := n.Marked(k)
			out = append(out, k, v)
		}
		return out, nil
	case "create":
		el := dom.NewElement(d.owner(node(1)), asciiLower(toStr(arg(0))))
		if el.Tag == "selectedcontent" {
			d.firstShown()
		}
		return d.ID(el), nil
	case "createNS":
		el := dom.NewElement(d.owner(node(2)), toStr(arg(1)))
		el.NS = dom.ShortNS(toStr(arg(0)))
		if isHTML(el, "selectedcontent") {
			d.firstShown()
		}
		return d.ID(el), nil
	case "shows":
		d.filled.asked = true
		return d.filled.any, nil
	case "moves":
		d.Moves = arg(0) == true
		return nil, nil
	case "choices": // whether an attribute has changed, whether moveBefore is at work
		now, later := d.choices(arg(0) == true, arg(1) == true)
		return []any{d.idList(now), d.idList(later)}, nil
	case "choicesParsed":
		return d.idList(d.parsedShown(n)), nil
	case "choicePending":
		s := d.showingOf(n, false)
		return s != nil && s.pending, nil
	case "showing": // the selectedcontents of a select, which are filled now
		s := d.showingOf(n, false)
		if s == nil {
			return nil, nil
		}
		s.pending = false
		if s.look(n); s.many {
			return nil, nil
		}
		return d.idList(shownIn(n)), nil
	case "choiceCopy":
		return d.idList(d.choiceCopy(n)), nil
	case "newElement", "newText", "newComment", "newFragment": // fast makes these, if it can
		return 0, nil
	case "createText":
		return d.ID(&dom.Node{Type: dom.TypeText, Tag: toStr(arg(2)), Text: toStr(arg(0)), Owner: d.owner(node(1))}), nil
	case "createComment":
		return d.ID(&dom.Node{Type: dom.TypeComment, Text: toStr(arg(0)), Owner: d.owner(node(1))}), nil
	case "createPI": // with a target
		return d.ID(&dom.Node{Type: dom.TypeComment, Tag: toStr(arg(2)), Text: toStr(arg(0)), Owner: d.owner(node(1))}), nil
	case "createCDATA":
		return d.ID(&dom.Node{Type: dom.TypeText, Tag: dom.CDATA, Text: toStr(arg(0)), Owner: d.owner(node(1))}), nil
	case "createFragment":
		return d.ID(&dom.Node{Type: dom.TypeFragment, Owner: d.owner(node(0))}), nil
	case "shadow": // [id, mode, whether it is the page's own markup, clonable, delegates the focus] of a shadow root that no script made
		if n == nil || n.ShadowRoot == nil || n.ShadowRoot.Attr["mode"] == "" {
			return nil, nil
		}
		_, clonable := n.ShadowRoot.Attr["clonable"]
		return []any{d.ID(n.ShadowRoot), n.ShadowRoot.Attr["mode"], n.ShadowRoot.Attr["made"] == "", clonable, n.ShadowRoot.HasAttr("delegates")}, nil
	case "assigned": // to the slot n
		return d.idList(n.AssignedNodes()), nil
	case "assign": // to the slot n
		var in []*dom.Node
		ids, _ := arg(1).([]any)
		for _, id := range ids {
			if c := d.Node(toInt(id)); c != nil {
				in = append(in, c)
			}
		}
		if lost, changed := n.Assign(in); changed {
			d.slots.Given(n, lost)
			for _, s := range append(lost, n) {
				if host := s.Root().ShadowHost; host != nil {
					d.changedIn(host)
				}
			}
		}
		return nil, nil
	case "slotChanges": // since the last time; whether anybody listens
		if told := d.slots.Take(); arg(1) == true {
			return d.idList(told), nil
		}
		return nil, nil
	case "slotOf":
		if s := n.AssignedSlot(); s != nil {
			return d.ID(s), nil
		}
		return nil, nil
	case "isValue": // the custom element that n, a built-in one, is meant to be
		return n.IsValue(), nil
	case "setIs": // what el was made to be, or null for nothing
		if arg(1) == nil {
			n.Is = dom.NoIs
			return nil, nil
		}
		is := toStr(arg(1))
		n.Is = &is
		return nil, nil
	case "defined": // n has been made a custom element
		if n != nil && n.State&dom.Defined == 0 {
			n.State |= dom.Defined
			if arg(1) == true { // it takes part in forms
				n.OfOwn().Field = true
				if at := n.Parent; at != nil {
					d.changedIn(at)
				}
			}
			n.MarkStyle(dom.StyleAttr)
			d.restyled(n) // :defined
		}
		return nil, nil
	case "attachRoots": // the shadow roots that the markup in n asks for
		any := false
		for _, c := range n.Children {
			any = c.AttachShadowRoots() || any
		}
		if any {
			d.shadows = true
			d.invalidateIdx()
			d.changedIn(n)
		}
		return nil, nil
	case "attachShadow": // mode, clonable, manual, delegates the focus, serializable
		frag := &dom.Node{Type: dom.TypeFragment, Owner: d.owner(n.Document()), ShadowHost: n}
		if arg(2) == true {
			frag.Attr = map[string]string{"made": toStr(arg(1)), "clonable": ""}
		} else if arg(1) == "closed" { // only the tools ask for this
			frag.SetAttr("made", "closed")
		}
		frag.SetAttr("is", toStr(arg(1)))
		if arg(4) == true {
			frag.SetAttr("delegates", "")
		}
		if arg(5) == true {
			frag.SetAttr("serializable", "")
		}
		if arg(3) == true { // its slots are filled by scripts
			frag.Manual = &dom.Manual{}
		}
		if n != nil {
			n.ShadowRoot = frag
			d.shadows = true
			d.changedIn(n)
		}
		return d.ID(frag), nil
	case "insert": // parent, child, ref, whether there are custom elements
		// Returns what insertBefore needs to know: a sum of insertedFrom and
		// insertedInto or, if elements have work to do now, a list of that
		// and then what "arrivals" gives.
		res, added, err := d.insert(n, node(1), node(2))
		if err != nil {
			return nil, asDOMError(err)
		}
		if res&insertedInto == 0 {
			return res, nil
		}
		if asksFocus(added) {
			res |= wantsFocus
		}
		out := []any{res}
		for _, a := range added {
			out = d.arrivals(out, a, true, arg(3) == true)
		}
		if len(out) == 1 {
			return res, nil
		}
		return out, nil
	case "replace": // parent, new, old
		d.changedIn(node(1))
		added := []*dom.Node{node(1)}
		if node(1).Type == dom.TypeFragment {
			added = slices.Clone(node(1).Children)
		}
		left, old := d.leaves(node(1)), d.leaves(node(2))
		if err := n.ReplaceChild(node(1), node(2)); err != nil {
			return nil, asDOMError(err)
		}
		left()
		if node(1) != node(2) {
			old()
		}
		d.came(added)
		d.invalidateIdx()
		d.changedIn(n)
		d.removed()
		return nil, nil
	case "remove":
		d.remove(n)
		return nil, nil
	case "clone":
		return d.ID(d.copy(n, arg(1) == true)), nil
	case "owner":
		return d.ID(d.owner(n.Document())), nil
	case "connected": // to the page
		return d.shown(n), nil
	case "isConnected": // to any document
		return n.ShadowRootNode().Type == dom.TypeDocument, nil
	case "named": // [id, ...] of the elements of the page with a tag, also in shadow trees
		tag := toStr(arg(0))
		if !d.shadows && d.useIdx(d.doc) {
			return d.idList(d.byTag[tag]), nil
		}
		var out []*dom.Node
		d.walkShadow(d.doc, func(e *dom.Node) {
			if e.Tag == tag {
				out = append(out, e)
			}
		})
		return d.idList(out), nil
	case "content": // a template's content fragment
		if n.Content == nil {
			return 0, nil
		}
		return d.ID(n.Content), nil
	case "innerHTML":
		if n.IsXML() {
			return n.InnerXML(), nil
		}
		return n.InnerHTML(), nil
	case "outerHTML":
		if n.IsXML() {
			return n.XML(), nil
		}
		return n.OuterHTML(), nil
	case "xml":
		return n.XML(), nil
	case "setInnerHTML":
		in := n // or a node where it goes from there
		if len(a) > 3 {
			in = d.Node(toInt(arg(2)))
		}
		frag, err := d.fragment(n, in, toStr(arg(1)))
		if err != nil {
			return nil, err
		}
		frag.SpendScripts(toStr(arg(1)))
		d.learn(frag)
		if g, ok := d.host.(givenAttrs); ok {
			g.AttrsParsed(frag)
		}
		target := n
		if n.Content != nil {
			target = n.Content
		}
		var left []func()
		if d.shadows {
			for _, c := range target.Children {
				left = append(left, d.leaves(c))
			}
		}
		target.ReplaceChildren(frag)
		for _, f := range left {
			f()
		}
		d.came(target.Children)
		d.invalidateIdx()
		d.changedIn(n)
		return nil, nil
	case "parseFragment": // context, html, whether its scripts are spent → fragment id
		frag, err := d.fragment(n, n, toStr(arg(1)))
		if err != nil {
			return nil, err
		}
		if arg(2) == true {
			frag.SpendScripts(toStr(arg(1)))
		}
		d.learn(frag)
		if g, ok := d.host.(givenAttrs); ok {
			g.AttrsParsed(frag)
		}
		return d.ID(frag), nil
	case "parseDocument": // html, whether its scripts are spent
		doc, err := dom.ParseNoScript(toStr(arg(0))) // it has no window
		if err != nil {
			return nil, err
		}
		if arg(1) == true {
			doc.SpendScripts(toStr(arg(0)))
		}
		d.learn(doc)
		return d.ID(doc), nil
	case "mode": // [mode]: 1 for no quirks, 2 for limited, 3 for quirks mode
		if len(a) > 2 {
			n.Mode = html.Mode(toInt(arg(1)))
		}
		if n.LineQuirks() && !n.Quirks() {
			return int(html.ModeLimited), nil
		} else if n.Quirks() {
			return int(html.ModeQuirks), nil
		}
		return int(html.ModeNoQuirks), nil
	case "writeOpen": // the document starts again, empty, for write
		if d.writers == nil {
			d.writers = map[*dom.Node]*dom.Stream{}
		}
		n.Mode = html.ModeNoQuirks
		d.writers[n] = dom.NewWriter(n)
		return nil, nil
	case "writePart": // text, whether it is the last → what is left behind a script, and the pieces before
		w := d.writers[n]
		if w == nil {
			return nil, nil
		}
		last := arg(2) == true
		pieces, _ := w.Write(toStr(arg(1)), last)
		rest := w.Rest()
		if last && rest == "" {
			delete(d.writers, n)
		}
		out := []any{rest}
		for _, p := range pieces {
			switch {
			case p.Mode != 0:
				p.Add()
			case p.Text != "":
				out = append(out, []any{d.ID(p.Parent), p.Text, d.ID(p.In)})
			case p.Attrs != nil:
				names := []any{}
				for _, at := range p.Attrs {
					names = append(names, at[0], at[1])
				}
				out = append(out, []any{d.ID(p.Parent), names})
			default:
				kids := []any{}
				for _, k := range p.Kids {
					d.learn(k)
					kids = append(kids, d.ID(k))
				}
				before := 0
				if p.Before != nil {
					before = d.ID(p.Before)
				}
				out = append(out, []any{d.ID(p.Parent), kids, before, p.Shadow})
			}
		}
		return out, nil
	case "parseXML": // text, media type
		doc := dom.ParseXML(toStr(arg(0)), toStr(arg(1)))
		d.learn(doc)
		return d.ID(doc), nil
	case "newXML": // media type
		return d.ID(dom.NewXML(toStr(arg(0)))), nil
	case "namespace": // the URI of a prefix at n
		if uri, _ := attrSpace(n, toStr(arg(1))); uri != "" {
			return uri, nil
		}
		return nil, nil
	case "setPrefix":
		if d.prefixes == nil {
			d.prefixes = map[weak.Pointer[dom.Node]]string{}
		}
		d.prefixes[weak.Make(n)] = toStr(arg(1))
		return nil, nil
	case "firstAttr": // the key of the first attribute of n that is called so
		name := attrKey(n, toStr(arg(1)))
		for _, k := range n.MarkedNames() {
			if dom.AttrName(k) == name {
				return k, nil
			}
		}
		return name, nil
	case "attrNS": // the full name of n's attribute with a namespace and local name, or ""
		uri, local := toStr(arg(1)), toStr(arg(2))
		for _, k := range n.MarkedNames() {
			name := dom.AttrName(k)
			if uri != "" {
				name = name[strings.IndexByte(name, ':')+1:]
			}
			if name == local && n.AttrSpace(k) == uri {
				return k, nil
			}
		}
		return "", nil
	case "attrSpace": // the namespace of an attribute of n, or null
		if uri := n.AttrSpace(toStr(arg(1))); uri != "" {
			return uri, nil
		}
		return nil, nil
	case "setAttrSpace":
		n.SetAttrSpace(toStr(arg(1)), toStr(arg(2)))
		return nil, nil
	case "watch": // id, kinds of changes to n itself and to what is in it
		r := d.ref(n)
		r.own, r.below = uint8(toInt(arg(1))), uint8(toInt(arg(2)))
		return nil, nil
	case "watched":
		return d.watcher(n, n, uint8(toInt(arg(1)))) != nil, nil
	case "watchers": // the nodes whose observers want to hear of it
		var out []*dom.Node
		kind := uint8(toInt(arg(1)))
		for w := d.watcher(n, n, kind); w != nil; w = d.watcher(n, w.Parent, kind) {
			out = append(out, w)
		}
		return d.idList(out), nil
	case "contains":
		return n != nil && n.Contains(node(1)), nil
	case "compare":
		at := compareDocumentPosition(n, node(1))
		if at&1 != 0 && d.ID(n) > d.ID(node(1)) { // in no order, but the same one from both sides
			at ^= 6
		}
		return at, nil
	case "xpathRead": // an expression: whether it is one, and the prefixes in it
		e, err := d.readXPath(toStr(arg(1)))
		names := make([]any, len(e.Prefixes))
		for i, p := range e.Prefixes {
			names[i] = p
		}
		return []any{err == nil, names}, nil
	case "xpath": // what it finds from n, or from the attribute arg(4) of that
		list, _ := arg(2).([]any)
		spaces := make([]string, len(list))
		for i := range list {
			spaces[i] = toStr(list[i])
		}
		return d.evalXPath(xpath.Item{Node: n, Attr: toStr(arg(4)), Value: toStr(arg(5))}, toStr(arg(1)), spaces, toInt(arg(3)))
	case "matches", "closest", "qs", "qsa":
		selStr := toStr(arg(1))
		if strings.Contains(selStr, ":valid") || strings.Contains(selStr, ":invalid") || strings.Contains(selStr, ":user-") {
			top := n
			for top.Parent != nil {
				top = top.Parent
			}
			forms.Mark(top)
		}
		sels, ok := d.selCache[selStr]
		if !ok {
			var err error
			sels, err = css.ParseSelectors(selStr)
			if err != nil {
				if strings.TrimSpace(selStr) == "" {
					return nil, domError("SyntaxError", "The provided selector is empty.")
				}
				return nil, domError("SyntaxError", "'"+selStr+"' is not a valid selector.")
			}
			if len(d.selCache) < 512 {
				d.selCache[selStr] = sels
			}
		}
		var scope *dom.Node
		if n != nil && n.Type == dom.TypeElement {
			scope = n
		}
		switch op {
		case "matches":
			return n.Type == dom.TypeElement && css.MatchAnyScope(sels, n, scope), nil
		case "closest":
			for p := n; p != nil; p = p.Parent {
				if p.Type == dom.TypeElement && css.MatchAnyScope(sels, p, scope) {
					return d.ID(p), nil
				}
			}
			return 0, nil
		case "qs":
			if len(sels) == 1 && d.useIdx(n) {
				if cand, ok := d.selectorCandidates(sels[0]); ok {
					isRootDoc := n == d.doc
					for _, e := range cand {
						if (isRootDoc || isDescendant(e, n)) && css.MatchScope(sels[0], e, scope) {
							return d.ID(e), nil
						}
					}
					return 0, nil
				}
			}
			var hit *dom.Node
			d.walk(n, func(e *dom.Node) bool {
				if css.MatchAnyScope(sels, e, scope) {
					hit = e
					return false
				}
				return true
			})
			return d.ID(hit), nil
		default:
			if len(sels) == 1 && d.useIdx(n) {
				if cand, ok := d.selectorCandidates(sels[0]); ok {
					isRootDoc := n == d.doc
					out := make([]*dom.Node, 0, len(cand))
					for _, e := range cand {
						if (isRootDoc || isDescendant(e, n)) && css.MatchScope(sels[0], e, scope) {
							out = append(out, e)
						}
					}
					return d.idList(out), nil
				}
			}
			var out []*dom.Node
			d.walk(n, func(e *dom.Node) bool {
				if css.MatchAnyScope(sels, e, scope) {
					out = append(out, e)
				}
				return true
			})
			return d.idList(out), nil
		}
	case "rows", "tBodies", "sectionRows", "cells": // of a table, a part of it or a row
		return d.idList(tableParts(op, n)), nil
	case "byTag": // a list, in another list if not all are HTML elements
		name := toStr(arg(1))
		tag := asciiLower(name)
		var out []*dom.Node
		foreign := false
		add := func(e *dom.Node) bool {
			own := e.Tag
			if len(d.prefixes) > 0 {
				if p := d.prefixes[weak.Make(e)]; p != "" {
					own = p + ":" + own
				}
			}
			if e.NS == "" && own == tag || e.NS != "" && own == name || tag == "*" {
				out = append(out, e)
				foreign = foreign || e.NS != ""
			}
			return true
		}
		if tag == name && tag != "*" && len(d.prefixes) == 0 && d.useIdx(n) {
			for _, e := range d.byTag[tag] {
				if n == d.doc || isDescendant(e, n) {
					add(e)
				}
			}
		} else {
			d.walk(n, add)
		}
		if foreign && tag != "*" {
			return []any{d.idList(out)}, nil
		}
		return d.idList(out), nil
	case "byTagNS": // namespace ("*" for any), local name
		uri, name := toStr(arg(1)), toStr(arg(2))
		var out []*dom.Node
		d.walk(n, func(e *dom.Node) bool {
			if (uri == "*" || e.NS == dom.ShortNS(uri)) && (name == "*" || e.NS == "" && e.Tag == name || e.NS != "" && dom.Local(e.Tag) == name) {
				out = append(out, e)
			}
			return true
		})
		return d.idList(out), nil
	case "byClass":
		want := classWords(n.FoldName(toStr(arg(1))))
		if len(want) == 0 {
			return []any{}, nil
		}
		if d.useIdx(n) {
			best := d.byClass[want[0]]
			for _, w := range want[1:] {
				if c := d.byClass[w]; len(c) < len(best) {
					best = c
				}
			}
			isRootDoc := n == d.doc
			var out []*dom.Node
			for _, e := range best {
				if (isRootDoc || isDescendant(e, n)) && hasClasses(e, want) {
					out = append(out, e)
				}
			}
			return d.idList(out), nil
		}
		var out []*dom.Node
		d.walk(n, func(e *dom.Node) bool {
			if hasClasses(e, want) {
				out = append(out, e)
			}
			return true
		})
		return d.idList(out), nil
	case "byId":
		id := toStr(arg(1))
		if d.useIdx(n) {
			for _, e := range d.byID[id] {
				if n == d.doc || isDescendant(e, n) {
					return d.ID(e), nil
				}
			}
			return 0, nil
		}
		var hit *dom.Node
		d.walk(n, func(e *dom.Node) bool {
			if e.Get("id") == id && e.HasAttr("id") {
				hit = e
				return false
			}
			return true
		})
		return d.ID(hit), nil
	case "arrivals", "customs":
		// [id, tag, ns, ...] of the elements from n down that need work when
		// they enter the document (scripts, resources and, if arg 1 is set,
		// custom elements) or leave it (custom elements).
		return d.arrivals(nil, n, op == "arrivals", op == "customs" || arg(1) == true), nil
	case "rects": // [x, y, w, h, ...] of a list of ids; x is NaN without a box
		ids, _ := arg(0).([]any)
		out := make([]any, 0, 4*len(ids))
		for _, id := range ids {
			x, y, w, h, ok := 0.0, 0.0, 0.0, 0.0, false
			if e := d.Node(toInt(id)); e != nil {
				x, y, w, h, ok = d.rect(e)
			}
			if !ok {
				x, y, w, h = math.NaN(), 0, 0, 0
			}
			out = append(out, x, y, w, h)
		}
		return out, nil
	case "meet": // the root, a rectangle, the two margins, whether to look for what hides it
		return d.meet(n, arg(1), arg(2), arg(3), arg(4), arg(5) == true), nil
	case "toPx": // a length of a part of a drawing in pixels; percentages are of the third argument
		if host, ok := d.host.(interface {
			LengthToPx(n *dom.Node, v string, of float64) (float64, bool)
		}); ok {
			if px, ok := host.LengthToPx(n, toStr(arg(1)), toFloat(arg(2))); ok {
				return px, nil
			}
		}
		return nil, nil
	case "svgFrame": // how a drawing stands in the window, and its size, nil if it is not shown
		if host, ok := d.host.(interface {
			SVGFrame(*dom.Node) ([8]float64, bool)
		}); ok {
			if f, ok := host.SVGFrame(n); ok {
				return []any{f[0], f[1], f[2], f[3], f[4], f[5], f[6], f[7]}, nil
			}
		}
		return nil, nil
	case "svgLaid": // whether a part of a drawing has a box
		host, ok := d.host.(interface{ SVGLaid(*dom.Node) bool })
		return ok && d.shown(n) && host.SVGLaid(n), nil
	case "svgTurn": // what the CSS transform of a part of a drawing does, nil if it has none
		if host, ok := d.host.(interface {
			SVGTurn(*dom.Node) ([6]float64, bool)
		}); ok {
			if m, ok := host.SVGTurn(n); ok {
				return []any{m[0], m[1], m[2], m[3], m[4], m[5]}, nil
			}
		}
		return nil, nil
	case "sizes":
		return d.sizes(n), nil
	case "depth": // how many elements n is in, itself too
		deep := 0
		for ; n != nil; n = n.Up() {
			if n.Type == dom.TypeElement {
				deep++
			}
		}
		return deep, nil
	case "rect":
		x, y, w, h, ok := d.rect(n)
		if !ok {
			return []any{0.0, 0.0, 0.0, 0.0}, nil
		}
		return []any{x, y, w, h}, nil
	case "size": // as it is before transforms and zoom
		x, y, w, h, _ := d.flat(n)
		z := d.zoom(n)
		return []any{x, y, w / z, h / z}, nil
	case "pieces": // [x, y, w, h, ...] of an element, by line
		out := []any{}
		if host, ok := d.host.(interface{ Rects(*dom.Node) []float64 }); ok && n != nil && n.NS != "svg" {
			for _, v := range host.Rects(n) {
				out = append(out, v)
			}
		} else if x, y, w, h, ok := d.rect(n); ok {
			out = append(out, x, y, w, h)
		}
		return out, nil
	case "elementAt":
		return d.ID(d.host.ElementAt(toFloat(arg(1)), toFloat(arg(2)))), nil
	case "textRects": // [x, y, w, h, ...] of a part of a text, by line
		out := []any{}
		for _, v := range d.host.TextRects(n, toInt(arg(1)), toInt(arg(2))) {
			out = append(out, v)
		}
		return out, nil
	case "offset":
		x, y, parent := d.offset(n)
		z := d.zoom(n)
		return []any{x / z, y / z, d.ID(parent)}, nil
	case "inner": // the size of what is in the box of n, if it has one
		_, _, w, h, ok := d.flat(n)
		if !ok {
			return nil, nil
		}
		w -= d.px(n, "border-left-width") + d.px(n, "border-right-width") + d.px(n, "padding-left") + d.px(n, "padding-right")
		h -= d.px(n, "border-top-width") + d.px(n, "border-bottom-width") + d.px(n, "padding-top") + d.px(n, "padding-bottom")
		bar := d.barRoom(n)
		w, h = w-bar[1]-bar[3], h-bar[0]-bar[2]
		z := d.zoom(n)
		return []any{math.Round(max(0, w/z)), math.Round(max(0, h/z))}, nil
	case "client":
		x, y, w, h := d.client(n)
		z := d.zoom(n)
		return []any{x / z, y / z, w / z, h / z}, nil
	case "scrollSize":
		w, h := d.scrollSize(n)
		z := d.zoom(n)
		return []any{w / z, h / z}, nil
	case "flaws": // whether a control is checked, what is wrong with it, the message and a second line
		f := forms.Flaws(n)
		if !forms.Checked(n) {
			return []any{false, int(f), "", ""}, nil
		}
		text, sub := forms.Message(n, f)
		return []any{true, int(f), text, sub}, nil
	case "fieldsIn": // whether n, or a child of the fragment n, is a fieldset or legend, and then the custom elements in n as "customs" gives them; null for neither
		sets := func(e *dom.Node) bool { return e.Tag == "fieldset" || e.Tag == "legend" }
		out := d.arrivals([]any{sets(n) || n.Type == dom.TypeFragment && slices.ContainsFunc(n.Children, sets)}, n, false, true)
		if len(out) == 1 && out[0] == false {
			return nil, nil
		}
		return out, nil
	case "field": // the form of a custom element, and whether it is disabled, in the tree arg(1) if that isn't 0
		form, off := n.Form(), forms.Disabled(n)
		if in := node(1); in != nil {
			if form != nil && !in.Contains(form) {
				form = nil
			}
			off = forms.DisabledIn(n, in)
		}
		return []any{d.ID(form), off}, nil
	case "said": // what a custom element says the person is told
		if n.Own == nil || n.Own.Flaws == 0 {
			return "", nil
		}
		return n.Own.Message, nil
	case "fieldFlaws": // what a custom element says is wrong with it
		o := n.OfOwn()
		o.Flaws, o.Message = uint16(toFloat(arg(1))), toStr(arg(2))
		n.MarkStyle(dom.StyleAttr)
		d.attrChanged(n, "class")
		return nil, nil
	case "states": // of a custom element, for :state()
		o := n.OfOwn()
		o.States = nil
		if l, ok := arg(1).([]any); ok {
			for _, s := range l {
				o.States = append(o.States, toStr(s))
			}
		}
		if n.State &^= dom.Named; len(o.States) > 0 {
			n.State |= dom.Named
		}
		n.MarkStyle(dom.StyleAttr)
		d.attrChanged(n, "class")
		return nil, nil
	case "setCustom":
		if n.State&dom.Custom != 0 != (arg(1) == true) {
			n.State ^= dom.Custom
			n.MarkStyle(dom.StyleAttr)
			d.attrChanged(n, "class")
		}
		return nil, nil
	case "registerProperty":
		if h, ok := d.host.(interface {
			RegisterProperty(name, syntax string, inherits bool, initial *string) *css.PropertyError
		}); ok {
			var initial *string
			if v, ok := arg(4).(string); ok {
				initial = &v
			}
			inherits, _ := arg(3).(bool)
			if err := h.RegisterProperty(toStr(arg(1)), toStr(arg(2)), inherits, initial); err != nil {
				return []any{err.Name, err.Message}, nil
			}
		}
		return nil, nil
	case "computed":
		if pseudo := toStr(arg(2)); pseudo == "#" { // the type of a registered property, and its values
			if h, ok := d.host.(interface {
				RegisteredValue(n *dom.Node, name string) []string
			}); ok {
				var out []any
				for _, v := range h.RegisteredValue(n, toStr(arg(1))) {
					out = append(out, v)
				}
				if out != nil {
					return out, nil
				}
			}
			return nil, nil
		} else if pseudo == "=" { // for computedStyleMap()
			return d.host.ComputedValue(n, toStr(arg(1))), nil
		} else if pseudo != "" {
			return d.host.ComputedPart(n, pseudo, toStr(arg(1))), nil
		}
		return d.host.ComputedStyle(n, toStr(arg(1))), nil
	case "viewport":
		if d.host == nil {
			return []any{1280.0, 720.0, 0.0, 0.0}, nil
		}
		if s, ok := d.host.(interface{ SettleWindow() }); ok {
			s.SettleWindow()
		}
		w, h, sx, sy := d.host.Viewport()
		if len(a) > 1 { // without its scroll bars
			w, h = d.window()
		}
		return []any{w, h, sx, sy}, nil
	case "scrollTo":
		x, y := toFloat(arg(0)), toFloat(arg(1))
		if root := d.doc.First("html"); root != nil && x+y > 0 {
			cw, ch := d.inView()
			w, h := d.contents(root)
			x, y = min(x, max(0, math.Round(w-cw))), min(y, max(0, math.Round(h-ch)))
		}
		x, y = d.rest(d.doc, toStr(arg(3)), x, y)
		if d.glides(d.doc.First("html"), d.doc, x, y, toStr(arg(2))) {
			_, _, id := d.host.(glider).GoesTo(d.doc)
			return id, nil
		}
		if s, ok := d.host.(interface{ ScrollWindow(x, y float64) }); ok {
			s.ScrollWindow(x, y)
		} else {
			d.host.ScrollTo(x, y)
		}
		return nil, nil
	case "scroller": // of the document n: what stands for its window as something is scrolled
		return d.ID(d.scroller(n)), nil
	case "scrolled":
		x, y := d.scrolled(n)
		z := d.zoom(n)
		return []any{x / z, y / z}, nil
	case "snaps": // whether scrolling in n snaps
		h, ok := d.host.(interface{ Snaps(n *dom.Node) bool })
		return ok && h.Snaps(n), nil
	case "canScroll":
		if h, ok := d.host.(interface{ CanScroll(*dom.Node) bool }); ok {
			return h.CanScroll(n), nil
		}
		if d.host != nil && n != nil {
			ox, oy := d.host.ComputedStyle(n, "overflow-x"), d.host.ComputedStyle(n, "overflow-y")
			can := func(v string) bool { return v == "auto" || v == "scroll" || v == "hidden" || v == "overlay" }
			return can(ox) || can(oy), nil
		}
		return false, nil
	case "scrollRoom": // the scroll-margin of n, or its scroll-padding
		if h, ok := d.host.(interface {
			ScrollRoom(n *dom.Node, in bool) [4]float64
		}); ok {
			if r := h.ScrollRoom(n, arg(1) == true); r != [4]float64{} {
				return []any{r[0], r[1], r[2], r[3]}, nil
			}
		}
		return nil, nil
	case "scrollElement":
		if s, ok := d.host.(interface{ StaysAtStart(n *dom.Node) bool }); ok && toFloat(arg(1)) == 0 && toFloat(arg(2)) == 0 && toStr(arg(3)) != "smooth" && s.StaysAtStart(n) {
			return nil, nil // so it needs no layout
		}
		if s, ok := d.host.(interface {
			ScrollElement(n *dom.Node, x, y float64)
		}); ok && d.shown(n) {
			z := d.zoom(n)
			x, y := toFloat(arg(1))*z, toFloat(arg(2))*z
			x, y = d.rest(n, toStr(arg(4)), x, y)
			if d.glides(n, n, x, y, toStr(arg(3))) {
				x, y, id := d.host.(glider).GoesTo(n)
				was, top := d.scrolled(n)
				return []any{(x - was) / z, (y - top) / z, id}, nil // there yet to go
			}
			s.ScrollElement(n, x, y)
		}
		return nil, nil
	case "adopt":
		n.Adopt(d.owner(node(1)))
		return nil, nil
	}
	return nil, fmt.Errorf("__dom: unknown op %q", op)
}

// glider is a host that can scroll smoothly. It calls __glided with the id, and
// whether something else has scrolled n since, when that is over.
type glider interface {
	Glide(n *dom.Node, x, y float64) bool
	GoesTo(n *dom.Node) (x, y float64, id int)
}

// rest is where a scroll of n, a box or the document, to x, y ends, by what snaps
// in it. how is as the host has it.
func (d *DOM) rest(n *dom.Node, how string, x, y float64) (float64, float64) {
	if h, ok := d.host.(interface {
		Snapped(n *dom.Node, how string, x, y float64) (float64, float64)
	}); ok && how != "" {
		return h.Snapped(n, how, x, y)
	}
	return x, y
}

// glides scrolls n, a box or the document, smoothly to x, y if how or, for
// "auto", scroll-behavior of the element of says so. It reports whether it does.
func (d *DOM) glides(of, n *dom.Node, x, y float64, how string) bool {
	h, ok := d.host.(glider)
	if !ok || of == nil || how != "smooth" && (how == "instant" || d.host.ComputedStyle(of, "scroll-behavior") != "smooth") {
		return false
	}
	return h.Glide(n, x, y)
}

// scrolled is how far what is in n is scrolled.
func (d *DOM) scrolled(n *dom.Node) (x, y float64) {
	if s, ok := d.host.(interface {
		ScrollOffset(*dom.Node) (x, y float64)
	}); ok && n != nil {
		return s.ScrollOffset(n)
	}
	return 0, 0
}

// px is a length n has, such as border-left-width, as it is used.
func (d *DOM) px(n *dom.Node, prop string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSuffix(d.host.ComputedStyle(n, prop), "px"), 64)
	return v * d.zoom(n)
}

// zoom is how much larger than its style says n is, 1 for most.
func (d *DOM) zoom(n *dom.Node) float64 {
	if h, ok := d.host.(interface{ Zoomed(*dom.Node) float64 }); ok && n != nil && n.Type == dom.TypeElement {
		return h.Zoomed(n)
	}
	return 1
}

// offset is the offsetParent of n, and where n is in it (CSSOM View 7).
func (d *DOM) offset(n *dom.Node) (x, y float64, parent *dom.Node) {
	x, y, _, _, ok := d.flat(n)
	if !ok {
		return 0, 0, nil
	}
	_, _, sx, sy := d.host.Viewport()
	pos := d.host.ComputedStyle(n, "position")
	if n.Tag == "body" && n.NS == "" {
		return 0, 0, nil // as Blink has it, wherever it is
	}
	if n.Tag == "html" || pos == "fixed" {
		return x + sx, y + sy, nil
	}
	home := map[*dom.Node]bool{} // the trees that n may know of
	for r := n.Root(); r != nil; r = r.ShadowHost.Root() {
		home[r] = true
		if r.ShadowHost == nil {
			break
		}
	}
	for p := n; ; {
		if s := p.AssignedSlot(); s != nil {
			p = s
		} else {
			p = p.Up()
		}
		if p != nil && p.Type == dom.TypeElement { // where it is doesn't depend on that
			dx, dy := d.scrolled(p)
			x, y = x+dx, y+dy
		}
		if p == nil {
			return x + sx, y + sy, nil
		}
		if p.Type != dom.TypeElement {
			continue
		}
		if !home[p.Root()] {
			if d.host.ComputedStyle(p, "position") == "fixed" && !d.holdsFixed(p) {
				return x + sx, y + sy, nil
			}
			continue
		}
		if p.Tag == "body" {
			return x + sx, y + sy, p
		}
		holds := d.host.ComputedStyle(p, "position") != "static"
		if !holds {
			t := d.host.ComputedStyle(p, "transform")
			holds = t != "" && t != "none"
		}
		if holds || pos == "static" && (p.Tag == "td" || p.Tag == "th" || p.Tag == "table") {
			px, py, _, _, _ := d.flat(p)
			return x - px - d.px(p, "border-left-width"), y - py - d.px(p, "border-top-width"), p
		}
	}
}

// holdsFixed reports whether a transform around n holds what is fixed in it.
func (d *DOM) holdsFixed(n *dom.Node) bool {
	for {
		if s := n.AssignedSlot(); s != nil {
			n = s
		} else {
			n = n.Up()
		}
		if n == nil {
			return false
		}
		if n.Type == dom.TypeElement {
			if t := d.host.ComputedStyle(n, "transform"); t != "" && t != "none" {
				return true
			}
		}
	}
}

// client is the widths of the left and top borders of n, and the size of what
// is inside its borders. Something in a line has none, and the page's is the
// window.
func (d *DOM) client(n *dom.Node) (x, y, w, h float64) {
	if n.NS == "" && (n.Tag == "html" && !n.Quirks() || n.Tag == "body" && n.Quirks() && n == firstBody(n.Document())) {
		w, h = d.window()
		return 0, 0, w, h
	}
	_, _, w, h, ok := d.flat(n)
	if !ok || !d.boxed(n) && d.host.ComputedStyle(n, "display") == "inline" {
		return 0, 0, 0, 0
	}
	x, y = d.px(n, "border-left-width"), d.px(n, "border-top-width")
	bar := d.barRoom(n)
	x, y = x+bar[3], y+bar[0]
	return x, y, max(0, w-x-bar[1]-d.px(n, "border-right-width")), max(0, h-y-bar[2]-d.px(n, "border-bottom-width"))
}

// window is the size of the window without its scroll bars.
func (d *DOM) window() (w, h float64) {
	if l, ok := d.host.(interface {
		LayoutWindow() (w, h float64, ok bool)
	}); ok {
		if w, h, ok := l.LayoutWindow(); ok { // scroll bars take none of it
			return w, h
		}
	}
	return d.inView()
}

// inView is what the window shows of the page, without the scroll bars. It's more than
// window on an emulated telephone that shows a page smaller.
func (d *DOM) inView() (w, h float64) {
	w, h, _, _ = d.host.Viewport()
	if b, ok := d.host.(interface{ WindowBars() (w, h float64) }); ok {
		bw, bh := b.WindowBars()
		w, h = max(0, w-bw), max(0, h-bh)
	}
	return w, h
}

// barRoom is the room that the scroll bars of n take on each side.
func (d *DOM) barRoom(n *dom.Node) (room [4]float64) {
	if b, ok := d.host.(interface{ BarRoom(*dom.Node) [4]float64 }); ok {
		room = b.BarRoom(n)
	}
	return room
}

// boxed reports whether n has a box of its own also in a line of text.
func (d *DOM) boxed(n *dom.Node) bool {
	return n.NS == "" && replaced(n) || n.NS == "svg" && n.Tag == "svg"
}

// scrollSize is the size of what is in n, shown or not.
func (d *DOM) scrollSize(n *dom.Node) (w, h float64) {
	if n.NS == "" && (n.Tag == "html" && !n.Quirks() || n.Tag == "body" && n.Quirks() && n == d.scroller(n.Document())) {
		if n.Tag == "body" {
			n = n.Parent
		}
		return d.contents(n)
	}
	_, _, w, h = d.client(n)
	if s, ok := d.host.(interface {
		ScrollSize(*dom.Node) (w, h float64, ok bool)
	}); ok && w+h > 0 {
		if sw, sh, ok := s.ScrollSize(n); ok {
			return sw, sh
		}
	}
	return w, h
}

// contents is the size of the page, whose root element is root: at least that of
// the window.
func (d *DOM) contents(root *dom.Node) (w, h float64) {
	w, h = d.inView()
	_, _, rw, rh, _ := d.flat(root)
	w, h = max(w, rw), max(h, rh)
	if s, ok := d.host.(interface {
		ScrollSize(*dom.Node) (w, h float64, ok bool)
	}); ok && w+h > 0 {
		sw, sh, _ := s.ScrollSize(root)
		w, h = max(w, sw), max(h, sh)
	}
	return w, h
}

// firstBody is the element body of doc, or nil.
func firstBody(doc *dom.Node) *dom.Node {
	if doc == nil {
		return nil
	}
	for _, root := range doc.Children {
		if root.Type != dom.TypeElement {
			continue
		}
		if root.Tag != "html" || root.NS != "" {
			return nil
		}
		for _, c := range root.Children {
			if c.Type == dom.TypeElement && c.Tag == "body" && c.NS == "" {
				return c
			}
		}
		return nil
	}
	return nil
}

// scroller is document.scrollingElement (CSSOM View 5): the root element, or in quirks
// mode the body, if that isn't scrolled itself.
func (d *DOM) scroller(doc *dom.Node) *dom.Node {
	if doc == nil {
		return nil
	}
	if !doc.Quirks() {
		for _, c := range doc.Children {
			if c.Type == dom.TypeElement {
				return c
			}
		}
		return nil
	}
	body := firstBody(doc)
	if body == nil || !d.shown(body) || d.host == nil {
		return body
	}
	if show := d.host.ComputedStyle(body, "display"); show == "none" || show == "contents" || show == "inline" {
		return body
	}
	// What the root element leaves as visible, the window takes from the body.
	if d.overflow(body.Parent) != "visible" {
		if o := d.overflow(body); o != "visible" && o != "clip" {
			return nil
		}
	}
	return body
}

// overflow is what n does with what doesn't fit in it. A table isn't scrolled.
func (d *DOM) overflow(n *dom.Node) string {
	o := d.host.ComputedStyle(n, "overflow-x")
	if o == "" || (o == "scroll" || o == "auto") && strings.HasSuffix(d.host.ComputedStyle(n, "display"), "table") {
		return "visible"
	}
	return o
}

// fragment parses html as what is in n for the document of in.
func (d *DOM) fragment(n, in *dom.Node, html string) (*dom.Node, error) {
	doc := in.Document()
	inert := n == in && n.Content != nil // it goes into the template's own document
	return dom.ParseFragmentFor(n, html, doc.Quirks(), !inert && (doc == nil || doc == d.doc))
}

// attrKey lowercases attribute names on HTML elements, as the DOM does.
func attrKey(n *dom.Node, k string) string {
	if n != nil && n.NS == "" && strings.IndexByte(k, 0) < 0 {
		return asciiLower(k)
	}
	return k
}

func hasClasses(e *dom.Node, want []string) bool {
	cls := e.ClassNames()
	if cls == "" {
		return false
	}
	for _, w := range want {
		if !dom.HasClassWord(cls, w) {
			return false
		}
	}
	return true
}

// walkElements visits the element descendants of n in tree order (not n
// itself) until fn returns false.
func walkElements(n *dom.Node, fn func(*dom.Node) bool) bool {
	for _, c := range n.Children {
		if c.Type == dom.TypeElement {
			if !fn(c) {
				return false
			}
		}
		if !walkElements(c, fn) {
			return false
		}
	}
	return true
}

func compareDocumentPosition(a, b *dom.Node) int {
	const (
		disconnected = 1
		preceding    = 2
		following    = 4
		contains     = 8
		containedBy  = 16
		implSpecific = 32
	)
	if a == b {
		return 0
	}
	if a == nil || b == nil || a.Root() != b.Root() {
		return disconnected | implSpecific | following
	}
	if a.Contains(b) {
		return containedBy | following
	}
	if b.Contains(a) {
		return contains | preceding
	}
	// Order by the paths from the root.
	pa, pb := path(a), path(b)
	i := 0
	for i < len(pa) && i < len(pb) && pa[i] == pb[i] {
		i++
	}
	if pa[i].Index() < pb[i].Index() {
		return following
	}
	return preceding
}

func path(n *dom.Node) []*dom.Node {
	var p []*dom.Node
	for ; n != nil; n = n.Parent {
		p = append([]*dom.Node{n}, p...)
	}
	return p
}

// changed tells the host the document changed. A DOM bound without a host
// (BindDOM(rt, doc, nil): scripts on a parsed document, no page around it)
// has nothing to tell.
// shown reports whether n is part of the page, and not of a tree that a script
// is still making or has taken out.
func (d *DOM) shown(n *dom.Node) bool {
	for n != nil && n != d.doc {
		if n.Parent != nil {
			n = n.Parent
		} else {
			n = n.ShadowHost
		}
	}
	return n != nil
}

// rect is the border box of n. Asking the page lays it out, so it is only
// asked about nodes it can show.
func (d *DOM) rect(n *dom.Node) (x, y, w, h float64, ok bool) {
	if !d.shown(n) {
		return 0, 0, 0, 0, false
	}
	return d.host.Rect(n)
}

// flat is rect as it is before transforms, which offsetWidth and the like tell.
func (d *DOM) flat(n *dom.Node) (x, y, w, h float64, ok bool) {
	if host, has := d.host.(interface {
		FlatRect(*dom.Node) (x, y, w, h float64, ok bool)
	}); has && d.shown(n) {
		return host.FlatRect(n)
	}
	return d.rect(n)
}

// changedIn notes that the page has changed if n is in it.
func (d *DOM) changedIn(n *dom.Node) {
	if d.shown(n) {
		d.changed()
	} else {
		d.elsewhere(n)
	}
}

// kidsChanged notes that kids have come into n, or are about to leave it.
func (d *DOM) kidsChanged(n *dom.Node, kids ...*dom.Node) {
	if h, ok := d.host.(interface {
		KidsChanged(n *dom.Node, kids []*dom.Node)
	}); ok && d.shown(n) {
		h.KidsChanged(n, kids)
		return
	}
	d.changedIn(n)
}

// textChanged notes that n has other text: text nodes in it have come, gone or
// changed.
func (d *DOM) textChanged(n *dom.Node) {
	if h, ok := d.host.(interface{ TextChanged(*dom.Node) }); ok && d.shown(n) {
		h.TextChanged(n)
		return
	}
	d.changedIn(n)
}

// classWords is the words of a class attribute, each once.
func classWords(s string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r >= '\t' && r <= '\r' && r != '\v' }) {
		if !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out
}

// asciiLower is s with A to Z made small and other letters left alone.
func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			r += 'a' - 'A'
		}
		return r
	}, s)
}

// nodeType is what scripts see as the nodeType of n.
func nodeType(n *dom.Node) int {
	switch {
	case n.Type == dom.TypeComment && n.Tag != "":
		return 7
	case n.Type == dom.TypeText && n.Tag == dom.CDATA:
		return 4
	}
	return nodeTypes[n.Type]
}

// written reports whether n is text or a comment.
func written(n *dom.Node) bool {
	return n != nil && (n.Type == dom.TypeText || n.Type == dom.TypeComment)
}

// leaves, came and renames tell d.slots what happens, once there is a shadow tree.
func (d *DOM) leaves(n *dom.Node) func() {
	if !d.shadows || n == nil || n.Parent == nil {
		return func() {}
	}
	return d.slots.Leaves(n)
}

// asksFocus reports whether something in nodes has autofocus.
func asksFocus(nodes []*dom.Node) (yes bool) {
	for _, n := range nodes {
		n.Walk(func(n *dom.Node) { yes = yes || n.Type == dom.TypeElement && n.HasAttr("autofocus") })
	}
	return yes
}

func (d *DOM) came(nodes []*dom.Node) {
	if d.filled.any {
		d.cameShown(nodes)
	}
	if d.shadows {
		d.slots.Came(nodes)
	}
}

func (d *DOM) renames(n *dom.Node, k string) func() {
	if !d.shadows || n == nil || k != "slot" && k != "name" {
		return nil
	}
	return d.slots.Renames(n, k)
}

// attrChanged notes that attribute k of n has changed.
// also does what else follows from a new or removed attribute k of n.
func (d *DOM) also(n *dom.Node, k string) {
	if n.NS != "" {
		return
	}
	switch k {
	case "name", "form":
		if n.Tag == "input" {
			n.JoinGroup()
		}
	case "disabled":
		switch n.Tag {
		case "option", "optgroup":
			if !n.HasAttr(k) {
				n.Freed()
			}
		}
		switch n.Tag {
		case "optgroup", "select", "fieldset": // and what is in it
			n.Walk(func(c *dom.Node) {
				if c.Listed() || c.Tag == "option" || c.Tag == "optgroup" {
					c.MarkStyle(dom.StyleAttr)
				}
			})
		}
	}
}

func (d *DOM) give(n *dom.Node, k, v string, on bool) {
	if k != "type" {
		n.Give(k, v, on)
	} else if forms.Retype(n, v, on) {
		_, _ = d.call([]any{"setFieldSelection", d.ID(n), 0, 0, false})
	}
	d.attrChanged(n, k)
}

// together reports whether the attribute k of n also changes what other controls
// hold, or what n does.
func together(n *dom.Node, k string) bool {
	if n.NS != "" {
		return false
	}
	switch n.Tag {
	case "input":
		return k == "checked" || k == "type"
	case "option":
		return k == "selected"
	case "select":
		return k == "multiple" || k == "size"
	}
	return false
}

func (d *DOM) attrChanged(n *dom.Node, k string) {
	if !d.shown(n) {
		d.elsewhere(n)
		return
	}
	if onlyStyles(n, k) {
		d.restyled(n)
		return
	}
	if h, ok := d.host.(interface{ AttrChanged(*dom.Node) }); ok {
		h.AttrChanged(n)
		return
	}
	d.changed()
}

// restyled notes that other style rules may match n.
func (d *DOM) restyled(n *dom.Node) {
	if !d.shown(n) {
		d.elsewhere(n)
		return
	}
	if h, ok := d.host.(interface{ StyleChanged() }); ok {
		h.StyleChanged()
		return
	}
	d.changed()
}

// onlyStyles reports whether attribute k of n can only matter to layout
// through the style rules that match it.
func onlyStyles(n *dom.Node, k string) bool {
	switch k {
	case "class", "id", "style":
		return true
	}
	if n.NS != "" {
		return false
	}
	switch k {
	case "role", "title", "tabindex", "href", "target", "rel", "for", "draggable", "itemprop", "lang", "part",
		"autofocus", "autocapitalize", "autocorrect", "enterkeyhint", "inputmode", "spellcheck", "translate":
		return true
	}
	return strings.HasPrefix(k, "aria-") || strings.HasPrefix(k, "data-") || strings.HasPrefix(k, "on") || !strings.Contains(k, ":") && !ofHTML[k]
}

// ofHTML are the attributes that HTML has or had (HTML, "Attributes" and "Obsolete
// features"), and what Chromium adds. Others mean nothing to an element.
var ofHTML = func() map[string]bool {
	m := map[string]bool{}
	for _, k := range strings.Fields(`abbr accept accept-charset accesskey action align alink allow allowfullscreen alpha alt anchor
		archive as async attributionsrc autocapitalize autocomplete autocorrect autofocus autoplay axis background behavior bgcolor
		blocking border bordercolor browsingtopics capture cellpadding cellspacing char charoff charset checked cite class classid clear
		closedby code codebase codetype color colorspace cols colspan command commandfor compact content contenteditable controls
		controlslist coords credentialless crossorigin csp data datafld dataformatas datasrc datetime declare decoding default defer
		dir direction dirname disabled disablepictureinpicture disableremoteplayback download draggable elementtiming enctype
		enterkeyhint event exportparts face fetchpriority focusgroup for form formaction formenctype formmethod formnovalidate
		formtarget frame frameborder headers headingoffset headingreset height hidden high href hreflang hspace http-equiv id
		imagesizes imagesrcset incremental inert inputmode integrity interestfor is ismap itemid itemprop itemref itemscope itemtype
		kind label lang language leftmargin link list loading longdesc loop low lowsrc manifest marginheight marginwidth max
		maxlength media method methods min minlength mode multiple muted name nohref nomodule nonce noresize noshade novalidate
		nowrap object open optimum part pattern ping placeholder playsinline popover popovertarget popovertargetaction poster
		preload profile prompt public readonly referrerpolicy rel required results rev reversed rightmargin role rows rowspan rules
		sandbox scheme scope scrollamount scrolldelay scrolling selected shadowroot shadowrootclonable shadowrootcustomelementregistry
		shadowrootdelegatesfocus shadowrootmode shadowrootserializable shadowrootslotassignment shape size sizes slot span spellcheck
		src srcdoc srclang srcset standby start step style summary system tabindex target text title topmargin translate truespeed
		type typemustmatch urn usemap valign value valuetype version virtualkeyboardpolicy vlink vspace webkitdirectory width wrap
		writingsuggestions clonable delegates made accuracymode allowpaymentrequest attrs autolocate cachehint challenge clientid
		configurl connectionallowlist containertiming containertimingignore customelementregistry delegatesfocus displayhint
		displaymode domainhint drawable end export fields filter focusgrouprow focusgroupstart hreftranslate import installurl
		invisible keytype latencyhint loginhint manifestid marker mayscript metadata namespace overscrollarea overscrollcontainer
		params policy precise preciselocation privatetoken property pseudo sanitize select selectedcontentelement
		shadowrootadoptedstylesheets shadowrootreferencetarget signature specifier stepbetween switch toolautosubmit
		tooldescription toolname toolparamdescription tooltitle unbounded watch windowfeatures`) {
		m[k] = true
	}
	return m
}()

func (d *DOM) changed() {
	if d.host != nil {
		d.host.Changed()
	}
}

// attrSpace is the namespace of n's attributes with a prefix. The HTML parser
// knows xlink without a declaration (HTML, "adjust foreign attributes").
func attrSpace(n *dom.Node, prefix string) (string, bool) {
	if prefix == "xlink" && n.NS == "" {
		return "", true // a part of the name
	}
	uri, ok := n.Namespace(prefix)
	if !ok && prefix == "xlink" {
		return "http://www.w3.org/1999/xlink", true
	}
	return uri, ok
}

// removed tells the page that a node was taken out of its place.
func (d *DOM) removed() {
	if h, ok := d.host.(interface{ NodeRemoved() }); ok {
		h.NodeRemoved()
	}
}

// insert puts c into n before ref. It says what insertBefore needs to know, a sum of
// insertedFrom and insertedInto, and which nodes have come into n.
func (d *DOM) insert(n, c, ref *dom.Node) (res int, added []*dom.Node, err error) {
	if d.shown(c) {
		if written(c) {
			d.textChanged(c.Up())
		} else {
			d.kidsChanged(c.Up(), c)
		}
		res |= insertedFrom
	} else {
		d.elsewhere(c)
	}
	if c != nil {
		if added = []*dom.Node{c}; c.Type == dom.TypeFragment {
			added = append([]*dom.Node(nil), c.Children...)
		}
	}
	left := d.leaves(c)
	if err := n.InsertBefore(c, ref); err != nil {
		return 0, nil, err
	}
	left()
	d.came(added)
	if d.shown(n) {
		res |= insertedInto
		if written(c) {
			d.textChanged(n)
		} else {
			d.kidsChanged(n, added...)
		}
	} else {
		d.elsewhere(n)
	}
	if res != 0 {
		d.invalidateIdx()
	}
	return res, added, nil
}

// setText has s be all that is in n.
func (d *DOM) setText(n *dom.Node, s string) {
	only := !slices.ContainsFunc(n.Children, func(c *dom.Node) bool { return !written(c) })
	for _, c := range append([]*dom.Node(nil), n.Children...) {
		left := d.leaves(c)
		c.Remove()
		left()
	}
	if s != "" {
		n.InsertBefore(&dom.Node{Type: dom.TypeText, Text: s, Owner: n.Document()}, nil)
		d.came(n.Children)
	}
	d.invalidateIdx()
	if only {
		d.textChanged(n)
	} else {
		d.changedIn(n)
	}
}

// remove takes n out of its parent.
func (d *DOM) remove(n *dom.Node) {
	if n.Parent != nil {
		if written(n) {
			d.textChanged(n.Parent)
		} else {
			d.kidsChanged(n.Parent, n)
		}
		left := d.leaves(n)
		n.Remove()
		left()
		d.invalidateIdx()
		d.removed()
	}
}

// setAttr sets the attribute with the key k. own is that the page itself does it, for a
// property such as style.
func (d *DOM) setAttr(n *dom.Node, k, v string, own bool) {
	if k == "is" {
		n.FixIs()
	}
	if together(n, k) {
		d.give(n, k, v, true)
		return
	}
	if n.SetMarked(k, v, true) {
		return
	}
	again := false // the same text counts now, or no longer
	if g, ok := d.host.(givenAttrs); ok && strings.IndexByte(k, 0) < 0 && (k == "style" || k == "allow" && n.Tag == "iframe" || k == "action" && n.Tag == "form" || n.Tag == "use" && (k == "href" || k == "xlink:href") || strings.HasPrefix(k, "on")) {
		again = g.AttrGiven(n, k, v, own)
	}
	old, had := n.Attr[k]
	if had && old == v && !again {
		return
	}
	if !had && strings.IndexByte(k, 0) < 0 && (strings.IndexByte(k, ':') > 0 || k == "xmlns") {
		defer n.SetAttrSpace(k, "") // setAttributeNS says otherwise after it
	}
	renamed := d.renames(n, k)
	n.SetAttr(k, v)
	if renamed != nil {
		renamed()
	}
	if again {
		n.MarkStyle(dom.StyleAttr)
	}
	if k == "value" {
		n.State &^= dom.Typed
	}
	if k == "id" || k == "name" {
		d.names[v] = struct{}{}
		d.nameDoc(n)
		d.tellNames()
	}
	if k == "id" || k == "class" {
		d.invalidateIdx()
	}
	d.also(n, k)
	d.attrChanged(n, k)
}

// dropAttr takes attribute k away from n.
func (d *DOM) dropAttr(n *dom.Node, k string) {
	if k == "is" {
		n.FixIs()
	}
	if together(n, k) {
		d.give(n, k, "", false)
		return
	}
	if n.SetMarked(k, "", false) {
		return
	}
	renamed := d.renames(n, k)
	n.RemoveAttr(k)
	if renamed != nil {
		renamed()
	}
	if k == "style" {
		d.inlineStyle(n) // what was refused before is forgotten
	}
	if k == "id" || k == "class" {
		d.invalidateIdx()
	}
	d.also(n, k)
	d.attrChanged(n, k)
}

// classOp does to n's classes what op says: add, remove, toggle, contains, or on and off,
// which are toggle with a second argument. yes is what the method gives.
func (d *DOM) classOp(n *dom.Node, cop, tok string) (yes, changed bool) {
	// The class is written anew from its set of words, also if tok changes nothing
	// in that (DOMTokenList::UpdateWithTokenSet).
	cur := n.Get("class")
	if cop == "contains" {
		return dom.HasClassWord(cur, tok), false
	}
	if has := dom.HasClassWord(cur, tok); has && cop == "on" || !has && cop == "off" {
		return has, false
	}
	words := classWords(cur)
	at := slices.Index(words, tok)
	if cop == "remove" && !n.HasAttr("class") {
		return false, false
	}
	switch {
	case at < 0 && cop != "remove" && cop != "off":
		words = append(words, tok)
	case at >= 0 && cop != "add" && cop != "on":
		words = slices.Delete(words, at, at+1)
	}
	if next := strings.Join(words, " "); next != cur || !n.HasAttr("class") {
		n.SetAttr("class", next)
		d.invalidateIdx()
		d.attrChanged(n, "class")
		changed = true
	}
	return cop == "add" || cop == "on" || cop == "toggle" && at < 0, changed
}
