package devtools

import "testing"

// The switch that has the rules of @starting-style count, as Chromium answers.
func TestForcedStarting(t *testing.T) {
	stylesLike(t, "starting", map[string]string{"/": `<!doctype html><title>t</title><style>
#a { opacity: 1; color: blue; @starting-style { opacity: 0 } }
@starting-style { #a i { color: red } }
#b.on::after { content: "x"; opacity: 1; @starting-style { opacity: 0.25 } }
dialog::backdrop { opacity: 1; @starting-style { opacity: 0.5 } }
#d { opacity: 1 }
</style><p id=a>a <i>i</i></p><p id=b>b</p><dialog>d</dialog><p id=d>d</p>`},
		`CSS.enable`,
		`run document.getElementById("a").offsetWidth`,
		`CSS.getMatchedStylesForNode {"nodeId":"$#a"}`,
		`CSS.forceStartingStyle {"nodeId":"$#a","forced":true}`,
		`CSS.getMatchedStylesForNode {"nodeId":"$#a"}`,
		`run document.getElementById("d").title += " " + getComputedStyle(document.getElementById("a")).opacity + getComputedStyle(document.querySelector("i")).color`,
		`CSS.forceStartingStyle {"nodeId":"$#a","forced":true}`,
		`CSS.forceStartingStyle {"nodeId":"$#a","forced":false}`,
		`run document.getElementById("d").title += " " + getComputedStyle(document.getElementById("a")).opacity`,
		`CSS.forceStartingStyle {"nodeId":"$#b","forced":true}`,
		`run document.getElementById("b").className = "on"; document.getElementById("d").title += " " + getComputedStyle(document.getElementById("b"), "::after").opacity`,
		`CSS.forceStartingStyle {"nodeId":"$#b","forced":false}`,
		`run document.getElementById("d").title += " " + getComputedStyle(document.getElementById("b"), "::after").opacity`,
		`CSS.forceStartingStyle {"nodeId":"$dialog","forced":true}`,
		`run document.querySelector("dialog").showModal(); document.getElementById("d").title += " " + getComputedStyle(document.querySelector("dialog"), "::backdrop").opacity`,
		`CSS.forceStartingStyle {"nodeId":"$#d","forced":true}`,
		`CSS.forceStartingStyle {"nodeId":99999,"forced":true}`,
		`CSS.disable`,
		`run document.getElementById("d").title += " " + getComputedStyle(document.querySelector("dialog"), "::backdrop").opacity`,
		`DOM.getDocument {"depth":-1}`,
	)
}
