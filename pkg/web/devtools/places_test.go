package devtools

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// The other Event Listener Breakpoints: a script stops at each place, and not at one that
// isn't asked for.
func TestPlaces(t *testing.T) {
	o := newOwn(t, site(t, map[string]string{"/": `<!DOCTYPE html><body><div id=a></div>`})+"/")
	got := stops(t, o)
	is := func(script string, want ...string) {
		t.Helper()
		*got = nil
		o.run(script)
		o.settle(100 * time.Millisecond)
		for i, w := range want {
			want[i] = `EventListener {"eventName":"instrumentation:` + w + `"}`
		}
		if !slices.Equal(*got, want) {
			t.Errorf("%s\n got %s\nwant %s", script, strings.Join(*got, "\n     "), strings.Join(want, "\n     "))
		}
	}
	for _, c := range [][2]string{
		{"setTimeout", `setTimeout(() => {}, 1)`},
		{"setTimeout.callback", `setTimeout(() => {}, 1)`},
		{"clearTimeout", `clearTimeout(setTimeout(() => {}, 1000)); clearTimeout(99999)`},
		{"setInterval", `clearInterval(setInterval(() => {}, 1000))`},
		{"setInterval.callback", `i = setInterval(() => { clearInterval(i) }, 1)`},
		{"clearInterval", `clearInterval(setInterval(() => {}, 1000))`},
		{"requestAnimationFrame", `requestAnimationFrame(() => {})`},
		{"requestAnimationFrame.callback", `requestAnimationFrame(() => {})`},
		{"cancelAnimationFrame", `cancelAnimationFrame(requestAnimationFrame(() => {}))`},
		{"Element.setInnerHTML", `a.innerHTML = "<p>"`},
		{"canvasContextCreated", `c = document.createElement("canvas"); c.getContext("2d"); c.getContext("2d")`},
		{"Geolocation.getCurrentPosition", `navigator.geolocation.getCurrentPosition(() => {}, () => {})`},
		{"Geolocation.watchPosition", `navigator.geolocation.watchPosition(() => {}, () => {})`},
		{"scriptFirstStatement", `s = document.createElement("script"); s.text = "a.title = 1"; document.body.append(s)`},
		{"audioContextCreated", `s = new AudioContext`},
		{"audioContextSuspended", `s.suspend()`},
		{"audioContextResumed", `s.resume().catch(() => {})`},
		{"audioContextClosed", `s.close()`},
		{"Notification.requestPermission", `Notification.requestPermission().catch(() => {})`},
		{"Document.write", `document.write("x")`},
	} {
		o.do("EventBreakpoints.setInstrumentationBreakpoint", `{"eventName":"`+c[0]+`"}`)
		is(c[1], c[0])
		o.do("EventBreakpoints.removeInstrumentationBreakpoint", `{"eventName":"`+c[0]+`"}`)
	}
	is(`clearTimeout(setTimeout(() => {}, 1))`)
	o.do("EventBreakpoints.setInstrumentationBreakpoint", `{"eventName":"setTimeout"}`)
	o.do("EventBreakpoints.disable", "")
	is(`setTimeout(() => {}, 1)`)
}

// The three ways of a script to give a page text that its policy refuses.
func TestPlacesOfRefusedTexts(t *testing.T) {
	for _, s := range []string{
		`b.setAttribute("onclick", "x = 1")`,
		`{ const s = document.createElement("script"); s.innerText = "x = 1"; document.body.append(s) }`,
		`{ const a = document.createElement("a"); a.href = "javascript:x = 1"; document.body.append(a); a.click() }`,
	} {
		o := newOwn(t, site(t, map[string]string{"/": `<!DOCTYPE html><meta http-equiv=Content-Security-Policy content="script-src 'self'"><button id=b>x</button>`})+"/")
		got := stops(t, o)
		o.do("DOMDebugger.setInstrumentationBreakpoint", `{"eventName":"scriptBlockedByCSP"}`)
		o.run(s)
		o.settle(0)
		if want := `EventListener {"directiveText":"script-src 'self'","eventName":"instrumentation:scriptBlockedByCSP"}`; !slices.Equal(*got, []string{want}) {
			t.Errorf("%s: %q", s, *got)
		}
	}
}

// A policy that forbids a text to run.
func TestPlaceOfPolicy(t *testing.T) {
	o := newOwn(t, site(t, map[string]string{"/": `<!DOCTYPE html><meta http-equiv=Content-Security-Policy content="script-src 'self' 'unsafe-inline'"><body><script>function f() { try { eval("1") } catch {} }</script>`})+"/")
	got := stops(t, o)
	o.do("EventBreakpoints.setInstrumentationBreakpoint", `{"eventName":"scriptBlockedByCSP"}`)
	o.run(`f()`)
	if want := `EventListener {"directiveText":"script-src 'self' 'unsafe-inline'","eventName":"instrumentation:scriptBlockedByCSP"}`; !slices.Equal(*got, []string{want}) {
		t.Errorf("got %s", *got)
	}
}
