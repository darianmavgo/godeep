package devtools

import (
	"fmt"
	"strings"
	"testing"
)

// What the Console may show while its user still types: calls that change nothing,
// as Chromium 162 has them, and none that do.
func TestHostCallsWhileTyping(t *testing.T) {
	p := newProbe(t, `<p>text</p>`)
	p.eval(`var m = new DOMMatrix(), u = new URLSearchParams("a=1"), place = document.caretPositionFromPoint(9, 20)`, "")
	const only = `,"throwOnSideEffect":true`
	refused := func(s string) bool {
		return strings.Contains(fmt.Sprint(p.eval(s, only)), "Possible side-effect in debug-evaluate")
	}
	for _, s := range []string{
		`localStorage.key(0)`, `m.scale(2)`, `m.translate(1, 2)`, `m.rotate(1)`, `m.multiply({a: 2})`, `u.get("a")`, `u.getAll("a")`,
		`document.fonts.check("12px serif")`, `URL.parse("https://a.example/?a=1").toJSON()`, `URL.parse("https://a.example/?a=1").searchParams.get("a")`,
	} {
		if refused(s) {
			t.Errorf("%s counts as a change", s)
		}
	}
	for _, s := range []string{`new Worker("a.js")`, `new SharedWorker("a.js")`, `new Worker`, `localStorage.setItem("a", "b")`, `u.append("a", "b")`} {
		if !refused(s) {
			t.Errorf("%s does not count as a change", s)
		}
	}
}

func TestConsoleKeys(t *testing.T) {
	p := newProbe(t, ``)
	for s, want := range map[string]string{
		`keys({1: 2, b: 3})`:                   `[1,"b"]`,
		`keys([5, 6])`:                         `[0,1]`,
		`keys("ab")`:                           `[]`,
		`keys({4294967294: 1, 4294967295: 2})`: `[4294967294,"4294967295"]`,
	} {
		if got := at(p.eval("JSON.stringify("+s+")", `,"includeCommandLineAPI":true`), "result.value"); got != want {
			t.Errorf("%s is %v, not %s", s, got, want)
		}
	}
}

func TestWindowPreview(t *testing.T) {
	p := newProbe(t, ``)
	v := p.eval("window", `,"generatePreview":true`)
	for i, want := range []string{"window", "self", "document", "name", "location"} {
		if got := at(v, fmt.Sprintf("result.preview.properties.%d.name", i)); got != want {
			t.Errorf("property %d is %v, not %s", i, got, want)
		}
	}
}

func TestNestedErrors(t *testing.T) {
	p := newProbe(t, ``)
	p.call("Runtime.enable", `{}`)
	p.eval(`addEventListener("error", () => { throw "two" }); addEventListener("error", () => { throw "three" }); setTimeout(() => { throw "one" })`, "")
	for range 5 {
		p.b.tick()
	}
	got := fmt.Sprint(p.events("Runtime.exceptionThrown"))
	a, b, c := strings.Index(got, "one"), strings.Index(got, "two"), strings.Index(got, "three")
	if a < 0 || b < a || c < b {
		t.Errorf("the errors are at %d, %d and %d of %s", a, b, c, got)
	}
}

func TestShownInConsole(t *testing.T) {
	p := newProbe(t, `<p class="a b">text</p>`)
	v := p.eval(`trustedTypes.createPolicy("p", {createHTML: (s) => s}).createHTML("<b>")`, "")
	if got := at(v, "result.description"); got != "<b>" {
		t.Errorf("a TrustedHTML is shown as %v", got)
	}
	v = p.eval(`document.querySelector("p").classList`, `,"generatePreview":true`)
	if a, b := at(v, "result.preview.properties.0.value"), at(v, "result.preview.properties.1.value"); a != "a" || b != "b" {
		t.Errorf("the class list shows %v and %v", a, b)
	}
	if v = p.eval("document.all", `,"generatePreview":true`); at(v, "result.preview") == nil {
		t.Errorf("document.all has no preview: %v", v)
	}
	p.eval("navigator.userActivation.hasBeenActive", "")
	if got := at(p.eval("navigator.userActivation.hasBeenActive", ""), "result.value"); got != false {
		t.Errorf("the user counts as active before: %v", got)
	}
	if got := at(p.eval("navigator.userActivation.isActive", `,"userGesture":true`), "result.value"); got != true {
		t.Errorf("a script of the console doesn't count as the user: %v", got)
	}
	v = p.call("Runtime.evaluate", `{"expression":"'\ud83d'.charCodeAt(0)"}`)
	if got := at(v, "result.value"); got != float64(0xd83d) {
		t.Errorf("half a pair is %v", got)
	}
}

// What the browser says about a script is no message of the page's console, and it
// has its place and stack.
func TestWarningOfBrowser(t *testing.T) {
	p := newProbe(t, `<form id="f"></form>`)
	p.call("Runtime.enable", `{}`)
	p.call("Log.enable", `{}`)
	p.eval("console.warn = () => { throw 1 };\nfunction sends() { const f = document.querySelector('form'); f.remove(); f.requestSubmit(); }\nsends()\n//# sourceURL=sends.js", "")
	l := p.events("Log.entryAdded")
	if len(l) != 1 {
		t.Fatalf("%d messages: %v", len(l), l)
	}
	e := l[0]["entry"]
	for path, want := range map[string]any{
		"source": "javascript", "level": "warning", "text": "Form submission canceled because the form is not connected", "url": "sends.js",
		"lineNumber": 1.0, "stackTrace.callFrames.0.functionName": "sends", "stackTrace.callFrames.1.lineNumber": 2.0,
	} {
		if got := at(e, path); got != want {
			t.Errorf("%s is %v, not %v", path, got, want)
		}
	}
	if l := p.events("Runtime.consoleAPICalled"); len(l) != 0 {
		t.Errorf("the page's console had %v", l)
	}
}
