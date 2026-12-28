package devtools

import (
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// What the tools run first in each document finds the functions that they have added,
// also in a frame that has no scripts of its own, and it ends with the tools.
func TestFirstScripts(t *testing.T) {
	p := newProbe(t, "<p>")
	p.call("Runtime.enable", "")
	p.call("Runtime.addBinding", `{"name":"send"}`)
	p.call("Page.addScriptToEvaluateOnNewDocument", `{"source":"send('first'); window.first = 1"}`)
	add := func(name, html string) {
		p.eval(name+" = document.createElement('iframe'); "+name+".srcdoc = '"+html+"'; document.body.append("+name+"); 1", "")
		for range 40 {
			time.Sleep(10 * time.Millisecond)
			p.b.tick()
		}
	}
	add("a", "<p>plain")
	add("b", "<script>second = window.first + 1</script>")
	if l := p.events("Runtime.bindingCalled"); len(l) != 2 || at(l[0], "payload") != "first" {
		t.Errorf("the function was called %d times: %v", len(l), l)
	}
	if v := at(p.eval("[a.contentWindow.first, b.contentWindow.second].join()", ""), "result.value"); v != "1,2" {
		t.Errorf("in the frames: %v", v)
	}
	wants := func() bool { return fetch.WantsScripts(fetch.WithWatch(t.Context(), p.s.target.Watch())) }
	if !wants() {
		t.Error("the page's documents aren't asked for scripts")
	}
	p.s.Close()
	p.b.tick()
	if wants() {
		t.Error("a script is left after the end of the session")
	}
}

// The error of a request that failed says which one it was.
func TestErrorOfARequest(t *testing.T) {
	p := newProbe(t, "<p>")
	p.call("Runtime.enable", "")
	p.call("Network.enable", "")
	p.eval("said = 0; fetch('http://127.0.0.1:9/').catch(e => { said = 1; throw e }); 1", "")
	for end := time.Now().Add(10 * time.Second); len(p.events("Runtime.exceptionThrown")) == 0 && time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		p.b.tick()
	}
	asked, thrown := p.events("Network.requestWillBeSent"), p.events("Runtime.exceptionThrown")
	if len(asked) != 1 || len(thrown) != 1 {
		t.Fatalf("%d requests, %d errors", len(asked), len(thrown))
	}
	if id := at(thrown[0], "exceptionDetails.exceptionMetaData.requestId"); id == nil || id != at(asked[0], "requestId") {
		t.Errorf("the error is of %v, not %v", id, at(asked[0], "requestId"))
	}
	if v := at(p.eval("typeof __know", ""), "result.value"); v != "undefined" {
		t.Errorf("a page sees __know: %v", v)
	}
}

// A first script can run in the page shown too, with the functions of the command line.
func TestFirstScriptNow(t *testing.T) {
	p := newProbe(t, "<p>")
	p.call("Runtime.enable", "")
	p.call("Debugger.enable", "")
	p.call("Page.addScriptToEvaluateOnNewDocument", `{"source":"now = typeof $$","includeCommandLineAPI":true,"runImmediately":true}`)
	if v := at(p.eval("now + typeof $$\n//# sourceURL=a.js", ""), "result.value"); v != "functionundefined" {
		t.Errorf("it ran as %v", v)
	}
	l := p.events("Debugger.scriptParsed")
	if d := l[len(l)-1]; at(d, "url") != "a.js" || at(d, "embedderName") != "" {
		t.Errorf("a script that names itself: %v", d)
	}
}
