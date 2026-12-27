package dom

import "strings"

// What a form control holds now is in its attributes (value, checked, selected)
// (for a textarea too, whose text says what it holds before that). Once that is
// not what the markup says any more, because the person or a script has changed
// it, the node also keeps the attribute as it is in the markup: a reset goes
// back to it, and scripts read and change it as the attribute.

// SetLive changes what a control holds: name is value, checked or selected,
// and on says whether it has the attribute.
func (n *Node) SetLive(name, v string, on bool) {
	if name == "value" {
		n.unfill()
		n.Date = nil
	}
	if _, ok := n.marked[name]; !ok {
		if n.marked == nil {
			n.marked = map[string]*string{}
		}
		if old, has := n.Attr[name]; has {
			n.marked[name] = &old
		} else {
			n.marked[name] = nil
		}
	}
	if on {
		n.SetAttr(name, v)
	} else {
		n.RemoveAttr(name)
	}
}

// Marked is the attribute name as it is in the markup.
func (n *Node) Marked(name string) (v string, ok bool) {
	if m, kept := n.marked[name]; kept {
		if m == nil {
			return "", false
		}
		return *m, true
	}
	return n.Get(name), n.HasAttr(name)
}

// SetMarked changes the attribute in the markup alone and reports true if the
// control holds something of its own.
func (n *Node) SetMarked(name, v string, on bool) bool {
	if _, kept := n.marked[name]; !kept {
		return false
	}
	n.marked[name] = nil
	if on {
		n.marked[name] = &v
	}
	return true
}

// MarkedNames is AttrNames for the markup.
func (n *Node) MarkedNames() []string {
	names := n.AttrNames()
	if n.marked == nil {
		return names
	}
	out := names[:0]
	for _, k := range names {
		if _, ok := n.Marked(k); ok {
			out = append(out, k)
		}
	}
	for _, k := range [...]string{"value", "checked", "selected"} {
		if m := n.marked[k]; m != nil && !n.HasAttr(k) {
			out = append(out, k)
		}
	}
	return out
}

// MarkedCount is the number of MarkedNames.
func (n *Node) MarkedCount() int {
	if n.marked == nil {
		return len(n.Attr)
	}
	return len(n.MarkedNames())
}

// MarkedText is the text that a textarea has in the markup.
func (n *Node) MarkedText() string {
	text := ""
	for _, c := range n.Children {
		if c.Type == TypeText {
			text += c.Text
		}
	}
	return text
}

var oneBreak = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// AreaText is the text that a textarea holds.
func (n *Node) AreaText() string {
	if n.HasAttr("value") && n.Holds("value") {
		return n.Get("value")
	}
	return oneBreak.Replace(n.MarkedText())
}

// ResetLive makes the control hold what the markup says.
func (n *Node) ResetLive() {
	n.unfill()
	n.Date = nil
	was := n.marked
	n.marked = nil
	for name, m := range was {
		switch {
		case m == nil:
			n.RemoveAttr(name)
		default:
			n.SetAttr(name, *m)
		}
	}
	if n.State&(Typed|Mixed) != 0 {
		n.State &^= Typed | Mixed
		n.MarkStyle(StyleAttr)
	}
}

// unfill ends that n is filled in by a saved password.
func (n *Node) unfill() {
	n.Suggested = ""
	if n.State&Autofilled != 0 {
		n.State &^= Autofilled
		n.MarkStyle(StyleAttr)
	}
}

// LiveValue reports whether the person or a script has given n its value.
func (n *Node) LiveValue() bool {
	_, ok := n.marked["value"]
	return ok
}

// DropLive makes the control hold what the markup says for name.
func (n *Node) DropLive(name string) {
	m, ok := n.marked[name]
	if !ok {
		return
	}
	delete(n.marked, name)
	if m == nil {
		n.RemoveAttr(name)
	} else {
		n.SetAttr(name, *m)
	}
}

// Holds reports whether the control holds a name of its own by now, which the
// markup doesn't change any more.
func (n *Node) Holds(name string) bool { _, kept := n.marked[name]; return kept }
