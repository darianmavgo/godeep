package devtools

import (
	"slices"
	"strings"

	"github.com/darianmavgo/gomium/web/dom"
)

// What may not be in a select with appearance: base-select (blink's
// select_mutation_observer.cc).

const (
	badSelect  = "DisallowedSelectChild"
	badGroup   = "DisallowedOptGroupChild"
	badOption  = "NonPhrasingContentOptionChild"
	liveOption = "InteractiveContentOptionChild"
	liveLegend = "InteractiveContentLegendChild"
)

func html(n *dom.Node, tags ...string) bool {
	return n.Type == dom.TypeElement && n.NS == "" && slices.Contains(tags, n.Tag)
}

func inSelect(n, _ *dom.Node) string {
	up := n.Parent
	switch {
	case ownElement(n):
		return ""
	case up.NS == "svg":
		return ""
	case up.NS != "":
		return badSelect
	case html(up, "select"):
		if inSelectItself(n, up) {
			return ""
		}
		return badSelect
	case html(up, "optgroup"):
		if inGroup(n, up) {
			return ""
		}
		return badGroup
	case html(up, "option", "selectedcontent") || phrasing(up) && !html(up, "span"):
		return inOption(n)
	case html(up, "div", "span") || ownElement(up), n.Type != dom.TypeText && html(up, "noscript", "script", "template"):
		return inBox(n)
	case html(up, "button"):
		if inButton(n) {
			return ""
		}
		return badSelect
	case html(up, "legend"):
		if phrasing(n) && !usable(n) {
			return ""
		}
		return liveLegend
	}
	return badSelect
}

// inBox is for what stands in an element that is only there for its looks.
func inBox(n *dom.Node) string {
	for up := n.Parent.Parent; up != nil; up = up.Parent {
		switch {
		case html(up, "option", "selectedcontent"):
			return inOption(n)
		case html(up, "optgroup"):
			if inGroup(n, n.Parent) {
				return ""
			}
			return badGroup
		case html(up, "select") && inSelectItself(n, n.Parent), html(up, "button") && inButton(n):
			return ""
		}
	}
	return badSelect
}

func inSelectItself(n, up *dom.Node) bool {
	return html(n, "option", "optgroup", "hr", "div", "span", "noscript", "script", "template") || html(n, "button") && html(up, "select") && firstElement(n)
}

func inGroup(n, up *dom.Node) bool {
	return html(n, "option", "div", "span", "noscript", "script", "template") || html(n, "legend") && html(up, "optgroup") && firstElement(n)
}

func inButton(n *dom.Node) bool { return html(n, "selectedcontent") || inOption(n) == "" }

func inOption(n *dom.Node) string {
	switch {
	case !html(n, "div") && !phrasing(n) && !ownElement(n):
		return badOption
	case usable(n):
		return liveOption
	}
	return ""
}

func firstElement(n *dom.Node) bool {
	for _, c := range n.Parent.Children {
		if c.Type == dom.TypeElement {
			return c == n
		}
	}
	return false
}

// ownElement reports whether n is a custom element of its own name.
func ownElement(n *dom.Node) bool {
	return n.Type == dom.TypeElement && n.NS == "" && n.State&dom.Defined != 0 && dom.CustomName(n.Tag)
}

var phrasingTags = strings.Fields(`a abbr area audio b bdi bdo br button canvas cite code data del dfn em embed i iframe img input ins kbd label link map mark
	meta meter noscript output picture progress q ruby s samp script select slot small span strong sub sup template textarea time u var video wbr`)

// phrasing reports whether n is part of a text and nothing that can be used by itself.
func phrasing(n *dom.Node) bool {
	if n.Type != dom.TypeElement {
		return n.Type == dom.TypeText
	}
	return n.NS == "svg" && n.Tag == "svg" || html(n, phrasingTags...) && !interactive(n)
}
