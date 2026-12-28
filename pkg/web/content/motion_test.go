package content

import (
	"strings"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/css"
)

// motionLog loads body and returns what its scripts have put in log once
// they are done, up to a second of page time later.
func motionLog(t *testing.T, body string) string {
	t.Helper()
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", `<!doctype html><style>
		#a { width: 100px; opacity: 1; transition: opacity .1s, width .2s 50ms }
		#a.on { opacity: 0; width: 200px } .gone { display: none }
		@keyframes k { to { opacity: 0 } }
		</style><div id=p><div id=a></div></div><script>
		const log = [], t0 = performance.now();
		const hear = (el, ...types) => types.forEach((x) => el.addEventListener(x, (e) =>
			log.push(e.type + ":" + (e.propertyName || e.animationName) + "@" + Math.round((performance.now() - t0) / 10) * 10 + "/" + e.elapsedTime)));
		</script>`+body, Options{Settle: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, e := range p.JSErrors {
		t.Error(e)
	}
	out, err := p.EvalConsole(`log.join(" ")`)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Trim(out, `"`)
}

func TestTransitionEvents(t *testing.T) {
	for name, c := range map[string]struct{ body, want string }{
		"end": {`<script>a.offsetWidth; hear(p, "transitionend"); a.className = "on"</script>`,
			"transitionend:opacity@100/0.1 transitionend:width@250/0.2"},
		"all of them": {`<script>a.offsetWidth; hear(a, "transitionrun", "transitionstart", "transitionend"); a.className = "on"</script>`,
			"transitionrun:opacity@20/0 transitionstart:opacity@20/0 transitionrun:width@20/0 transitionstart:width@50/0 transitionend:opacity@100/0.1 transitionend:width@250/0.2"},
		"heard later": {`<script>a.offsetWidth; a.className = "on"; a.offsetWidth; hear(a, "transitionend")</script>`,
			"transitionend:opacity@100/0.1 transitionend:width@250/0.2"},
		"old name": {`<script>a.offsetWidth; a.addEventListener("webkitTransitionEnd", (e) => log.push(e.type, e.isTrusted)); a.className = "on"</script>`,
			"webkitTransitionEnd true webkitTransitionEnd true"},
		"both names": {`<script>a.offsetWidth; hear(a, "webkitTransitionEnd", "transitionend"); a.className = "on"</script>`,
			"transitionend:opacity@100/0.1 transitionend:width@250/0.2"},
		"attribute":    {`<script>a.offsetWidth; p.setAttribute("ontransitionend", "log.push(event.propertyName)"); a.className = "on"; a.offsetWidth</script>`, "opacity width"},
		"no change":    {`<script>a.offsetWidth; hear(a, "transitionend"); a.className = "off"</script>`, ""},
		"first style":  {`<script>hear(p, "transitionend"); const b = a.cloneNode(); b.className = "on"; p.append(b); b.offsetWidth</script>`, ""},
		"hidden":       {`<script>p.className = "gone"; a.offsetWidth; hear(p, "transitionend"); a.className = "on"</script>`, ""},
		"to auto":      {`<script>a.offsetWidth; hear(a, "transitionend"); a.style.width = "auto"</script>`, ""},
		"hidden later": {`<script>a.offsetWidth; hear(a, "transitionend", "transitioncancel"); a.className = "on"; setTimeout(() => p.className = "gone", 150)</script>`, "transitionend:opacity@100/0.1 transitioncancel:width@150/0.1"},
		"taken out":    {`<script>a.offsetWidth; hear(a, "transitionend", "transitioncancel"); a.className = "on"; setTimeout(() => a.remove(), 50)</script>`, "transitioncancel:opacity@70/0.05 transitioncancel:width@70/0"},
		"changed again": {`<style>#a { transition: opacity .1s }</style><script>a.offsetWidth; hear(a, "transitionend", "transitioncancel"); a.className = "on";
			setTimeout(() => a.style.opacity = .5, 50)</script>`, "transitioncancel:opacity@50/0.05 transitionend:opacity@150/0.1"},
		"a page's own": {`<script>hear(a, "webkitTransitionEnd"); a.dispatchEvent(new TransitionEvent("transitionend"))</script>`, ""},
		"in a shadow tree": {`<script>const s = p.attachShadow({ mode: "open" }); s.innerHTML = "<style>@keyframes s { to { top: 9px } }</style><i>x</i>"; const i = s.lastChild; hear(i, "animationstart", "animationend"); i.style.animation = "s .1s"</script>`,
			"animationstart:s@20/0 animationend:s@100/0.1"},
		"animation": {`<script>hear(p, "animationstart", "animationend"); a.style.animation = "k .1s ease 2 50ms both"</script>`,
			"animationstart:k@50/0 animationend:k@250/0.2"},
		"endless animation": {`<script>hear(p, "animationstart", "animationend"); a.style.animation = "k 10ms infinite"</script>`, "animationstart:k@20/0"},
		"each time": {`<script>hear(p, "animationstart", "animationiteration", "animationend"); a.style.animation = "k .1s 3 50ms"</script>`,
			"animationstart:k@50/0 animationiteration:k@150/0.1 animationiteration:k@250/0.2 animationend:k@350/0.3"},
		"each time, heard later": {`<script>a.style.animation = "k .4s infinite"; a.offsetWidth; setTimeout(() => hear(p, "animationiteration"), 100)</script>`,
			"animationiteration:k@400/0.4 animationiteration:k@800/0.8"},
		"each time, paused": {`<script>hear(p, "animationiteration"); a.style.animation = "k .4s 3"; a.offsetWidth;
			setTimeout(() => a.style.animationPlayState = "paused", 100); setTimeout(() => a.style.animationPlayState = "running", 300)</script>`,
			"animationiteration:k@600/0.4 animationiteration:k@1000/0.8"},
		"pseudo-elements": {`<style>#a { transition: none } #a::before { content: "x"; transition: opacity .1s } #a.on::before { opacity: 0 } #a.on::after { content: ""; animation: k .2s }</style>
			<script>a.offsetWidth; for (const t of ["transitionend", "animationstart", "animationend"]) p.addEventListener(t, (e) => log.push(e.type + e.pseudoElement + "@" + Math.round((performance.now() - t0) / 10) * 10)); a.className = "on"</script>`,
			"animationstart::after@20 transitionend::before@100 animationend::after@200"},
		"computed style of them": {`<style>#a::before { content: "x"; width: 30px; display: block }</style><script>const c = getComputedStyle(a, "::before"); log.push(c.content, c.width, getComputedStyle(a, ":after").content, getComputedStyle(a).width)</script>`,
			"\\\"x\\\" 30px none 100px"},
		"animation of what is shown again": {`<script>a.style.animation = "k .1s"; p.className = "gone"; a.offsetWidth; hear(p, "animationend"); setTimeout(() => p.className = "", 200)</script>`,
			"animationend:k@300/0.1"},
	} {
		if got := motionLog(t, c.body); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, c.want)
		}
	}
}

// A page that slides one view out and another in takes the old one away, and
// lets the user type, when the transition has ended.
func TestSlideBetweenViews(t *testing.T) {
	got := motionLog(t, `<style>.box { overflow-x: hidden } .in .view { transform: translateZ(0) } .out .view { transform: translate3d(-100%, 0, 0) }
		.moves .view { transition: transform .3s cubic-bezier(.4, 0, .2, 1) }</style>
		<div id=box class="box in"><div class=view id=list>accounts</div></div><script>
		requestAnimationFrame(() => {
			box.offsetWidth;
			box.classList.add("moves");
			requestAnimationFrame(() => {
				box.addEventListener("transitionend", () => { list.remove(); log.push("form"); }, { once: true });
				box.classList.replace("in", "out");
			});
		})</script>`)
	if got != "form" {
		t.Errorf("the page shows %q, want the form", got)
	}
}

// What an element shows while it moves, at some times after its start.
func TestMotionShows(t *testing.T) {
	const ms = time.Millisecond
	for _, c := range []struct {
		name, css, then, prop string
		at                    []time.Duration
		want                  []string
	}{
		{"fade", "transition: opacity .1s linear", "opacity: 0", "opacity", []time.Duration{0, 25 * ms, 75 * ms, 100 * ms}, []string{"1", "0.75", "0.25", "0"}},
		{"after a delay", "transition: opacity .1s linear .1s", "opacity: 0", "opacity", []time.Duration{50 * ms, 150 * ms, 250 * ms}, []string{"1", "0.5", "0"}},
		{"slide", "transition: transform .1s linear", "transform: translateX(-100%)", "transform", []time.Duration{25 * ms, 100 * ms}, []string{"matrix(1, 0, 0, 1, -50, 0)", "matrix(1, 0, 0, 1, -200, 0)"}},
		{"color", "transition: color .1s linear", "color: rgb(100, 200, 0)", "color", []time.Duration{50 * ms, 100 * ms}, []string{"rgb(50, 100, 0)", "rgb(100, 200, 0)"}},
		{"width", "transition: width .1s linear", "width: 400px", "width", []time.Duration{50 * ms, 100 * ms}, []string{"300px", "400px"}},
		{"another property", "transition: opacity .1s", "width: 400px", "width", []time.Duration{0}, []string{"400px"}},
		{"keyframes", "", "animation: k .1s linear", "opacity", []time.Duration{0, 25 * ms, 50 * ms, 75 * ms, 100 * ms}, []string{"0", "0.25", "0.5", "0.75", "1"}},
		{"there and back", "", "animation: k .1s linear 2 alternate forwards", "opacity", []time.Duration{75 * ms, 125 * ms, 250 * ms}, []string{"0.75", "0.75", "0"}},
		{"backwards", "", "animation: k .1s linear reverse", "opacity", []time.Duration{25 * ms}, []string{"0.75"}},
		{"three frames", "", "animation: three .1s linear", "margin-left", []time.Duration{25 * ms, 50 * ms, 75 * ms}, []string{"10px", "20px", "10px"}},
		{"stays", "", "animation: gone .1s linear forwards", "opacity", []time.Duration{50 * ms, 300 * ms}, []string{"0.5", "0"}},
		{"doesn't stay", "", "animation: gone .1s linear", "opacity", []time.Duration{50 * ms, 300 * ms}, []string{"0.5", "1"}},
		{"before it", "", "animation: k .1s linear .1s both", "opacity", []time.Duration{50 * ms, 150 * ms}, []string{"0", "0.5"}},
		{"not before it", "", "animation: k .1s linear .1s", "opacity", []time.Duration{50 * ms, 150 * ms}, []string{"1", "0.5"}},
		{"paused", "", "animation: k .1s linear -25ms paused", "opacity", []time.Duration{50 * ms}, []string{"0.25"}},
		{"fade of ::before", "} #a::before { content: 'x'; transition: opacity .1s linear } #a[style]::before { opacity: 0", "color: red", "opacity", []time.Duration{25 * ms, 100 * ms}, []string{"0.75", "0"}},
		{"keyframes of ::before", "} #a::before { content: 'x'; animation: k 1s linear infinite", "color: red", "opacity", []time.Duration{0, 250 * ms, 1250 * ms}, []string{"0", "0.25", "0.25"}},
		{"both of them", "transition: opacity .1s linear } #a::before { content: 'x'; margin-left: 0; animation: three .1s linear infinite", "opacity: 0", "margin-left", []time.Duration{25 * ms, 50 * ms}, []string{"10px", "20px"}},
		{"important wins", "", "animation: k .1s linear; opacity: .9 !important", "opacity", []time.Duration{50 * ms}, []string{"0.9"}},
	} {
		p, err := LoadHTMLWithOptions(t.Context(), "https://example.test/", `<!doctype html><style>
			#a { width: 200px; height: 20px; color: #000; `+c.css+` }
			@keyframes k { from { opacity: 0 } } @keyframes gone { to { opacity: 0 } } @keyframes three { 50% { margin-left: 20px } }
			</style><div id=a>x</div><script>setTimeout(() => 0, 9999)</script>`, Options{Settle: ms})
		if err != nil {
			t.Fatal(err)
		}
		p.ShowMotion()
		p.LayoutBox(800, nil)
		if err := p.Eval(`a.style.cssText = "`+c.then+`"; a.offsetWidth`, "then"); err != nil {
			t.Fatal(err)
		}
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
			if strings.Contains(c.css, "::before") {
				got = p.ComputedPart(n, "::before", c.prop)
			}
			if got != c.want[i] {
				t.Errorf("%s: %s is %s after %v, want %s", c.name, c.prop, got, at, c.want[i])
			}
		}
		p.Close()
	}
}

// Turned back half way, a transition takes the same half back.
func TestTransitionTurnsBack(t *testing.T) {
	got := motionLog(t, `<style>#a { transition: opacity .1s linear }</style><script>a.offsetWidth; hear(a, "transitionend"); a.className = "on"; a.offsetWidth;
		setTimeout(() => { a.className = ""; a.offsetWidth }, 40)</script>`)
	if got != "transitionend:opacity@80/0.04" {
		t.Errorf("got %s", got)
	}
}

func TestReducedMotion(t *testing.T) {
	defer css.SetReducedMotion(false)
	for _, on := range []bool{false, true} {
		css.SetReducedMotion(on)
		got := motionLog(t, `<script>log.push(matchMedia("(prefers-reduced-motion: reduce)").matches, matchMedia("(prefers-reduced-motion: no-preference)").matches, matchMedia("(prefers-reduced-motion)").matches)</script>`)
		if want := map[bool]string{false: "false true false", true: "true false true"}[on]; got != want {
			t.Errorf("reduced motion %v: %s, want %s", on, got, want)
		}
	}
}
