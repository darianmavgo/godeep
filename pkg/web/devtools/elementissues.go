package devtools

import (
	"strings"
	"time"

	"godeep/pkg/web/content"
	"godeep/pkg/web/dom"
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
			p.Runtime.After(elementsThrottle, func() {
				at.waits = false
				if a.elements[p] == at && p.Doc != nil {
					a.lookAt(p, at)
					p.Frames(func(_ *dom.Node, sub *content.Page) { a.watchElements(sub) })
				}
			})
		})
	}
	p.Frames(func(_ *dom.Node, sub *content.Page) { a.watchElements(sub) })
}

func (a *audits) leaveElements() {
	for p, at := range a.elements {
		p.Watch(at, nil)
	}
	a.elements = nil
}

func (a *audits) lookAt(p *content.Page, at *seenElements) {
	p.Doc.WalkShadow(func(n *dom.Node) {
		if n.Type != dom.TypeElement {
			return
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
			a.lookIn(at, n)
		}
	})
}

// lookIn tells of the elements in summary that are new there or have got other attributes.
func (a *audits) lookIn(at *seenElements, summary *dom.Node) {
	summary.Walk(func(n *dom.Node) {
		if n == summary || n.Type != dom.TypeElement {
			return
		}
		now := n.Get("tabindex") + "\n" + n.Get("contenteditable")
		if n.HasAttr("tabindex") {
			now = "set " + now
		}
		was, there := at.within[n]
		at.within[n] = now
		if there && was == now {
			return
		}
		attrs := n.HasAttr("tabindex") || n.NS == "" && editable(n)
		if attrs || interactive(n) {
			a.add("ElementAccessibilityIssue", "elementAccessibilityIssueDetails", fields{"nodeId": a.s.Nodes().Backend(n),
				"elementAccessibilityIssueReason": "InteractiveContentSummaryDescendant", "hasDisallowedAttributes": attrs})
		}
	})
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
