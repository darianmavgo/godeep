package devtools

import (
	"slices"
	"testing"
	"time"
)

// Which script made a node, as Chromium says it.
func TestMade(t *testing.T) {
	like(t, "made", map[string]string{"/": `<!DOCTYPE html><body><div id=old></div><template id=t><p class=copy>1</p></template><script>
function make() {
  const d = document.createElement("div"); d.id = "made";
  d.append(document.createTextNode("t"), document.createComment("c"));
  document.body.append(d);
}
function html() { old.innerHTML = "<b id=b>x<i id=i></i></b>"; }
const outer = () => { make(); html(); };
function copies() { const c = t.content.cloneNode(true); c.firstChild.id = "copy"; document.body.append(c); const k = made.cloneNode(true); k.id = "again"; document.body.append(k); }
function rest() {
  old.insertAdjacentHTML("afterend", "<u id=u>1</u>");
  const s = document.createElementNS("http://www.w3.org/2000/svg", "svg"); s.id = "svg"; document.body.append(s);
  const im = new Image; im.id = "im"; document.body.append(im);
  const o = document.importNode(old, false); o.id = "imported"; document.body.append(o);
  document.body.append(document.createRange().createContextualFragment("<s id=frag>"));
}
</script>`},
		`DOM.getDocument {"depth": 1}`,
		`DOM.setNodeStackTracesEnabled {"enable": true}`,
		`Runtime.evaluate {"expression": "outer()"}`,
		`Runtime.evaluate {"expression": "copies()"}`,
		`Runtime.evaluate {"expression": "rest()"}`,
		`DOM.getNodeStackTraces NODE #old`,
		`DOM.getNodeStackTraces NODE #made`,
		`DOM.getNodeStackTraces NODE #b`,
		`DOM.getNodeStackTraces NODE #i`,
		`DOM.getNodeStackTraces NODE #copy`,
		`DOM.getNodeStackTraces NODE #again`,
		`DOM.getNodeStackTraces NODE #u`,
		`DOM.getNodeStackTraces NODE #svg`,
		`DOM.getNodeStackTraces NODE #im`,
		`DOM.getNodeStackTraces NODE #imported`,
		`DOM.getNodeStackTraces NODE #frag`,
		`DOM.getNodeStackTraces {"nodeId": 9999}`,
		`DOM.setNodeStackTracesEnabled {"enable": false}`,
		`DOM.getNodeStackTraces NODE #made`,
	)
}

// A script stops where a policy for Trusted Types is against what it does.
func TestViolations(t *testing.T) {
	o := newOwn(t, site(t, map[string]string{"/": `<!DOCTYPE html><meta http-equiv=Content-Security-Policy content="require-trusted-types-for 'script'; trusted-types ok"><body><div id=a></div><script>
function sink() { try { a.innerHTML = "<p>" } catch {} }
function policy(n) { try { trustedTypes.createPolicy(n, {}) } catch {} }
</script>`})+"/")
	got := stops(t, o)
	is := func(script string, want ...string) {
		t.Helper()
		*got = nil
		o.run(script)
		for i, w := range want {
			want[i] = `CSPViolation {"violationType":"trustedtype-` + w + `-violation"}`
		}
		if !slices.Equal(*got, want) {
			t.Errorf("%s: got %s, want %s", script, *got, want)
		}
	}
	set := func(kinds string) { o.do("DOMDebugger.setBreakOnCSPViolation", `{"violationTypes":[`+kinds+`]}`) }
	is(`sink(); policy("bad")`)
	set(`"trustedtype-sink-violation"`)
	is(`sink(); policy("bad"); policy("ok")`, "sink")
	set(`"trustedtype-policy-violation"`)
	is(`sink(); policy("bad"); policy("ok2")`, "policy", "policy")
	set(``)
	is(`sink(); policy("bad")`)
}

// Frames that come after a breakpoint is set are told of it, and those that go are let go.
func TestBreaksInLaterFrames(t *testing.T) {
	o := newOwn(t, site(t, map[string]string{"/": `<!DOCTYPE html><body>`, "/f": `<!DOCTYPE html><body><script>x = 1</script>`})+"/")
	o.do("Debugger.enable", "")
	o.do("EventBreakpoints.setInstrumentationBreakpoint", `{"eventName":"setTimeout"}`)
	b := o.s.breaker()
	o.run(`f = document.createElement("iframe"); f.src = "/f"; document.body.append(f)`)
	o.settle(300 * time.Millisecond)
	if len(b.on) != 2 {
		t.Errorf("%d pages know of it, not 2", len(b.on))
	}
	o.run(`f.remove()`)
	o.settle(300 * time.Millisecond)
	if len(b.on) != 1 {
		t.Errorf("%d pages know of it, not 1", len(b.on))
	}
}

// Console tells of what frames say too.
func TestOldConsoleFrames(t *testing.T) {
	like(t, "oldconsole", map[string]string{"/": `<!DOCTYPE html><body><script>console.log("one")</script><iframe id=f src="/f"></iframe>`,
		"/f": `<!DOCTYPE html><script>console.warn("two", 2); function say(x) { console.error(x) }</script>`},
		`Console.enable`,
		`run f.contentWindow.say("three")`,
		`run f.contentWindow.location.reload(); 0`,
		`Console.disable`,
		`run f.contentWindow.say("four")`,
	)
}
