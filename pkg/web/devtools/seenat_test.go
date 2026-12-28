package devtools

import "testing"

// What CSS puts into an element is a node of its own for the tools.
func TestNodeAtGenerated(t *testing.T) {
	like(t, "seenat", map[string]string{"/": `<!DOCTYPE html><style>body { margin: 0 } div { width: 100px; height: 50px } #a::before, #d::before { content: "BEFORE"; display: block; width: 100px; height: 20px } #b::after { content: "after after" } li { margin-left: 50px } #d::before { pointer-events: none }</style><div id=a></div><div id=b></div><li id=c>item</li><div id=d></div>`},
		`DOM.enable {}`,
		`DOM.getDocument {"depth": -1}`,
		`DOM.getNodeForLocation {"x": 20, "y": 8}`,
		`DOM.getNodeForLocation {"x": 20, "y": 40}`,
		`DOM.getNodeForLocation {"x": 10, "y": 58}`,
		`DOM.getNodeForLocation {"x": 90, "y": 95}`,
		`DOM.getNodeForLocation {"x": 60, "y": 108}`,
		`DOM.getNodeForLocation {"x": 10, "y": 126}`,
		`DOM.getNodeForLocation {"x": 10, "y": 126, "ignorePointerEventsNone": true}`,
	)
}
