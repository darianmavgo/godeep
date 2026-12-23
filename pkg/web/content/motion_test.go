package content

import (
	"strings"
	"testing"
	"time"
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
			"transitionrun:opacity@0/0 transitionstart:opacity@0/0 transitionrun:width@0/0 transitionstart:width@50/0 transitionend:opacity@100/0.1 transitionend:width@250/0.2"},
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
		"hidden later": {`<script>a.offsetWidth; hear(a, "transitionend", "transitioncancel"); a.className = "on"; setTimeout(() => p.className = "gone", 150)</script>`, "transitionend:opacity@100/0.1 transitioncancel:width@250/0"},
		"taken out":    {`<script>a.offsetWidth; hear(a, "transitionend", "transitioncancel"); a.className = "on"; setTimeout(() => a.remove(), 50)</script>`, ""},
		"changed again": {`<style>#a { transition: opacity .1s }</style><script>a.offsetWidth; hear(a, "transitionend", "transitioncancel"); a.className = "on";
			setTimeout(() => a.style.opacity = .5, 50)</script>`, "transitioncancel:opacity@50/0 transitionend:opacity@150/0.1"},
		"a page's own": {`<script>hear(a, "webkitTransitionEnd"); a.dispatchEvent(new TransitionEvent("transitionend"))</script>`, ""},
		"animation": {`<script>hear(p, "animationstart", "animationend"); a.style.animation = "k .1s ease 2 50ms both"</script>`,
			"animationstart:k@50/0 animationend:k@250/0.2"},
		"endless animation": {`<script>hear(p, "animationstart", "animationend"); a.style.animation = "k 10ms infinite"</script>`, "animationstart:k@0/0"},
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
