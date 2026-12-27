package devtools

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
)

// talker sends commands to a tab, and keeps the events it gets.
type talker struct {
	t      *testing.T
	b      *tab
	s      *Session
	id     int
	answer string
	events []string
	mu     sync.Mutex // events may come at any time
}

// said are the events until now.
func (c *talker) said() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.events)
}

func newTalker(t *testing.T, b *tab) *talker {
	c := &talker{t: t, b: b}
	c.s = NewSession(b, func(m []byte) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if strings.HasPrefix(string(m), `{"method"`) {
			c.events = append(c.events, string(m))
		} else {
			c.answer = string(m)
		}
	})
	b.shown = c.s.Shows
	t.Cleanup(c.s.Close)
	return c
}

// ask sends a command and returns its result, or the message of its error.
func (c *talker) ask(method, params string) string {
	c.t.Helper()
	c.id++
	c.answer = ""
	c.s.Receive([]byte(fmt.Sprintf(`{"id":%d,"method":%q,"params":%s}`, c.id, method, params)))
	c.b.tick()
	var m struct {
		ID     int
		Result json.RawMessage
		Error  *Error
	}
	if err := json.Unmarshal([]byte(c.answer), &m); err != nil || m.ID != c.id {
		c.t.Fatalf("%s: answer %q", method, c.answer)
	}
	if m.Error != nil {
		return "error: " + m.Error.Message
	}
	return string(m.Result)
}

func (c *talker) eval(js string) string {
	c.t.Helper()
	s, _, err := c.b.page.Runtime.EvalText(js, "test")
	if err != nil {
		c.t.Fatal(err)
	}
	return s
}

func TestInput(t *testing.T) {
	at := site(t, map[string]string{"/": `<!doctype html><body style="margin:0;height:3000px">
<button id=b style="position:absolute;left:0;top:0;width:100px;height:40px">b</button>
<input id=i style="position:absolute;left:0;top:50px;width:200px;height:30px;box-sizing:border-box">
<a href="/two" style="position:absolute;left:0;top:100px;width:100px;height:40px">two</a>
<script>var log = [];
for (const n of ["mousedown", "mouseup", "click", "dblclick", "contextmenu"]) b.addEventListener(n, (e) => log.push(n + e.button + e.detail + (e.shiftKey ? "S" : "") + e.isTrusted));
for (const n of ["keydown", "keypress", "keyup", "input"]) document.addEventListener(n, (e) => log.push(n + ":" + (e.key ?? e.data) + (e.ctrlKey ? "C" : "")));
addEventListener("wheel", (e) => log.push("wheel" + e.deltaY));
const said = () => log.splice(0).join(" ");</script>`, "/two": "<title>Two</title>"})
	c := newTalker(t, newTab(t, at+"/"))
	mouse := func(typ, button string, x, y, mods int) {
		t.Helper()
		if got := c.ask("Input.dispatchMouseEvent", fmt.Sprintf(`{"type":%q,"button":%q,"x":%d,"y":%d,"modifiers":%d,"clickCount":1}`, typ, button, x, y, mods)); got != "{}" {
			t.Errorf("%s: %s", typ, got)
		}
	}
	key := func(typ, key, text string, mods int) {
		t.Helper()
		if got := c.ask("Input.dispatchKeyEvent", fmt.Sprintf(`{"type":%q,"key":%q,"text":%q,"modifiers":%d}`, typ, key, text, mods)); got != "{}" {
			t.Errorf("%s: %s", typ, got)
		}
	}
	said := func(what, want string) {
		t.Helper()
		if got := c.eval("said()"); got != want {
			t.Errorf("%s\n got %s\nwant %s", what, got, want)
		}
	}
	mouse("mousePressed", "left", 10, 10, 8)
	mouse("mouseReleased", "left", 10, 10, 8)
	said("click", "mousedown01Strue mouseup01Strue click01Strue")
	mouse("mousePressed", "right", 90, 30, 0)
	mouse("mouseReleased", "right", 90, 30, 0)
	said("right button", "mousedown21true mouseup21true contextmenu20true")

	mouse("mousePressed", "left", 10, 60, 0)
	mouse("mouseReleased", "left", 10, 60, 0)
	key("keyDown", "h", "h", 0)
	key("keyUp", "h", "", 0)
	said("a letter", "keydown:h keypress:h input:h keyup:h")
	key("rawKeyDown", "i", "", 0)
	key("char", "i", "i", 0)
	key("keyUp", "i", "", 0)
	c.ask("Input.insertText", `{"text":" höher"}`)
	if got := c.eval("i.value"); got != "hi höher" {
		t.Errorf("value %q", got)
	}
	c.eval("said()")
	key("rawKeyDown", "a", "", 2)
	key("keyUp", "a", "", 2)
	said("Ctrl+A", "keydown:aC keyup:aC")
	key("rawKeyDown", "Backspace", "", 0)
	if got := c.eval("i.value"); got != "" {
		t.Errorf("value %q after Ctrl+A and Backspace", got)
	}
	c.eval("said()")

	if got := c.ask("Input.dispatchMouseEvent", `{"type":"mouseWheel","x":300,"y":300,"deltaX":0,"deltaY":120}`); got != "{}" {
		t.Error(got)
	}
	if got := c.eval("scrollY + said()"); got != "120wheel120" {
		t.Errorf("wheel: %s", got)
	}
	c.eval("scrollTo(0, 0)")

	for _, bad := range [][3]string{
		{"Input.dispatchMouseEvent", `{"type":"x","x":1,"y":1}`, "Unexpected event type 'x'"},
		{"Input.dispatchMouseEvent", `{"type":"mouseMoved","x":1}`, "Invalid parameters"},
		{"Input.dispatchMouseEvent", `{"type":"mouseMoved","x":1,"y":1,"button":"top"}`, "Invalid mouse button"},
		{"Input.dispatchMouseEvent", `{"type":"mouseMoved","x":1e300,"y":1}`, "Invalid coordinates"},
		{"Input.dispatchMouseEvent", `{"type":"mouseMoved","x":1,"y":1,"force":2}`, "'force' should be in the range of [0,1]"},
		{"Input.dispatchMouseEvent", `{"type":"mouseWheel","x":1,"y":1}`, "'deltaX' and 'deltaY' are expected for mouseWheel event"},
		{"Input.dispatchKeyEvent", `{"type":"x"}`, "Unexpected event type 'x'"},
		{"Input.dispatchKeyEvent", `{"type":"char","text":"abcd"}`, "Invalid 'text' parameter"},
		{"Input.dispatchKeyEvent", `{"type":"keyUp","windowsVirtualKeyCode":-1}`, "Invalid 'windowsVirtualKeyCode' parameter"},
	} {
		if got := c.ask(bad[0], bad[1]); got != "error: "+bad[2] {
			t.Errorf("%s %s: %s", bad[0], bad[1], got)
		}
	}

	mouse("mousePressed", "left", 10, 110, 0)
	mouse("mouseReleased", "left", 10, 110, 0)
	if !strings.HasSuffix(c.b.page.URL, "/two") {
		t.Errorf("the link led to %s", c.b.page.URL)
	}
}
