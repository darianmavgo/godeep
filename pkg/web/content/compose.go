package content

import (
	"unicode/utf8"

	"github.com/darianmavgo/gomium/web/dom"
)

// Composing: an input method writes text that it still changes, until it commits it
// (blink's input_method_controller.cc). The part of a field that is being composed is
// here; that of an element that can be edited is in prelude/23_edit.js.

type composing struct {
	field    *dom.Node // nil: nothing is composed in a field
	from, to int       // what of its text, in characters
	text     string    // which is this
	host     *dom.Node // the element that can be edited where something is
}

// Compose has an input method put text where the caret is, or in place of what it has
// composed so far. from and to are what of the text is selected then, in UTF-16 units.
// over, if not nil, are the units of the field that a new composition takes the place of.
func (p *Page) Compose(focused *dom.Node, text string, from, to int, over *[2]int) ClickResult {
	return p.compose(focused, text, from, to, over, false)
}

// Commit puts text that is final in place of what is composed. Without that it is
// typed there.
func (p *Page) Commit(focused *dom.Node, text string) ClickResult {
	if p == nil || p.Doc == nil {
		return ClickResult{}
	}
	if f := p.frames[focused]; f != nil && f.page != nil {
		var res ClickResult
		p.frameResult(focused, f, f.page.Commit(f.focus, text), &res)
		return res
	}
	if p.composes(focused) {
		return p.compose(focused, text, 0, 0, nil, true)
	}
	if text == "" || !p.Typing(focused) {
		return ClickResult{}
	}
	return p.KeyInput(focused, KeyInputEvent{Text: text, Told: true, Down: true})
}

// composes reports whether something is composed in n, that scripts haven't changed.
func (p *Page) composes(n *dom.Node) bool {
	c := &p.composing
	if n == nil {
		return false
	}
	if c.host == n {
		v, err := p.Runtime.Call("__composes")
		return err == nil && v == true
	}
	if c.field != n {
		return false
	}
	t := []rune(p.editing(n).text)
	return c.to <= len(t) && string(t[c.from:c.to]) == c.text
}

func (p *Page) compose(n *dom.Node, text string, from, to int, over *[2]int, last bool) (res ClickResult) {
	if p == nil || p.Doc == nil {
		return res
	}
	if f := p.frames[n]; f != nil && f.page != nil {
		p.frameResult(n, f, f.page.compose(f.focus, text, from, to, over, last), &res)
		return res
	}
	if !p.Typing(n) || n.HasAttr("readonly") {
		return res
	}
	p.touched()
	p.usedHere()
	res.Handled, res.Focus = true, n
	if EditHost(n) == n {
		if p.EnsureJS() == nil && p.JSDOM != nil {
			a, b := -1, -1
			if over != nil {
				a, b = over[0], over[1]
			}
			p.composing = composing{host: n}
			if v, err := p.Runtime.Call("__compose", p.JSDOM.ID(n), text, from, to, a, b, last); err == nil && v == true {
				p.sel.stale, p.frameDirty, p.area.reveal = true, true, true
				res.Changed = true
			}
		}
	} else if isEditableNode(n) {
		p.composeField(n, text, from, to, over, last)
		res.Changed = true
	}
	res.Changed = p.ConsumeDOMChanged() || res.Changed
	if !p.consumePending(&res) && res.Changed && EditHost(n) == n {
		p.revealCaret(&res)
	}
	return res
}

func (p *Page) composeField(n *dom.Node, text string, from, to int, over *[2]int, last bool) {
	c, e := &p.composing, p.editing(n)
	begins := !p.composes(n)
	if begins {
		if text == "" {
			return
		}
		if over != nil {
			p.SetFieldSelection(n, over[0], over[1], false)
		}
		t := []rune(e.text)
		*c = composing{field: n, from: min(e.from, len(t)), to: min(e.to, len(t))}
		c.text = string(t[c.from:c.to])
		p.composeEvent(n, "compositionstart", c.text)
	}
	last = last || text == ""
	if !begins { // what is composed is chosen until it changes
		before := []rune(e.text)
		start := len16(string(before[:c.from]))
		p.SetFieldSelection(n, start, start+len16(c.text), false)
	}
	p.composeEvent(n, "compositionupdate", text)
	p.inputEvent(n, "beforeinput", "insertCompositionText", &text, true)
	if !p.composes(n) { // a script has changed the text, or taken the focus away
		p.composing = composing{}
		return
	}
	now := change{from: c.from, to: c.to, text: text, kind: "insertCompositionText", data: &text}
	if last {
		if now.fit(n, e.text); now.text == "" {
			now.data = nil
		}
		if p.composeEvent(n, "textInput", now.text) {
			now.text, now.data = c.text, nil
		}
	}
	past := len(e.past)
	p.apply(n, now)
	if !begins && len(e.past) > past && past > 0 { // all of it is undone in one step
		e.past = e.past[:past]
	}
	c.to, c.text = c.from+utf8.RuneCountInString(now.text), now.text
	if !last {
		start := len16(string([]rune(e.text)[:c.from]))
		p.SetFieldSelection(n, max(0, start+from), max(0, start+to), false)
	}
	p.inputEvent(n, "input", now.kind, now.data, true)
	if last && p.composing.field == n {
		p.composing = composing{}
		p.composeEvent(n, "compositionend", text)
	}
}

// endComposing leaves what is composed as it is.
func (p *Page) endComposing() {
	c := p.composing
	if p.composing = (composing{}); c.field != nil {
		p.composeEvent(c.field, "compositionend", c.text)
	} else if c.host != nil && p.Runtime != nil {
		_, _ = p.Runtime.Call("__composed")
	}
}

// composeEvent tells scripts, and reports whether they prevented it.
func (p *Page) composeEvent(n *dom.Node, typ, data string) bool {
	if p.Runtime == nil || p.JSDOM == nil {
		return false
	}
	v, err := p.Runtime.Call("__interactCompose", p.JSDOM.ID(n), typ, data)
	return err == nil && v == true
}
