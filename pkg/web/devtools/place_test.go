package devtools

import "testing"

// The places that something with an anchor may try, as Chromium answers.
func TestForcedPlace(t *testing.T) {
	size := `run document.getElementById("d").title += " " + ["offsetWidth", "offsetHeight", "offsetLeft", "offsetTop"].map((k) => document.getElementById("a")[k])`
	stylesLike(t, "place", map[string]string{"/": `<!doctype html><title>t</title><style>
#in { position: relative; width: 200px; height: 200px }
#to { position: relative; anchor-name: --anchor; top: 50px; left: 50px; width: 20px; height: 20px }
#a { width: 250px; height: 250px; position: absolute; position-anchor: --anchor; position-try-fallbacks: flip-block, --medium, --no, --large flip-inline }
@position-try --medium { width: 100px; height: 100px; top: anchor(--anchor top) }
@position-try --large { width: 300px; height: 300px; top: anchor(--anchor bottom); left: 10px }
</style><div id=in><div id=to></div><div id=a></div></div><p id=d>d</p>`},
		`CSS.enable`,
		size,
		`CSS.getMatchedStylesForNode {"nodeId":"$#a"}`,
		`CSS.forcePositionTryOption {"nodeId":"$#a","index":0}`,
		size,
		`CSS.getMatchedStylesForNode {"nodeId":"$#a"}`,
		`CSS.forcePositionTryOption {"nodeId":"$#a","index":1}`,
		size,
		`CSS.getMatchedStylesForNode {"nodeId":"$#a"}`,
		`CSS.forcePositionTryOption {"nodeId":"$#a","index":3}`,
		size,
		`CSS.forcePositionTryOption {"nodeId":"$#a","index":4}`,
		size,
		`CSS.getMatchedStylesForNode {"nodeId":"$#a"}`,
		`CSS.forcePositionTryOption {"nodeId":"$#a","index":9}`,
		size,
		`CSS.forcePositionTryOption {"nodeId":"$#a","index":-1}`,
		`CSS.forcePositionTryOption {"nodeId":"$#d","index":1}`,
		`CSS.forcePositionTryOption {"nodeId":99999,"index":1}`,
		`CSS.forcePositionTryOption {"nodeId":"$#a"}`,
		size,
		`CSS.getMatchedStylesForNode {"nodeId":"$#a"}`,
		`CSS.forcePositionTryOption {"nodeId":"$#a","index":0}`,
		`CSS.disable`,
		size,
		`DOM.getDocument {"depth":-1}`,
	)
}
