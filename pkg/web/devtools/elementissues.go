package devtools

import (
	"strconv"
	"strings"
	"time"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/dom"
)

// Issues of single elements: pictures that load late and have no size, and what can be
// used by itself inside of a summary (blink's html_image_element.cc and
// html_summary_element.cc). Chromium notes them as they come to be; here a page is
// looked at once the tools are open, so what has gone again by then isn't told.

// elementsThrottle is how long a page may go on changing before it is looked at.
const elementsThrottle = 100 * time.Millisecond

// seenElements is what has been told of a page. It is the key of its watch as well.
type seenElements struct {
	pictures map[*dom.Node]bool // that load late: Chromium looks at each once
	others   map[*dom.Node]bool
	within   map[*dom.Node]string // what was looked at in summaries, with its attributes
	waits    bool
	last     time.Time // when it was looked at after a change
}

// watchElements looks at p and at what is in its frames.
func (a *audits) watchElements(p *content.Page) {
	if p == nil || p.Doc == nil {
		return
	}
	if a.elements == nil {
		a.elements = map[*content.Page]*seenElements{}
	}
	if a.elements[p] == nil {
		at := &seenElements{pictures: map[*dom.Node]bool{}, others: map[*dom.Node]bool{}, within: map[*dom.Node]string{}}
		a.elements[p] = at
		a.lookAt(p, at)
		p.Watch(at, func() {
			if at.waits || p.Runtime == nil {
				return
			}
			at.waits = true
			p.Runtime.After(max(0, elementsThrottle-time.Since(at.last)), func() {
				at.waits, at.last = false, time.Now()
				if a.elements[p] == at && p.Doc != nil {
					a.lookAt(p, at)
					p.Frames(func(_ *dom.Node, sub *content.Page) { a.watchElements(sub) })
				}
			})
		})
	}
	p.Frames(func(_ *dom.Node, sub *content.Page) { a.watchElements(sub) })
}

// lookAgain looks at the pages that have changed and wait for that.
func (a *audits) lookAgain() {
	for p, at := range a.elements {
		if p.Doc != nil {
			p.ComputedStyle(p.Doc, "display") // the styles are up to date then
			a.lookAt(p, at)
		}
	}
}

func (a *audits) leaveElements() {
	for p, at := range a.elements {
		p.Watch(at, nil)
	}
	a.elements = nil
}

func (a *audits) lookAt(p *content.Page, at *seenElements) {
	var asks []*dom.Node // that may show a popover
	p.Doc.WalkShadow(func(n *dom.Node) {
		if n.Type != dom.TypeElement {
			return
		}
		if (n.HasAttr("interestfor") || n.HasAttr("popovertarget") || n.HasAttr("commandfor")) && a.interest[n] != "told" {

			asks = append(asks, n)
		}
		if n.Tag == "img" && !at.pictures[n] {
			if !p.LazyPicture(n) {
				at.others[n] = true
			} else if at.pictures[n] = true; p.WithoutSize(n) {
				address := p.PictureAddress(n) // it is told before the picture is asked for
				if whole, err := p.Resolve(address); err == nil && at.others[n] && address != "" {
					address = whole // but this one has it
				}
				a.add("LazyLoadImageIssue", "lazyLoadImageIssueDetails", fields{"nodeId": a.s.Nodes().Backend(n), "url": address,
					"frameId": a.s.Nodes().FrameIDOf(p.Doc)})
			}
		}
		if n.NS == "" && n.Tag == "summary" {
			a.lookIn(at, n, inSummary)
		}
		if n.NS == "" && (n.Tag == "menubar" || n.Tag == "menulist") {
			a.lookIn(at, n, inMenu)
		}
		if n.NS == "" && n.Tag == "select" && p.Styles[n] != nil && p.Styles[n].Appearance == "base-select" {
			a.lookIn(at, n, inSelect)
		}
	})
	if !a.late {
		a.lookAtInterest(p, asks)
	}
}

// lookAtInterest tells of what shows one popover for the interest of the user and another at
// a click, if the first has more in it than text and pictures: both would say aria-expanded
// and aria-details (Document::FlushAccessibilityIssueChecks). Each is told of once.
func (a *audits) lookAtInterest(p *content.Page, asks []*dom.Node) {
	var ax func(*dom.Node) *content.AXNode
	for _, n := range asks {
		by := "" // what is in the popover may change without a word
		for _, k := range []string{"interestfor", "popovertarget", "commandfor", "command", "disabled", "aria-expanded", "aria-details"} {
			by += strconv.FormatBool(n.HasAttr(k)) + n.Get(k) + "\n"
		}
		if a.interest[n] == by {
			continue
		}
		if a.interest == nil {
			a.interest = map[*dom.Node]string{}
		}
		a.interest[n] = by
		v, _ := a.s.Nodes().do(n, "conflict", hostsOf(n)...)
		said, _ := v.(string)
		attr, id, ok := strings.Cut(said, " ")
		if nr, err := strconv.Atoi(id); ok && err == nil {
			if ax == nil {
				_, ax = p.Accessibility()
			}
			if o := ax(p.JSDOM.Node(nr)); o == nil || o.Plain() {
				continue
			}
			a.interest[n] = "told"
			a.add("GenericIssue", "genericIssueDetails", fields{"errorType": "InterestForOnPopoverInvoker", "violatingNodeId": a.s.Nodes().Backend(n), "violatingNodeAttribute": attr})
		}
	}
}

// lookIn tells of what is new in top or has got other attributes there, and may not be
// there. why says why n may not, as an ElementAccessibilityIssueReason.
func (a *audits) lookIn(at *seenElements, top *dom.Node, why func(n, top *dom.Node) string) {
	top.Walk(func(n *dom.Node) {
		if n == top || n.Type != dom.TypeElement && (n.Type != dom.TypeText || strings.Trim(n.Text, " \t\n\r\f") == "") {
			return
		}
		now := attrsOf(n)
		was, there := at.within[n]
		at.within[n] = now
		if there && was == now {
			return
		}
		if reason := why(n, top); reason != "" {
			a.add("ElementAccessibilityIssue", "elementAccessibilityIssueDetails", fields{"nodeId": a.s.Nodes().Backend(n),
				"elementAccessibilityIssueReason": reason, "hasDisallowedAttributes": usable(n)})
		}
	})
}

// usable reports whether attributes of n alone let the user do something with it.
func usable(n *dom.Node) bool {
	return n.Type == dom.TypeElement && (n.HasAttr("tabindex") || n.NS == "" && editable(n))
}

func inSummary(n, _ *dom.Node) string {
	if usable(n) || n.Type == dom.TypeElement && interactive(n) {
		return "InteractiveContentSummaryDescendant"
	}
	return ""
}

// inMenu is for a menubar or menulist (blink's menu_mutation_observer.cc).
func inMenu(n, menu *dom.Node) string {
	switch {
	case n.Type == dom.TypeText:
		if textOf(n) == menu {
			return "TextMenuDescendant"
		}
	case n.NS == "" && n.Tag == "a":
		return "AnchorMenuDescendant"
	case usable(n) || interactive(n):
		return "InteractiveContentMenuDescendant"
	}
	return ""
}

// textOf is the menu that the text n stands in by itself, or nil if it is that of an item
// or a legend.
func textOf(n *dom.Node) *dom.Node {
	for up := n.Parent; up != nil; up = up.Parent {
		if up.NS != "" {
			continue
		}
		switch up.Tag {
		case "menuitem", "menuitemcheckbox", "menuitemradio", "legend":
			return nil
		case "menubar", "menulist":
			return up
		}
	}
	return nil
}

// attrsOf are the attributes of n on which it depends whether it may be in a summary or a menu.
func attrsOf(n *dom.Node) string {
	s := n.Get("tabindex") + "\n" + n.Get("contenteditable")
	if n.HasAttr("tabindex") {
		s = "set " + s
	}
	return s
}

func editable(n *dom.Node) bool {
	if !n.HasAttr("contenteditable") {
		return false
	}
	switch strings.ToLower(n.Get("contenteditable")) {
	case "", "true", "plaintext-only":
		return true
	}
	return false
}

// interactive is IsInteractiveContent of blink's elements.
func interactive(n *dom.Node) bool {
	if n.NS != "" {
		return false
	}
	switch n.Tag {
	case "button", "details", "embed", "iframe", "label", "select", "textarea":
		return true
	case "a":
		return n.HasAttr("href")
	case "area":
		return n.HasAttr("href")
	case "audio", "video":
		return n.HasAttr("controls")
	case "img":
		return n.HasAttr("usemap")
	case "input":
		return !strings.EqualFold(n.Get("type"), "hidden")
	}
	return false
}
