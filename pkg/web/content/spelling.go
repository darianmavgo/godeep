package content

import (
	"errors"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/darianmavgo/gomium/web/css"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/forms"
)

// Text that is marked as misspelled. Only the developer tools do that here.

// Misspelled is a part of the text of an element that is marked.
type Misspelled struct {
	kind     string // spelling-error or grammar-error
	from, to point  // of a field: in what is typed in it
}

var errUnknownMark = errors.New("Unknown marker type")
var errEnd = errors.New("End is beyond the element's text")

// MarkText marks the characters from start to end, in UTF-16 units, of what n shows, as kind:
// spelling or grammar. The errors are those of Chromium's DOM.setTextMarker.
func (p *Page) MarkText(n *dom.Node, kind string, start, end int) (*Misspelled, error) {
	p.ensureBox()
	known := kind == "spelling" || kind == "grammar"
	if fieldOfText(n) {
		size := len(utf16.Encode([]rune(forms.Value(n))))
		err := inText(start, end, size, size)
		if err != nil {
			return nil, err
		} else if !known {
			return nil, errUnknownMark
		}
		return p.mark(&Misspelled{kind + "-error", point{n, start}, point{n, end}}), nil
	}
	at, ends := p.places(n)
	if err := inText(start, end, len(at), len(at)+ends); err != nil {
		return nil, err
	} else if !known {
		return nil, errUnknownMark
	}
	if at[end-1] == at[min(end, len(at)-1)] && end < len(at) { // between two line breaks
		return nil, errEnd
	}
	m := &Misspelled{kind: kind + "-error", from: at[start], to: at[end-1]}
	m.to.off++
	return p.mark(m), nil
}

func (p *Page) mark(m *Misspelled) *Misspelled {
	p.misspelled = append(p.misspelled, m)
	p.LightsChanged()
	return m
}

// inText refuses what isn't in a text of size units, and total with the line breaks after it.
func inText(start, end, size, total int) error {
	if size == 0 || start > total {
		return errors.New("Start is beyond the element's text")
	} else if end > size {
		return errEnd
	}
	return nil
}

func fieldOfText(n *dom.Node) bool {
	if n.NS == "" && n.Tag == "input" {
		switch forms.Type(n) {
		case "text", "search", "tel", "url", "email", "password", "number":
			return true
		}
	}
	return n.NS == "" && n.Tag == "textarea"
}

// UnmarkText takes a mark away.
func (p *Page) UnmarkText(m *Misspelled) {
	if i := slices.Index(p.misspelled, m); i >= 0 {
		p.misspelled = slices.Delete(p.misspelled, i, i+1)
		p.LightsChanged()
	}
}

// replacedText are the elements that count as a character.
var replacedText = map[string]bool{"img": true, "video": true, "audio": true, "iframe": true, "button": true, "input": true, "select": true, "textarea": true, "fieldset": true, "output": true, "legend": true, "meter": true, "progress": true}

func block(st *css.Style) bool {
	return !strings.HasPrefix(st.Display, "inline") && st.Display != "contents" && !strings.HasPrefix(st.Display, "ruby")
}

// places is where each UTF-16 unit of what n shows is, as Blink's TextIterator goes through
// it, and how many line breaks come after it. A line break between blocks has
// the place behind what is before it.
func (p *Page) places(n *dom.Node) (at []point, ends int) {
	last := point{n, 0}
	due, space, begun := 0, point{}, false
	put := func(q point) {
		if due > 0 && len(at) > 0 {
			for ; due > 0; due-- {
				at = append(at, point{last.n, last.off + 1})
			}
		} else if space.n != nil && begun {
			at = append(at, space)
		}
		due, space, begun = 0, point{}, true
		at, last = append(at, q), q
	}
	edge := func(k *dom.Node, end bool) {
		st := p.Styles[k]
		if k == n || k.Type != dom.TypeElement || st == nil || !p.displayed(k) {
			return
		}
		switch {
		case k.Tag == "br":
			if !end {
				space = point{}
				put(point{k, 0})
				begun = false
			}
		case replacedText[k.Tag] && k.NS == "" && !end:
			if st.Visibility != "hidden" && st.Visibility != "collapse" {
				if block(st) {
					due = max(due, 1)
				}
				put(point{k, 0})
			}
		case block(st):
			due = max(due, 1)
			if end && k.Tag == "p" {
				due = 2
			}
		}
	}
	p.between(point{n, 0}, point{n, len(n.Children)}, visitor{
		enter: func(k *dom.Node) { edge(k, false) },
		leave: func(k *dom.Node) { edge(k, true) },
		text: func(k *dom.Node, a, b int) {
			st := p.Styles[k.Parent]
			if st == nil || !p.displayed(k.Parent) || st.Visibility == "hidden" || st.Visibility == "collapse" {
				return
			}
			keep, lines := p.keepsSpace(k.Parent)
			unit := 0
			for _, r := range k.Text {
				switch {
				case !keep && (r == ' ' || r == '\t' || r == '\r' || r == '\f' || r == '\n' && !lines):
					if space.n == nil {
						space = point{k, unit}
					}
				default:
					put(point{k, unit})
					if r > 0xffff {
						unit++
						at = append(at, point{k, unit})
						last = point{k, unit}
					}
				}
				unit++
			}
		},
	})
	if len(at) == 0 {
		due = 0
	}
	return at, due
}
