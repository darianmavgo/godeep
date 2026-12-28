package content

import (
	"slices"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/forms"
	"github.com/darianmavgo/gomium/web/layout"
)

// radioGroup is the radio buttons that n is one of, those that are off left out.
func (p *Page) radioGroup(n *dom.Node) (l []*dom.Node) {
	name, form := n.Get("name"), forms.Form(n)
	if name == "" {
		return []*dom.Node{n}
	}
	p.Doc.Walk(func(o *dom.Node) {
		if isRadio(o) && o.Get("name") == name && !css.Disabled(o) && forms.Form(o) == form {
			l = append(l, o)
		}
	})
	return l
}

func isRadio(n *dom.Node) bool {
	return n != nil && n.Type == dom.TypeElement && n.Tag == "input" && inputType(n) == "radio"
}

// radioPassed reports whether Tab passes over the radio button n, coming from
// cur: a group is one stop, at the button that is on.
func (p *Page) radioPassed(n, cur *dom.Node) bool {
	if !isRadio(n) || n.Get("name") == "" {
		return false
	}
	group := p.radioGroup(n)
	return isRadio(cur) && slices.Contains(group, cur) ||
		!n.HasAttr("checked") && slices.ContainsFunc(group, func(o *dom.Node) bool { return o.HasAttr("checked") })
}

// keyRadio has the arrow keys go through the buttons of a group, and turn on
// the one they come to.
func (p *Page) keyRadio(n *dom.Node, ev KeyInputEvent, res *ClickResult) bool {
	if !isRadio(n) || ev.Shift || p.key.held != (Held{}) {
		return false
	}
	by := map[string]int{"ArrowDown": 1, "ArrowRight": 1, "ArrowUp": -1, "ArrowLeft": -1}[ev.Key]
	if by == 0 {
		return false
	}
	group := p.radioGroup(n)
	at := slices.Index(group, n)
	if at < 0 || len(group) < 2 {
		return true
	}
	to := group[(at+by+len(group))%len(group)]
	p.ring.keys = true
	p.dispatchFocus(n, to)
	p.clickByKey(to, res)
	res.Handled, res.Changed, res.Focus = true, true, to
	return true
}

// chooseMore adds opt to what is chosen in a list that takes several, or takes
// it out again. With upTo it chooses all from the first that is chosen to opt.
func (p *Page) chooseMore(sel, opt *dom.Node, upTo bool, res *ClickResult) {
	if upTo {
		opts := layout.Options(sel)
		to := slices.Index(opts, opt)
		from := slices.IndexFunc(opts, func(o *dom.Node) bool { return o.HasAttr("selected") })
		if from < 0 {
			from = to
		}
		for i, o := range opts {
			o.Pick(i >= min(from, to) && i <= max(from, to) && !layout.Disabled(o))
		}
	} else {
		opt.Pick(!opt.HasAttr("selected"))
	}
	p.Changed()
	res.Changed = true
	p.dispatchSimpleEvent(sel, "input", true)
	p.dispatchSimpleEvent(sel, "change", true)
	p.consumePending(res)
}
