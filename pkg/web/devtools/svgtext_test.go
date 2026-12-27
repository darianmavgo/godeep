package devtools

import "testing"

// Where the words of drawings are, as Chromium's highlight and box model have them.
func TestSVGTextOutlines(t *testing.T) {
	steps := []string{`DOM.enable`, `Overlay.enable`}
	for _, id := range []string{"plain", "mid", "span", "turned", "at", "each", "nested", "empty"} {
		steps = append(steps, `DOM.getBoxModel {"nodeId":"$#`+id+`"}`, `DOM.getContentQuads {"nodeId":"$#`+id+`"}`)
		if id != "span" && id != "each" { // Chromium says that these are up to a pixel wider in the tooltip
			steps = append(steps, `Overlay.getHighlightObjectForTest {"nodeId":"$#`+id+`"}`)
		}
	}
	steps = append(steps, `run document.title = ["plain", "mid", "at", "nested"].map((i) => { const e = document.getElementById(i), b = e.getBBox(); return [b.x, b.y, b.width, b.height, e.getComputedTextLength()].join() }).join(" | ")`, `DOM.getOuterHTML {"nodeId":"$title"}`)
	stylesLike(t, "svgtext", map[string]string{"/": `<!doctype html><title>t</title><style>body { margin: 10px } text { font: 20px Arial }</style>
<svg width=400 height=300 viewBox="0 0 400 300"><text id=plain x=10 y=30>Plain words</text><text id=mid x=200 y=60 text-anchor=middle>Middle <tspan id=span dy=5 font-size=30>larger</tspan> end</text>
<text id=turned x=50 y=100 transform="rotate(20)">Turned</text><text id=at x="10 40 70" y="150 160 170">abcd</text><text x=10 y=200><tspan id=each x=30>xyz</tspan></text>

<text id=nested x=250 y=100>a<tspan>b<tspan>c</tspan></tspan>l</text><text id=empty x=5 y=5></text></svg>`}, steps...)
}
