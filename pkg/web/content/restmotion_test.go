package content

import "testing"

// Animations of custom properties, and of others whose values are only text.
func TestRestMotion(t *testing.T) {
	p := framed(t, map[string]string{"/": `<!doctype html><style>
@property --w { syntax: "<length>"; inherits: true; initial-value: 0px }
@keyframes w { from { --w: 100px } to { --w: 200px } }
@keyframes free { from { --f: one } to { --f: two } }
@keyframes z { from { z-index: 1; clip-path: circle(10% at 0px 0px) } to { z-index: 4; clip-path: circle(20% at 10px 0px) } }
@keyframes word { from { max-width: none; position: relative } to { max-width: 20px; position: absolute } }
@keyframes gone { to { display: none } }
@keyframes size { from { width: 0px } to { width: 100px } }
div { animation: 100s linear -50s both paused; height: 10px }
#w p { width: var(--w); margin: 0 }
</style><div id=w style="animation-name: w; width: var(--w)"><p id=in></p></div>
<div id=f style="animation-name: free"></div><div id=z style="animation-name: z"></div>
<div id=word style="animation-name: word"></div><div id=gone style="animation: gone 100s -200s forwards"></div>
<div id=on style="animation: gone 100s linear -50s"></div>
<div id=both style="animation-name: size, w"></div><div id=js style="animation: none"></div>`}, nil)
	p.ShowMotion()
	for _, c := range [][2]string{
		{`getComputedStyle(w).width`, "150px"},
		{`getComputedStyle(document.getElementById("in")).width`, "150px"},
		{`document.getElementById("in").offsetWidth`, "150"},
		{`getComputedStyle(w).getPropertyValue("--w")`, "150px"},
		{`getComputedStyle(f).getPropertyValue("--f")`, "two"},
		{`getComputedStyle(z).zIndex`, "3"},
		{`getComputedStyle(z).clipPath`, "circle(15% at 5px 0px)"},
		{`getComputedStyle(word).maxWidth + getComputedStyle(word).position`, "20pxabsolute"},
		{`getComputedStyle(gone).display + getComputedStyle(on).display`, "noneblock"},
		{`getComputedStyle(both).width + getComputedStyle(both).getPropertyValue("--w")`, "50px150px"},
		{`(() => { const a = js.animate({ maxWidth: ["none", "20px"], objectPosition: ["0% 0%", "100% 50%"], y: ["10px", "20px"] }, { duration: 100, composite: "add" }); a.pause(); a.currentTime = 40;
			const s = getComputedStyle(js), was = [s.maxWidth, s.objectPosition, s.y].join(); a.cancel(); return was + "," + [s.objectPosition, s.y].join() })()`, "none,40% 20%,14px,50% 50%,0px"},
	} {
		if got := eval(t, p, `String(`+c[0]+`)`); got != c[1] {
			t.Errorf("%s is %q, want %q", c[0], got, c[1])
		}
	}
}
