package devtools

import (
	"slices"
	"strings"
	"testing"
)

// Where the parts of a drawing, turned text and what is in slots are shown, and what the
// tools scroll to.
func TestShownPlaces(t *testing.T) {
	like(t, "shownplaces", map[string]string{"/": `<!DOCTYPE html><style>body { margin: 0; font: 16px/20px Ahem, monospace } #turned { transform: rotate(90deg); transform-origin: 0 0; width: 100px; height: 40px; margin-left: 60px }
#scroll { width: 200px; height: 200px; overflow: auto; scroll-behavior: smooth } #scroll::-webkit-scrollbar { width: 0; height: 0 } #far { width: 500px; height: 500px; margin: 680px 0 0 300px }</style>
<svg id=svg width=200 height=100><rect id=rect x=30 y=50 width=100 height=20></rect><circle id=circle cx=20 cy=20 r=10 stroke=red stroke-width=4 /></svg>
<div id=turned><span id=words><b id=block style="display:inline-block;width:20px;height:20px"></b></span></div>
<div id=scroll><div style="height:20px"><button id=all style="display:contents"><i id=i style="display:block;height:10px"></i></button></div><div id=far></div></div><input id=no type=hidden>
<div id=front style="position:absolute;left:300px;top:0;width:50px;height:50px"></div><div id=through style="position:absolute;left:300px;top:0;width:80px;height:80px;pointer-events:none"></div>`},
		`DOM.getDocument {"depth": -1}`,
		`DOM.getBoxModel NODE #rect`,
		`DOM.getContentQuads NODE #rect`,
		`DOM.getBoxModel NODE #circle`,
		`DOM.getContentQuads NODE #circle`,
		`DOM.getContentQuads NODE #words`,
		`DOM.getNodeForLocation {"x": 310, "y": 10}`,
		`DOM.getNodeForLocation {"x": 310, "y": 10, "ignorePointerEventsNone": true}`,
		`DOM.scrollIntoViewIfNeeded NODE #far`,
		`Runtime.evaluate {"expression": "scroll.scrollLeft + ' ' + scroll.scrollTop"}`,
		`DOM.scrollIntoViewIfNeeded NODE #far {"rect": {"x": 1, "y": 1, "width": 0, "height": 0}}`,
		`Runtime.evaluate {"expression": "scroll.scrollLeft + ' ' + scroll.scrollTop"}`,
		`DOM.scrollIntoViewIfNeeded NODE #far {"rect": {"x": 490, "y": 480, "width": 5, "height": 7}}`,
		`Runtime.evaluate {"expression": "scroll.scrollLeft + ' ' + scroll.scrollTop"}`,
		`DOM.scrollIntoViewIfNeeded NODE #far {"rect": {"x": 123, "y": 234, "width": 200, "height": 200}}`,
		`Runtime.evaluate {"expression": "scroll.scrollLeft + ' ' + scroll.scrollTop"}`,
		`DOM.scrollIntoViewIfNeeded NODE #all`,
		`Runtime.evaluate {"expression": "scroll.scrollLeft + ' ' + scroll.scrollTop"}`,
		`DOM.scrollIntoViewIfNeeded NODE #no`,
	)
}

// Shadow trees: their sheets, slots and the buttons in them, and how they are written.
func TestShadowWays(t *testing.T) {
	like(t, "shadowways", map[string]string{"/": `<!DOCTYPE html><body><div id=host><template shadowrootmode=open shadowrootserializable><button popovertarget=p></button><p popover id=p></p><slot name=a></slot></template><span id=s slot=a>x</span></div><script>
const root = host.shadowRoot, sheet = new CSSStyleSheet(); root.adoptedStyleSheets = [sheet];</script>`},
		`DOM.enable`,
		`DOM.getDocument {"depth": -1, "pierce": true}`,
		`DOM.getOuterHTML NODE #host {"includeShadowDOM": true}`,
		`DOM.getOuterHTML NODE #host`,
		`run root.adoptedStyleSheets = []`,
		`run root.adoptedStyleSheets = [sheet, sheet]`,
		`run document.adoptedStyleSheets = [sheet]`,
		`run s.slot = "b"`,
		`run { const n = document.createElement("slot"); n.name = "b"; root.append(n) }`,
		`Runtime.evaluate {"expression": "s.append('y')"}`,
	)
}

// Changes of what is on the page no more, or more than once.
func TestOddEdits(t *testing.T) {
	like(t, "oddedits", map[string]string{"/": `<!DOCTYPE html><body><p id=p>x</p>`},
		`DOM.getDocument {"depth": -1}`,
		`DOM.copyTo {"nodeId": 5, "targetNodeId": 3}`,
		`DOM.setOuterHTML {"nodeId": 8, "outerHTML": "<a>a</a>"}`,
		`DOM.setOuterHTML {"nodeId": 8, "outerHTML": "<b>b</b>"}`,
		`Runtime.evaluate {"expression": "document.documentElement.outerHTML"}`,
		`DOM.setNodeName {"nodeId": 999, "name": "b"}`,
		`DOM.getNodesForSubtreeByStyle NODE body {"computedStyles": [{"name": "nothing", "value": "x"}]}`,
	)
}

// A pseudo-element in the console.
func TestPartObjects(t *testing.T) {
	like(t, "partobjects", map[string]string{"/": `<!DOCTYPE html><style>#a::before { content: "x" }</style><body><div id=a></div>`},
		`DOM.enable`,
		`DOM.getDocument {"depth": -1}`,
		`FIND before`,
		`DOM.setInspectedNode {"nodeId": 9}`,
		`Runtime.evaluate {"expression": "[$0 instanceof CSSPseudoElement, $0.type, $0.element.id, $0.parent === $0.element, $0.selectorText, $0 === $0].join()", "includeCommandLineAPI": true}`,
		`DOM.resolveNode {"nodeId": 9}`,
	)
}

// An element is picked with a mouse that the client moves.
func TestPick(t *testing.T) {
	o := newOwn(t, site(t, map[string]string{"/": `<!DOCTYPE html><style>body { margin: 0 }</style><body onmousedown="document.title = 'heard'"><div id=a style="width:100px;height:100px"></div>`})+"/")
	o.do("DOM.enable", "")
	o.do("DOM.getDocument", `{"depth": -1}`)
	o.do("Overlay.enable", "")
	mouse := func(what string) (l []string) {
		for _, m := range o.do("Input.dispatchMouseEvent", `{"type": "mouse`+what+`", "button": "left", "clickCount": 1, "x": 50, "y": 50}`) {
			if strings.Contains(m, `"method"`) {
				l = append(l, m)
			}
		}
		return l
	}
	is := func(got []string, want ...string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("%q, want %q", got, want)
		}
	}
	o.do("Overlay.setInspectMode", `{"mode": "searchForNode", "highlightConfig": {}}`)
	is(mouse("Moved"), `{"method":"Overlay.nodeHighlightRequested","params":{"nodeId":8}}`)
	is(mouse("Moved"))
	is(mouse("Pressed"), `{"method":"Overlay.inspectNodeRequested","params":{"backendNodeId":8,"modifiers":0}}`)
	is(mouse("Released"))
	title := func() string { return strings.Join(o.do("Runtime.evaluate", `{"expression": "document.title"}`), "") }
	if s := title(); strings.Contains(s, "heard") {
		t.Error("the page has heard of the mouse that picks: " + s)
	}
	o.do("Overlay.setInspectMode", `{"mode": "none", "highlightConfig": {}}`)
	is(mouse("Moved"))
	mouse("Pressed")
	if s := title(); !strings.Contains(s, "heard") {
		t.Error("the page hears of the mouse no more: " + s)
	}
}

// Elements that others refer to, what is over the page, and nodes that only scripts hold.
func TestRelatives(t *testing.T) {
	like(t, "relatives", map[string]string{"/": `<!DOCTYPE html><body><button id=b interestfor=t></button><p id=t>x</p><div id=host><template shadowrootmode=open></template><div id=lost popover=manual></div></div><div id=pop popover=manual>y</div><input id=f type=file>`},
		`DOM.getDocument {"depth": -1}`,
		`DOM.getElementByRelation NODE #b {"relation": "InterestTarget"}`,
		`DOM.getElementByRelation NODE #b {"relation": "PopoverTarget"}`,
		`run pop.showPopover()`,
		`run lost.showPopover()`, // Chromium draws between the two if one script opens both
		`DOM.getTopLayerElements`,
		`run window.kept = document.createElement("section"); kept.append(document.createElement("i"))`,
		`Runtime.evaluate {"expression": "t.append('one')"}`,
		`DOM.setFileInputFiles NODE #f {"files": ["/nowhere/a.txt", "/nowhere/b.txt"]}`,
		`Runtime.evaluate {"expression": "[...f.files].map((x) => x.name + x.size).join()"}`,
		`DOM.setFileInputFiles NODE #f {"files": []}`,
		`Runtime.evaluate {"expression": "f.files.length"}`,
	)
}

// Page.navigate asks for the address that the page then has.
func TestNavigateDots(t *testing.T) {
	s := site(t, map[string]string{"/a/b": "here", "/": "home"})
	o := newOwn(t, s+"/")
	o.do("Page.navigate", `{"url":"`+s+`/a/x/../b#c"}`)
	if l := o.do("Runtime.evaluate", `{"expression":"location.pathname+location.hash+' '+document.body.textContent"}`); !strings.Contains(strings.Join(l, ""), `"/a/b#c here"`) {
		t.Error(l)
	}
}
