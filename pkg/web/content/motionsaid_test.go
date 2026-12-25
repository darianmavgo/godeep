package content

import (
	"strings"
	"testing"
	"time"
)

// What scripts read of animations and @keyframes. The answers are those of
// Chromium 162 to the same page.
func TestMotionsSaid(t *testing.T) {
	for name, c := range map[string]struct{ do, want string }{
		"names": {`for (const n of ["foo", "'a b'", '"none"', "none", "12"]) { const r = sheet("@keyframes " + n + " { from { color: red } }").cssRules; say(r.length, r[0] ? r[0].name : "-") }`,
			`1 foo 1 a b 1 none 0 - 0 -`},
		"rules": {`const r = sheet("@keyframes k { 0% { top: 0 } 50% { top: 5px } 50% { top: 6px } bad { top: 7px } }").cssRules[0];
			say(r.length, r[1].cssText, r.findRule("50%") === r[2], r.findRule("from") === r[0], r.findRule("7%"), r[0].parentRule === r);
			r.appendRule("to, 70% { left: 3px }"); r.deleteRule("50%"); say(r.length, r[2].keyText); r.name = "new"; say(r.name)`,
			`3 50% { top: 5px; } true true  true 3 100%, 70% new`},
		"changed": {`const r = sheet("@keyframes live { from { opacity: 0 } to { opacity: 0 } }").cssRules[0], now = () => say(getComputedStyle(a).opacity);
			a.style.animation = "live 10s paused"; now(); r[0].style.opacity = .5; now(); r.deleteRule("from"); now(); r.appendRule("0% { opacity: .25 }"); now(); r.name = "other"; now(); say(a.getAnimations().length)`,
			`0 0.5 1 0.25 1 0`},
		"exact curves": {`const x = a.animate([], { duration: 100, easing: "ease-in", fill: "both" }); for (const at of [20, 70]) { x.currentTime = at; say(x.effect.getComputedTiming().progress.toFixed(8)) }`,
			`0.06228201 0.55481403`},
		"cancelled, played again": {`sheet("@keyframes k { from { opacity: 0 } to { opacity: 0 } } #a { animation: k 10s }"); const x = a.getAnimations()[0]; x.cancel(); say(x.playState, getComputedStyle(a).opacity); x.play(); say(x.playState, getComputedStyle(a).opacity, x.animationName, a.getAnimations().length)`,
			`idle 1 running 0 k 1`},
		"yet to begin": {`a.animate({ opacity: 0 }, { duration: 100, delay: 100 }); say(a.getAnimations().length, getComputedStyle(a).opacity)`, `1 1`},
		"shown to the end": {`sheet("#a { transition: all 10s -5s linear allow-discrete }"); getComputedStyle(a).opacity; a.style.display = "none"; a.style.opacity = 0; say(getComputedStyle(a).display, getComputedStyle(a).opacity, a.getAnimations().length)`,
			`block 0.5 2`},
		"color of the text": {`sheet("#a { transition: all 10s linear }"); getComputedStyle(a).color; a.style.color = "red"; getComputedStyle(a).color; say(a.getAnimations().map((x) => x.transitionProperty).join())`, `color`},
		"backwards": {`const x = a.animate([], { duration: 1, iterations: Infinity }); try { x.reverse() } catch (e) { say(e.name, x.playbackRate) }`, `InvalidStateError 1`},
	} {
		p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", `<!doctype html><div id=a></div><pre id=o></pre><script>
			const say = (...x) => { o.textContent += x.join(" ") + " " }, sheet = (text) => { const s = document.createElement("style"); s.textContent = text; document.head.append(s); return s.sheet };
			setTimeout(() => 0, 9999)</script>`, Options{Settle: time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		p.ShowMotion()
		p.LayoutBox(800, nil)
		if err := p.Eval("{"+c.do+"}", "do"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if got := strings.TrimSpace(p.Doc.ByID("o").TextContent()); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, c.want)
		}
		p.Close()
	}
}
