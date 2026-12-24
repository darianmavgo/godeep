package content

import "testing"

// Keyframes that add to what is there, and corners that change their shape.
// The page has the values on their way while it loads.
func TestCompose(t *testing.T) {
	p := framed(t, map[string]string{"/": `<!doctype html><style>
@keyframes a { from { margin-left: 100px; animation-composition: add } to { margin-left: 200px; animation-composition: add } }
@keyframes b { to { margin-left: 100px } }
@keyframes c { from { corner-top-left-shape: round } to { corner-top-left-shape: bevel } }
div { margin-left: 50px; animation: 100s linear -50s both paused }
</style><div id=a style="animation-name: a"></div><div id=b style="animation-name: b; animation-composition: add"></div>
<div id=c style="animation-name: c"></div><div id=d></div>`}, nil)
	p.ShowMotion()
	for _, c := range [][2]string{
		{`getComputedStyle(a).marginLeft`, "200px"},
		{`getComputedStyle(b).marginLeft`, "100px"},
		{`getComputedStyle(b).animationComposition`, "add"},
		{`Number(getComputedStyle(c).cornerTopLeftShape.slice(13, -1)).toFixed(2)`, "0.46"},
		{`(() => { const e = d.animate({ marginLeft: ["10%", "20px"], opacity: [0, 0], transform: ["scale(2)", "scale(2)"] }, { duration: 100, composite: "add" }); e.pause(); e.currentTime = 99.9999; return [e.effect.composite, e.effect.getKeyframes()[0].composite, Math.round(parseFloat(getComputedStyle(d).marginLeft)), getComputedStyle(d).opacity, getComputedStyle(d).transform].join() })()`,
			"add,auto,70,1,matrix(2, 0, 0, 2, 0, 0)"},
		{`(() => { const e = document.createElement("div"); document.body.append(e); const a = e.animate({ marginLeft: ["0px", "10px"] }, 100); a.pause(); a.currentTime = 50;
			const one = getComputedStyle(e).marginLeft; e.remove(); document.body.prepend(e); return one + getComputedStyle(e).marginLeft })()`, "5px5px"},
		{`(() => { try { d.animate([], { composite: "x" }) } catch (e) { return e.name } })()`, "TypeError"},
	} {
		if got := eval(t, p, c[0]); got != c[1] {
			t.Errorf("%s is %q, want %q", c[0], got, c[1])
		}
	}
}
