package dom

import (
	"strconv"
	"strings"
)

// What belongs together among form controls: the options of a select, of which
// one is chosen, the radio buttons of a group, of which one is on, and the
// fields of a form. The rules are those of the HTML standard, as Chromium
// applies them: at once, wherever a node comes, goes or changes.
//
// An option that is chosen has the attribute selected. Until the person or a
// script chooses, that follows the markup (Node.ruled).

func (n *Node) html(tag string) bool {
	return n != nil && n.Type == TypeElement && n.Tag == tag && n.NS == ""
}

// SelectOf is the select that the option o is one of, or nil.
func SelectOf(o *Node) *Node {
	groups := 0
	for up := o.Parent; up != nil && up.Type == TypeElement; up = up.Parent {
		if up.NS != "" {
			continue
		}
		switch up.Tag {
		case "select":
			return up
		case "option", "hr", "datalist":
			return nil
		case "optgroup":
			if groups++; groups > 1 {
				return nil
			}
		}
	}
	return nil
}

// GroupOf is the optgroup around the option o, or nil.
func GroupOf(o *Node) *Node {
	for up := o.Parent; up != nil && up.Type == TypeElement; up = up.Parent {
		if up.NS != "" {
			continue
		}
		switch up.Tag {
		case "optgroup":
			return up
		case "select", "option", "hr", "datalist":
			return nil
		}
	}
	return nil
}

// OptionOff reports whether o, or the group around it, is disabled.
func OptionOff(o *Node) bool {
	if o.HasAttr("disabled") {
		return true
	}
	g := GroupOf(o)
	return g != nil && g.HasAttr("disabled")
}

// EachOption calls f with the options of a select in their order, as long as it
// returns true.
func (sel *Node) EachOption(f func(*Node) bool) { eachOption(sel, false, f) }

func eachOption(n *Node, grouped bool, f func(*Node) bool) bool {
	for _, c := range n.Children {
		if c.Type != TypeElement {
			continue
		}
		in := grouped
		if c.NS == "" {
			switch c.Tag {
			case "option":
				if !f(c) {
					return false
				}
				continue
			case "select", "hr", "datalist":
				continue
			case "optgroup":
				if grouped {
					continue
				}
				in = true
			}
		}
		if !eachOption(c, in, f) {
			return false
		}
	}
	return true
}

// Options are the options of a select, in their order.
func (sel *Node) Options() (l []*Node) {
	sel.EachOption(func(o *Node) bool { l = append(l, o); return true })
	return l
}

// ChosenOption is the first option of a select that is chosen, or nil.
func (sel *Node) ChosenOption() (chosen *Node) {
	sel.EachOption(func(o *Node) bool {
		if o.HasAttr("selected") {
			chosen = o
		}
		return chosen == nil
	})
	return chosen
}

func (sel *Node) size() int {
	digits := strings.TrimLeft(sel.Get("size"), " \t\n\f\r")
	digits = strings.TrimPrefix(digits, "+")
	end := 0
	for end < len(digits) && digits[end] >= '0' && digits[end] <= '9' {
		end++
	}
	v, _ := strconv.ParseInt(digits[:end], 10, 32)
	return int(v)
}

// pick makes o chosen or not, by the rules of its select.
func (o *Node) pick(on bool) {
	if o.HasAttr("selected") == on {
		return
	}
	if _, kept := o.marked["selected"]; !kept {
		o.ruled = true
	}
	o.SetLive("selected", "", on)
}

// touch notes that the person or a script has decided about o.
func (o *Node) touch() {
	if _, kept := o.marked["selected"]; !kept {
		v, on := o.Attr["selected"]
		o.SetLive("selected", v, on)
	}
	o.ruled = false
}

func (sel *Node) others(keep *Node) {
	for _, o := range sel.Options() {
		if o != keep {
			o.pick(false)
		}
	}
}

// settle has a select that takes one option have one: the last that is
// chosen, or if it is a menu the first that can be.
func (sel *Node) settle(removed bool) {
	sel.settled = true
	if sel.HasAttr("multiple") {
		return
	}
	var first, last *Node
	sel.EachOption(func(o *Node) bool {
		if o.HasAttr("selected") {
			if last != nil {
				last.pick(false)
			}
			last = o
		}
		if first == nil && !OptionOff(o) {
			first = o
			return !removed
		}
		return true
	})
	if last == nil && first != nil && sel.size() <= 1 {
		first.pick(true)
	}
}

// Choose makes o the option of a select, and no other; nil is none.
func (sel *Node) Choose(o *Node) {
	sel.settled = true
	if o != nil {
		o.pick(true)
		o.touch()
	}
	sel.others(o)
}

// Pick makes the option o of a list that takes several chosen or not.
func (o *Node) Pick(on bool) {
	o.pick(on)
	o.touch()
}

// ResetOptions has a select choose what its markup says.
func (sel *Node) ResetOptions() {
	for _, o := range sel.Options() {
		o.ResetLive()
		o.ruled = false
	}
	sel.settle(false)
}

// Start makes a new option chosen or not, as if its markup said so.
func (o *Node) Start(on bool) { o.follow(on) }

// Freed is that a group or an option is no longer disabled: its select may need
// an option.
func (n *Node) Freed() {
	sel := n
	if n.html("option") {
		sel = SelectOf(n)
	} else {
		for sel != nil && !sel.html("select") {
			sel = sel.Parent
		}
	}
	if sel != nil && sel.settled && sel.ChosenOption() == nil {
		sel.settle(false)
	}
}

// SetSelected is what option.selected = on does.
func (o *Node) SetSelected(on bool) {
	was, sel := o.HasAttr("selected"), SelectOf(o)
	o.follow(on)
	if sel == nil || was != o.HasAttr("selected") {
		o.touch()
	}
}

// follow makes o chosen or not, and then its select what follows from that.
func (o *Node) follow(on bool) {
	if o.HasAttr("selected") == on {
		return
	}
	o.pick(on)
	sel := SelectOf(o)
	switch {
	case sel == nil || sel.HasAttr("multiple"):
	case on:
		sel.others(o)
	case sel.size() <= 1:
		sel.settle(false)
	}
}

// markSelected is that the markup of o gets or loses the attribute selected.
func (o *Node) markSelected(v string, on bool) {
	_, had := o.Marked("selected")
	_, kept := o.marked["selected"]
	if on != had && (!kept || o.ruled) {
		o.follow(on)
	}
	if !o.SetMarked("selected", v, on) {
		if on {
			o.SetAttr("selected", v)
		} else {
			o.RemoveAttr("selected")
		}
	} else if o.ruled && o.HasAttr("selected") == on { // the same again
		delete(o.marked, "selected")
		o.ruled = false
		if on {
			o.SetAttr("selected", v)
		}
	}
}

// came does what follows from l being in the tree now.
func came(l []*Node) {
	last := map[*Node]*Node{} // the last new option that is chosen, of a select
	var buttons []*Node
	defer func() {
		for sel, o := range last {
			sel.others(o)
		}
		for i := len(buttons) - 1; i >= 0; i-- { // the last of a group that is on stays so
			buttons[i].JoinGroup()
		}
	}()
	var walk func(n *Node)
	walk = func(n *Node) {
		if n.Type == TypeElement && n.NS == "" {
			switch n.Tag {
			case "option":
				sel := SelectOf(n)
				switch {
				case sel == nil:
				case !sel.settled:
					sel.settle(false)
				case n.HasAttr("selected"):
					if !sel.HasAttr("multiple") {
						last[sel] = n
					}
				case !sel.HasAttr("multiple") && sel.size() <= 1 && !OptionOff(n) && sel.ChosenOption() == nil:
					sel.settle(false)
				}
				return
			case "select":
				if !n.settled {
					n.settle(false)
				}
				return
			case "input":
				if n.radio() && (n.ShadowRootNode().Type == TypeDocument || n.Form() != nil) { // else each is by itself
					buttons = append(buttons, n)
				}
				return
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	for _, n := range l {
		walk(n)
	}
}

// goes returns what is to do once n, which is in the tree, is out of it.
func (n *Node) goes() func() {
	var sel *Node
	chosen := false
	if n.Type == TypeElement {
		for up := n.Parent; up != nil && up.Type == TypeElement; up = up.Parent {
			if up.html("select") {
				sel = up
				break
			}
		}
	}
	if sel != nil {
		was := sel.ChosenOption()
		chosen = was != nil && n.Contains(was)
	}
	owned := n.Document().owned()
	var top *Node
	if owned {
		top = n.Root()
	}
	return func() {
		if sel != nil && sel.settled && (chosen || !sel.HasAttr("multiple") && sel.size() <= 1 && sel.ChosenOption() == nil) {
			sel.settle(chosen)
		}
		if owned {
			for _, t := range []*Node{n, top} {
				t.Walk(func(c *Node) {
					if c.InForm != nil && c.InForm.Root() != t {
						c.InForm = nil
					}
				})
			}
		}
	}
}

func (doc *Node) owned() bool { return doc != nil && doc.strayFields }

// Listed reports whether n is a control that a form lists.
func (n *Node) Listed() bool {
	if n.Type != TypeElement || n.NS != "" {
		return false
	}
	switch n.Tag {
	case "button", "fieldset", "input", "object", "output", "select", "textarea":
		return true
	}
	return n.IsField()
}

// Form is the form that n belongs to, or nil: the one its attribute form names,
// the one that the parser was in, or the one around it.
func (n *Node) Form() *Node {
	if n.HasAttr("form") && (n.Listed() || strings.Contains(n.Tag, "-")) && n.ShadowRootNode().Type == TypeDocument {
		id := n.Get("form")
		if id == "" {
			return nil
		}
		if f := n.Root().ByID(id); f.html("form") {
			return f
		}
		return nil
	}
	if n.InForm != nil && n.InForm.Root() == n.Root() {
		return n.InForm
	}
	for up := n.Parent; up != nil; up = up.Parent {
		if up.html("form") {
			return up
		}
	}
	return nil
}

func (n *Node) radio() bool { return n.html("input") && strings.EqualFold(n.Get("type"), "radio") }

// OnInGroup is the button of the group of n, not n itself, that is on.
func (n *Node) OnInGroup() (on *Node) {
	n.Group(func(o *Node) {
		if o.HasAttr("checked") {
			on = o
		}
	})
	return on
}

// Group calls f with the other radio buttons of the group of n.
func (n *Node) Group(f func(*Node)) {
	name := n.Get("name")
	if name == "" || !n.radio() {
		return
	}
	form := n.Form()
	n.Root().Walk(func(o *Node) {
		if o != n && o.radio() && o.Get("name") == name && o.Form() == form {
			f(o)
		}
	})
}

// JoinGroup turns the other radio buttons of the group of n off if n is on.
func (n *Node) JoinGroup() {
	if !n.HasAttr("checked") {
		return
	}
	n.Group(func(o *Node) {
		if o.HasAttr("checked") {
			o.SetLive("checked", "", false)
		}
	})
}

// SetChecked is what input.checked = on does.
func (n *Node) SetChecked(on bool) {
	v := n.Get("checked")
	n.SetLive("checked", v, on)
	n.JoinGroup()
	n.Group(func(o *Node) { o.MarkStyle(StyleAttr) }) // whether one is on
}

// Give changes the attribute name of n in the markup, and what the controls that
// belong together hold with it.
func (n *Node) Give(name, v string, on bool) {
	if n.html("option") && name == "selected" {
		n.markSelected(v, on)
		return
	}
	var chosen *Node
	size := 0
	if n.html("select") {
		chosen, size = n.ChosenOption(), n.size()
	}
	if !n.SetMarked(name, v, on) {
		if on {
			n.SetAttr(name, v)
		} else {
			n.RemoveAttr(name)
		}
	}
	switch {
	case n.html("input"):
		switch name {
		case "checked", "type", "name", "form":
			n.JoinGroup()
		}
	case n.html("select") && n.settled:
		switch name {
		case "multiple":
			if n.HasAttr("multiple") {
				break
			}
			if chosen != nil {
				n.others(chosen)
			} else {
				n.settle(false)
			}
		case "size":
			if n.size() != size {
				n.settle(false)
			}
		}
	}
}

func htmlSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\f' || r == '\r'
}

// OptionText is the text of an option, without that of scripts in it.
func OptionText(o *Node) string {
	var b strings.Builder
	var walk func(n *Node)
	walk = func(n *Node) {
		for _, c := range n.Children {
			switch {
			case c.Type == TypeText:
				b.WriteString(c.Text)
			case c.Type == TypeElement && !(c.Tag == "script" && (c.NS == "" || c.NS == "svg")):
				walk(c)
			}
		}
	}
	walk(o)
	return strings.Join(strings.FieldsFunc(b.String(), htmlSpace), " ")
}

// OptionValue is what a form sends for an option.
func OptionValue(o *Node) string {
	if v, ok := o.Attr["value"]; ok {
		return v
	}
	return OptionText(o)
}

// Controls are the fields that a form lists. Pictures that send it aren't.
func (form *Node) Controls() (l []*Node) {
	form.Root().Walk(func(n *Node) {
		if n.Listed() && n.Form() == form && !(n.Tag == "input" && strings.EqualFold(n.Get("type"), "image")) {
			l = append(l, n)
		}
	})
	return l
}

func labelable(n *Node) bool {
	if n.Type != TypeElement || n.NS != "" {
		return false
	}
	switch n.Tag {
	case "button", "meter", "output", "progress", "select", "textarea":
		return true
	case "input":
		return !strings.EqualFold(n.Get("type"), "hidden")
	}
	return n.IsField()
}

// Labels are the labels of n, in their order.
func (n *Node) Labels() (l []*Node) {
	if !labelable(n) {
		return nil
	}
	root := n.Root()
	id := n.Get("id")
	byID := id != "" && n.ShadowRootNode().Type != TypeElement && root.ByID(id) == n
	root.Walk(func(c *Node) {
		if !c.html("label") {
			return
		}
		if c.HasAttr("for") {
			if byID && c.Get("for") == id {
				l = append(l, c)
			}
			return
		}
		if c.Contains(n) && firstLabelable(c) == n {
			l = append(l, c)
		}
	})
	return l
}

func firstLabelable(n *Node) *Node {
	for _, c := range n.Children {
		if labelable(c) {
			return c
		}
		if f := firstLabelable(c); f != nil {
			return f
		}
	}
	return nil
}
