package content

import (
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/forms"
	"github.com/darianmavgo/gomium/web/layout"
)

// Autofill puts a value of a person's address or card into n, a text field or a select,
// unless the page doesn't let people write there. The values are what it may be; a field
// takes the first, and a select the option that is one of them, which is returned.
func (p *Page) Autofill(n *dom.Node, values ...string) (option string, ok bool) {
	if len(values) == 0 || values[0] == "" || !p.within(n) || forms.Disabled(n) || n.HasAttr("readonly") {
		return "", false
	}
	if n.Tag != "select" {
		if !isEditableNode(n) {
			return "", false
		}
		text := utf16.Encode([]rune(values[0]))
		if most, err := strconv.Atoi(n.Get("maxlength")); err == nil && most > 0 && len(text) > most {
			text = text[:most]
		}
		p.fillField(n, string(utf16.Decode(text)))
		return "", true
	}
	for _, v := range values {
		for _, o := range layout.Options(n) {
			if v == "" || layout.Disabled(o) || !strings.EqualFold(strings.TrimSpace(dom.OptionValue(o)), v) && !strings.EqualFold(strings.TrimSpace(dom.OptionText(o)), v) {
				continue
			}
			focused := n.State&dom.Focus != 0
			if !focused {
				p.dispatchSimpleEvent(n, "focus", false)
			}
			var res ClickResult
			p.choose(n, o, &res)
			n.State |= dom.Autofilled
			n.MarkStyle(dom.StyleAttr)
			if !focused {
				p.dispatchSimpleEvent(n, "blur", false)
			}
			return dom.OptionValue(o), true
		}
	}
	return "", false
}

// FieldTaken reports whether a field has text that Autofill didn't put there.
func (p *Page) FieldTaken(n *dom.Node) bool {
	return n.Tag != "select" && strings.TrimSpace(nodeValue(n)) != "" && n.State&dom.Autofilled == 0
}

// FieldShown reports whether a person can get to a field.
func (p *Page) FieldShown(n *dom.Node) bool {
	return !p.isUnshown(n) && !forms.Disabled(n) && p.Styles[n].Visibility != "hidden"
}

// TestAddresses are the addresses that a web developer can fill a form with from a list
// at its fields: their names, none if the field isn't for an address, and what fills the
// form with one of them.
type TestAddresses func(field *dom.Node) (names []string, fill func(i int))

// offerTests opens the list of test addresses at n.
func (p *Page) offerTests(n *dom.Node) {
	of := p.outermost().TestAddresses
	if of == nil || n.HasAttr("readonly") || p.FieldTaken(n) {
		return
	}
	names, fill := of(n)
	if len(names) == 0 {
		return
	}
	list := &dom.Node{Type: dom.TypeElement, Tag: "select", Owner: p.Doc}
	at := map[*dom.Node]int{}
	row := func(label string) *dom.Node {
		o := &dom.Node{Type: dom.TypeElement, Tag: "option", Owner: p.Doc}
		o.SetAttr("label", label)
		_ = list.InsertBefore(o, nil)
		return o
	}
	row("Developer tools: test address by country").SetAttr("disabled", "")
	for i, s := range names {
		at[row(s)] = i
	}
	since := time.Now()
	p.menu = &openMenu{sel: list, at: n, pick: func(o *dom.Node) {
		if i, ok := at[o]; ok && time.Since(since) >= loginReady {
			fill(i)
		}
	}}
	p.boxDirty, p.frameDirty = true, true
}
