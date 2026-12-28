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
