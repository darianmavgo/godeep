package content

import (
	"strconv"
	"strings"
	"time"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
	"godeep/pkg/web/forms"
	"godeep/pkg/web/layout"
)

// dateEdit is the parts of the date or time field n, for keys.
func (p *Page) dateEdit(n *dom.Node) *dom.DateEdit {
	if n.Date == nil {
		n.Date = &dom.DateEdit{Parts: forms.DateValues(forms.Type(n), n.Get("value"))}
	}
	return n.Date
}

// toPart has the keys go to a part of n, and reports whether there is one.
func (p *Page) toPart(n *dom.Node, at int) bool {
	d := p.dateEdit(n)
	d.Typed = ""
	if at < 0 || at >= len(d.Parts) {
		return false
	}
	d.At = at
	p.Changed()
	return true
}

// partLimits are the least and the greatest value of a part, and how many
// digits it takes.
func partLimits(kind byte) (lo, hi, digits int) {
	switch kind {
	case 'Y':
		return 1, 275760, 6
	case 'M', 'N', 'h':
		return 1, 12, 2
	case 'D':
		return 1, 31, 2
	case 'W':
		return 1, 53, 2
	case 'm':
		return 0, 59, 2
	}
	return 0, 1, 1
}

// keyDate handles a key for the date or time field n.
func (p *Page) keyDate(n *dom.Node, ev KeyInputEvent, res *ClickResult) {
	if css.Disabled(n) || ev.Paste {
		return
	}
	d := p.dateEdit(n)
	switch ev.Key {
	case "ArrowLeft":
		p.toPart(n, d.At-1)
		return
	case "ArrowRight":
		p.toPart(n, d.At+1)
		return
	}
	if n.HasAttr("readonly") {
		return
	}
	kind := forms.DateKinds(forms.Type(n))[d.At]
	lo, hi, digits := partLimits(kind)
	was, v := d.Parts[d.At], d.Parts[d.At]
	next := false
	switch ev.Key {
	case "ArrowUp", "ArrowDown":
		d.Typed = ""
		up := ev.Key == "ArrowUp"
		switch {
		case was < 0 && kind == 'Y':
			v = time.Now().Year()
		case was < 0 && up, up && was >= hi:
			v = lo
		case was < 0, !up && was <= lo:
			v = hi
		case up:
			v++
		default:
			v--
		}
		if kind == 'h' && (up && was == 11 || !up && was == 12) { // noon or midnight is passed
			d.Parts[len(d.Parts)-1] = max(0, min(1, 1-d.Parts[len(d.Parts)-1]))
		}
	case "Backspace", "Delete":
		d.Typed, v = "", -1
	case "":
		for _, r := range strings.ToLower(ev.Text) {
			digit := r >= '0' && r <= '9'
			switch {
			case kind == 'p':
				if r == 'a' {
					v = 0
				} else if r == 'p' {
					v = 1
				}
			case kind == 'N':
				if d.Typed += string(r); d.Typed == strings.Repeat(string(r), len(d.Typed)) && !digit {
					d.Typed = string(r) // goes through those with that letter
				}
				if m := monthNamed(d.Typed, v); m > 0 {
					v = m
				}
			case digit && !next:
				d.Typed += string(r)
				x, _ := strconv.Atoi(d.Typed)
				if v = min(x, hi); x < lo {
					v = -1
				} else if kind == 'h' && x > 12 { // of 24
					v = (min(x, 24)+11)%12 + 1
					d.Parts[len(d.Parts)-1] = 1
				}
				next = len(d.Typed) >= digits || x*10 > hi
			}
		}
	default:
		return
	}
	res.Changed = true
	if v != was {
		p.setPart(n, v)
	}
	if next {
		p.toPart(n, d.At+1)
		d.Typed = ""
	}
	p.Changed()
}

// monthNamed is the month that starts with what was typed, or has it as its
// number, 0 for none. After one letter the search goes on behind the month now.
func monthNamed(typed string, now int) int {
	from := max(now, 1) - 1
	if len(typed) == 1 {
		from++
	}
	for i := range 12 {
		m := time.Month((from+i)%12 + 1)
		if strings.HasPrefix(strings.ToLower(m.String()), typed) {
			return int(m)
		}
	}
	if m, _ := strconv.Atoi(typed); m >= 1 && m <= 12 {
		return m
	}
	return 0
}

// setPart gives the part of n that keys go to another value, -1 for none, and
// tells the page if the field has another value by that.
func (p *Page) setPart(n *dom.Node, v int) {
	d := p.dateEdit(n)
	d.Parts[d.At] = v
	was, now := forms.Value(n), forms.DateValue(forms.Type(n), d.Parts)
	p.closeBubble()
	n.State |= dom.Typed
	setNodeValue(n, now)
	n.Date = d // which a new value takes away
	p.Changed()
	if now != was {
		p.dispatchSimpleEvent(n, "input", true)
		p.dispatchSimpleEvent(n, "change", true)
	}
}

// pressDate has the keys go to the part of n that the button went down on.
func (p *Page) pressDate(n *dom.Node, docX float64) {
	p.LayoutBox(p.viewportW, n)
	p.toPart(n, layout.DatePartAt(p.boxIndex().Box(n), docX))
}

// tabDate has Tab go on to the next part of n, or back to the one before, and
// reports whether there is one.
func (p *Page) tabDate(n *dom.Node, back bool) bool {
	if n == nil || !layout.IsDate(n) || css.Disabled(n) {
		return false
	}
	if back {
		return p.toPart(n, p.dateEdit(n).At-1)
	}
	return p.toPart(n, p.dateEdit(n).At+1)
}

// stepNumber is an arrow key in the number field n.
func (p *Page) stepNumber(n *dom.Node, up bool) bool {
	if css.Disabled(n) || n.HasAttr("readonly") {
		return false
	}
	v, ok := forms.Step(n, up)
	if !ok || p.dispatchInputEvent(n, "beforeinput", "insertText", &v) {
		return false
	}
	p.setField(n, v)
	p.entered.n = nil // it is told of right away
	p.dispatchSimpleEvent(n, "input", true)
	p.dispatchSimpleEvent(n, "change", true)
	return true
}

// FieldValue is the value of an input as scripts and sites get it.
func (p *Page) FieldValue(n *dom.Node) string {
	if isRange(n) {
		v, _ := layout.RangeValue(n)
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return forms.Value(n)
}
