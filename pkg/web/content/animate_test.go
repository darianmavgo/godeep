package content

import (
	"strings"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/css"
)

// What scripts see of the animations they start, by the page's clock. As in
// Chromium they begin with the next frame, and tell of their end in one, which
// come every 16 ms here.
func TestAnimate(t *testing.T) {
	const at = `const at = () => Math.round((performance.now() - t0) / 10) * 10; const say = (x) => log.push(x + "@" + at());`
	for name, c := range map[string]struct{ body, want string }{
		"finish": {`const x = a.animate({ opacity: [0, 1] }, 200); log.push(x.playState, x.currentTime, x instanceof Animation, a.getAnimations()[0] === x);
			x.onfinish = (e) => say(e.type + e.currentTime + e.isTrusted); x.finished.then((y) => { say(y === x); log.push(x.playState, a.getAnimations().length) })`,
			"running 0 true true true@220 finished 0 finish200true@230"},
		"delays":       {`a.animate([{ opacity: 0 }], { duration: 100, delay: 50, endDelay: 150 }).finished.then(() => say("end"))`, "end@320"},
		"times":        {`a.animate([{ opacity: 0 }], { duration: 100, iterations: 3 }).onfinish = () => say("end")`, "end@330"},
		"without end":  {`const x = a.animate([{ opacity: 0 }], { duration: 100, iterations: Infinity }); x.onfinish = () => say("end"); try { x.finish() } catch (e) { log.push(e.name) }`, "InvalidStateError"},
		"finish early": {`const x = a.animate([{ opacity: 0 }], 500); x.onfinish = () => say("end"); setTimeout(() => x.finish(), 100)`, "end@100"},
		"cancel": {`const x = a.animate([{ opacity: 0 }], 500); x.onfinish = () => say("end"); x.oncancel = () => say("cancel"); x.finished.catch((e) => log.push(e.name));
			setTimeout(() => { x.cancel(); log.push(x.playState, x.currentTime) }, 100)`, "idle  AbortError cancel@100"},
		"pause": {`const x = a.animate([{ opacity: 0 }], 200); x.onfinish = () => say("end"); setTimeout(() => { x.pause(); log.push(x.playState) }, 100); setTimeout(() => { log.push(Math.round(x.currentTime / 10)); x.play() }, 300)`,
			"paused 8 end@430"},
		"faster":  {`const x = a.animate([{ opacity: 0 }], 400); x.playbackRate = 2; x.onfinish = () => say("end")`, "end@230"},
		"reverse": {`const x = a.animate([{ opacity: 0 }], 400); x.onfinish = () => say("end"); setTimeout(() => x.reverse(), 100)`, "end@200"},
		"seek":    {`const x = a.animate([{ opacity: 0 }], 400); x.currentTime = 300; x.onfinish = () => say("end")`, "end@130"},
		"again":   {`const x = a.animate([{ opacity: 0 }], 100); let n = 0; x.onfinish = () => { say("end"); if (!n++) x.play() }`, "end@130 end@250"},
		"no page": {`const d = document.createElement("div"); d.animate([{ opacity: 0 }], 100).onfinish = () => say("end")`, "end@130"},
		"keyframes": {`const k = (f) => new KeyframeEffect(a, f, 1).getKeyframes().map((f) => f.computedOffset + ":" + (f.opacity ?? "") + (f.marginLeft ?? "") + f.easing).join(",");
			log.push(k({ opacity: [0, .5, 1], marginLeft: ["1px", "2px"], easing: "ease-in" }), k([{ opacity: 0 }, { opacity: 1 }, { opacity: 2, offset: .8 }, { opacity: 3 }]), k({ opacity: 1 }))`,
			"0:01pxease-in,0.5:0.5ease-in,1:12pxease-in 0:0linear,0.4:1linear,0.8:2linear,1:3linear 1:1linear"},
		"bad offset": {`try { a.animate([{ offset: 2 }], 1) } catch (e) { log.push(e.name) }`, "TypeError"},
		"timing": {`const x = a.animate([], { duration: 100, iterations: 2, direction: "alternate", id: "me" }); x.currentTime = 125; const c = x.effect.getComputedTiming();
			log.push(x.id, c.progress, c.currentIteration, c.endTime, x.effect.getTiming().fill)`, "me 0.75 1 200 auto"},
		"those of CSS": {`<style>.k { animation: k .3s }</style>a.offsetWidth; a.className = "on k"; const l = a.getAnimations();
			log.push(l.map((x) => x.constructor.name + ":" + (x.animationName || x.transitionProperty)).join()); Promise.all(l.map((x) => x.finished)).then(() => say("all"))`,
			"CSSTransition:opacity,CSSTransition:width,CSSAnimation:k all@320"},
		"those of CSS, cancelled": {`a.offsetWidth; a.className = "on"; a.getAnimations().forEach((x) => x.cancel()); log.push(getComputedStyle(a).width, document.getAnimations().length)`, "200px 0"},
		"commit":                  {`const x = a.animate({ width: "300px" }, { duration: 100, fill: "forwards" }); x.finished.then(() => { x.commitStyles(); x.cancel(); log.push(a.style.width) })`, "300px"},
		"replaced": {`const o = { duration: 100, fill: "forwards" }, x = a.animate({ width: "300px" }, o), y = a.animate({ width: "400px" }, o);
			x.onremove = () => say("gone"); setTimeout(() => log.push(x.replaceState, y.replaceState, getComputedStyle(a).width), 200)`, "gone@130 removed active 400px"},
	} {
		style, script, _ := strings.Cut(c.body, "</style>")
		if script == "" {
			style, script = "<style>", c.body
		}
		if got := motionLog(t, style+"</style><script>"+at+script+"</script>"); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, c.want)
		}
	}
}

// What an element shows while a script's animation moves it.
func TestAnimateShows(t *testing.T) {
	const ms = time.Millisecond
	for _, c := range []struct {
		name, do, prop string
		at             []time.Duration
		want           []string
	}{
		{"fade", `a.animate({ opacity: [0, 1] }, 100)`, "opacity", []time.Duration{0, 25 * ms, 75 * ms, 150 * ms}, []string{"0", "0.25", "0.75", "0.8"}},
		{"to", `a.animate([{ opacity: 0 }], 100)`, "opacity", []time.Duration{50 * ms}, []string{"0.4"}},
		{"stays", `a.animate({ opacity: 0 }, { duration: 100, fill: "forwards" })`, "opacity", []time.Duration{50 * ms, 300 * ms}, []string{"0.4", "0"}},
		{"transform", `a.animate({ transform: ["translateX(0)", "translateX(50%)"] }, 100)`, "transform", []time.Duration{50 * ms}, []string{"matrix(1, 0, 0, 1, 25, 0)"}},
		{"camel case", `a.animate({ marginLeft: ["0px", "40px"] }, 100)`, "margin-left", []time.Duration{25 * ms}, []string{"10px"}},
		{"easing goes too far", `a.animate({ marginLeft: ["0px", "40px"] }, { duration: 100, easing: "linear(0, 1.5 50%, 1)" })`, "margin-left", []time.Duration{25 * ms, 50 * ms, 75 * ms}, []string{"30px", "60px", "50px"}},
		{"backwards", `a.animate({ marginLeft: ["0px", "40px"] }, { duration: 100, direction: "reverse" })`, "margin-left", []time.Duration{25 * ms}, []string{"30px"}},
		{"paused", `const x = a.animate({ marginLeft: ["0px", "40px"] }, 100); x.pause(); x.currentTime = 50`, "margin-left", []time.Duration{0, 300 * ms}, []string{"20px", "20px"}},
		{"slower", `a.animate({ marginLeft: ["0px", "40px"] }, 100).playbackRate = .5`, "margin-left", []time.Duration{100 * ms}, []string{"20px"}},
		{"backwards by rate", `const x = a.animate({ marginLeft: ["0px", "40px"] }, 100); x.reverse()`, "margin-left", []time.Duration{25 * ms, 150 * ms}, []string{"30px", "0px"}},
		{"the last one shows", `a.animate({ marginLeft: "40px" }, { duration: 100, fill: "both" }); a.animate({ marginLeft: ["0px", "10px"] }, 100)`, "margin-left", []time.Duration{50 * ms, 150 * ms}, []string{"5px", "40px"}},
		{"cancelled", `a.animate({ marginLeft: "40px" }, { duration: 100, fill: "both" }).cancel()`, "margin-left", []time.Duration{50 * ms}, []string{"0px"}},
		{"over CSS", `a.style.animation = "k .1s linear"; a.offsetWidth; a.animate({ opacity: [1, 1] }, 100)`, "opacity", []time.Duration{50 * ms}, []string{"1"}},
		{"::before", `a.animate({ opacity: [0, 1] }, { duration: 100, pseudoElement: "::before" })`, "::before", []time.Duration{25 * ms, 150 * ms}, []string{"0.25", "1"}},
	} {
		p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", `<!doctype html><style>
			#a { width: 100px; height: 20px; opacity: .8 } #a::before { content: "x" } @keyframes k { from { opacity: 0 } }
			</style><div id=a></div><script>setTimeout(() => 0, 9999)</script>`, Options{Settle: ms})
		if err != nil {
			t.Fatal(err)
		}
		p.ShowMotion()
		p.LayoutBox(800, nil)
		if err := p.Eval("{"+c.do+"}", "do"); err != nil {
			t.Fatal(err)
		}
		p.Runtime.Frame() // with which they begin
		n, begun := p.Doc.ByID("a"), p.Runtime.Now()
		for i, at := range c.at {
			if d := at - (p.Runtime.Now() - begun); d > 0 {
				if err := p.Runtime.Settle(t.Context(), d, time.Second); err != nil {
					t.Fatal(err)
				}
			}
			p.Tick()
			p.LayoutBox(800, nil)
			got := p.ComputedStyle(n, c.prop)
			if c.prop == "::before" {
				got = p.ComputedPart(n, "::before", "opacity")
			}
			if got != c.want[i] {
				t.Errorf("%s: %s is %s after %v, want %s", c.name, c.prop, got, at, c.want[i])
			}
		}
		for _, e := range p.JSErrors {
			t.Errorf("%s: %v", c.name, e)
		}
		p.Close()
	}
}

func TestLinearStops(t *testing.T) {
	for _, c := range []struct {
		s    string
		t, w float64
	}{{"linear(0, 1)", .3, .3}, {"linear(0, 0.5, 1)", .25, .25}, {"linear(0, 1 20%, 1)", .1, .5}, {"linear(0, 1 20% 40%, 0)", .3, 1}, {"linear(0, 1 20% 40%, 0)", .7, .5}, {"linear(0 50%, 1 50%)", .5, 1}} {
		e, ok := css.ParseEase(c.s)
		if got := e.At(c.t); !ok || got < c.w-1e-9 || got > c.w+1e-9 {
			t.Errorf("%s at %v is %v (%v), want %v", c.s, c.t, got, ok, c.w)
		}
	}
	for _, s := range []string{"linear()", "linear(1)", "linear(a, 1)", "linear(0 1, 2)"} {
		if _, ok := css.ParseEase(s); ok {
			t.Errorf("%s is taken", s)
		}
	}
}
