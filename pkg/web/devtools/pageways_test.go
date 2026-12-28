package devtools

import (
	"encoding/json"
	"strings"
	"testing"
)

// An inline module is in the page, at the line it has there, and one that a script makes has
// no address.
func TestInlineModulePlaces(t *testing.T) {
	p := newProbe(t, "<!DOCTYPE html>\n<body>\n  <script type=module>\nwindow.a = new Error('x').stack\n"+
		"const s = document.createElement('script'); s.type = 'module'; s.textContent = 'window.b = new Error(\"y\").stack'; document.head.append(s)</script>\n"+
		"<script type=module>  window.c = new Error('z').stack</script>")
	for range 200 {
		if at(p.eval("typeof c", ""), "result.value") == "string" {
			break
		}
		p.b.tick()
	}
	page := at(p.eval("location.href", ""), "result.value").(string)
	for name, want := range map[string]string{"a": page + ":4:12", "b": "<anonymous>:1:12", "c": page + ":6:34"} {
		if got, _ := at(p.eval("window."+name, ""), "result.value").(string); !strings.HasSuffix(got, "at "+want) {
			t.Errorf("%s: %q, want at %s", name, got, want)
		}
	}
}

// What a page adds to Object.prototype changes nothing for the functions of the console.
func TestConsoleOnChangedPrototype(t *testing.T) {
	p := newProbe(t, `<!DOCTYPE html><body onclick="void 0">`)
	p.eval(`Object.prototype.get = () => "bad"; Object.prototype.set = () => "bad"; Object.prototype.value = "bad"; 1`, "")
	v := p.call("Runtime.evaluate", `{"expression":"getEventListeners(document.body).click.length","includeCommandLineAPI":true}`)
	if at(v, "result.value") != 1.0 {
		t.Error(v)
	}
}

// The words of a class list are shown too when a script logs it.
func TestLoggedClassList(t *testing.T) {
	p := newProbe(t, `<!DOCTYPE html><p id=d class="c1 c2">`)
	p.call("Runtime.enable", `{}`)
	p.eval("console.log(d.classList)", "")
	b, _ := json.Marshal(p.events("Runtime.consoleAPICalled"))
	if !strings.Contains(string(b), `{"name":"1","type":"string","value":"c2"}`) {
		t.Error(string(b))
	}
}

// Frames that go nowhere are among the contexts of the console too.
func TestEmptyFrameContexts(t *testing.T) {
	p := newProbe(t, `<!DOCTYPE html><iframe></iframe><iframe src="about:blank"></iframe>`)
	p.call("Runtime.enable", `{}`)
	if n := len(p.events("Runtime.executionContextCreated")); n != 3 {
		t.Errorf("%d contexts, want 3", n)
	}
}

func TestNamesOfPrototypes(t *testing.T) {
	p := newProbe(t, `<p>`)
	p.call("Runtime.enable", `{}`)
	for src, want := range map[string]string{
		"Function.prototype":         "function () { [native code] }",
		"Uint8Array.prototype":       "TypedArray",
		"Array.prototype":            "Array(0)",
		"RegExp.prototype":           "Object",
		"Date.prototype":             "Object",
		"Error.prototype":            "Object",
		"Object.prototype":           "Object",
		"HTMLElement.prototype":      "HTMLElement",
		"Promise.prototype":          "Promise",
		"Symbol.prototype":           "Symbol",
		"Number.prototype":           "Number",
		"String.prototype":           "String",
		"Boolean.prototype":          "Boolean",
		"Map.prototype":              "Map",
		"(class A {}).prototype":     "Object",
		"new (class A {})":           "A",
		"({constructor: class A{}})": "Object",
	} {
		if got := at(p.call("Runtime.evaluate", `{"expression":`+quoted(src)+`}`), "result.description"); got != want {
			t.Errorf("%s: %v, want %s", src, got, want)
		}
	}
	var last float64
	for range 2 {
		id := at(p.call("Runtime.evaluate", `{"expression":"new ArrayBuffer(8)"}`), "result.objectId").(string)
		l, _ := at(p.call("Runtime.getProperties", `{"objectId":"`+id+`","ownProperties":true}`), "internalProperties").([]any)
		n := 0.0
		for _, one := range l {
			if m := one.(map[string]any); m["name"] == "[[ArrayBufferData]]" {
				n, _ = at(m, "value.value").(float64)
			}
		}
		if n <= last {
			t.Errorf("the number of an ArrayBuffer's data is %v after %v", n, last)
		}
		last = n
	}
}

// The console's button lets go of $_ and of the counters, in each session.
func TestDiscardedConsole(t *testing.T) {
	p := newProbe(t, `<p>`)
	p.call("Runtime.enable", `{}`)
	last := func() any {
		return at(p.call("Runtime.evaluate", `{"expression":"$_","includeCommandLineAPI":true,"objectGroup":"other"}`), "result.type")
	}
	count := func() any {
		p.call("Runtime.evaluate", `{"expression":"console.count()"}`)
		l := p.events("Runtime.consoleAPICalled")
		return at(l[len(l)-1], "args.0.value")
	}
	for _, clear := range []func(){
		func() { p.call("Runtime.discardConsoleEntries", `{}`) },
		func() { p.call("Runtime.evaluate", `{"expression":"console.clear()"}`) },
	} {
		p.call("Runtime.evaluate", `{"expression":"({a: 1})","includeCommandLineAPI":true,"objectGroup":"console"}`)
		if a, b, c := last(), count(), count(); a != "object" || b != "default: 1" || c != "default: 2" {
			t.Error("before clearing: ", a, b, c)
		}
		clear()
		if got := last(); got != "undefined" {
			t.Errorf("$_ is of type %v after clearing", got)
		}
		if got := count(); got != "default: 1" {
			t.Errorf("the counter says %v", got)
		}
		p.call("Runtime.evaluate", `{"expression":"console.countReset()"}`)
	}
}
