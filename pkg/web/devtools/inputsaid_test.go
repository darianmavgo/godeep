package devtools

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// What a client says of a key, a time or something dropped reaches scripts as it is.
// The answers wanted are Chromium 162's.
func TestInputSaid(t *testing.T) {
	at := site(t, map[string]string{"/": `<!doctype html><body style="margin:0">
<input id=i style="position:absolute;left:0;top:0;width:200px;height:30px">
<div id=d contenteditable style="position:absolute;left:0;top:50px;width:300px;height:60px"></div>
<script>let log = [];
const said = () => { const s = log.join(" "); log = []; return s; };
for (const n of ["keydown", "keypress", "keyup"]) addEventListener(n, (e) => log.push([n, e.key, e.code, e.keyCode, e.charCode, e.location].join()));
addEventListener("mousemove", (e) => log.push(Math.round(performance.timeOrigin + e.timeStamp)));
addEventListener("touchstart", () => log.push("touchstart"));
addEventListener("touchend", () => log.push("touchend"));
</script>`})
	o := newOwn(t, at+"/")
	say := func(what, method, params, want string) {
		t.Helper()
		o.do(method, params)
		o.run("0")
		if got := o.value("said()"); got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	key := "Input.dispatchKeyEvent"
	say("no code", key, `{"type":"rawKeyDown","key":"A","windowsVirtualKeyCode":65}`, "keydown,A,,65,0,0")
	say("a character", key, `{"type":"char","text":"é"}`, "keypress,,,233,233,0")
	say("the right one", key, `{"type":"keyUp","key":"Shift","code":"ShiftRight","windowsVirtualKeyCode":16,"location":2}`, "keyup,Shift,ShiftRight,16,0,2")

	when := time.Now().Add(-100 * time.Millisecond).UnixMilli()
	o.do("Input.dispatchMouseEvent", fmt.Sprintf(`{"type":"mouseMoved","x":250,"y":20,"timestamp":%f}`, float64(when)/1000))
	var got int64
	if _, err := fmt.Sscan(o.value("said()"), &got); err != nil || got < when-2 || got > when+2 {
		t.Errorf("the time is %d, want %d (%v)", got, when, err)
	}

	o.value(`requestAnimationFrame(() => { log.push("frame"); setTimeout(() => log.push("timeout")); }); ""`)
	o.do("Input.dispatchTouchEvent", `{"type":"touchStart","touchPoints":[{"x":250,"y":20}]}`)
	o.do("Input.dispatchTouchEvent", `{"type":"touchEnd","touchPoints":[]}`)
	o.settle(150 * time.Millisecond)
	if got, want := o.value("said()"), "frame timeout touchstart touchend"; got != want {
		t.Errorf("touches: %q, want %q", got, want)
	}
}

func TestDroppedAddresses(t *testing.T) {
	for list, want := range map[string]string{
		"https://example.com":                        "https://example.com/",
		"# a comment\r\nhttps://a.test/b\r\nnothing": "https://a.test/b",
		"file:///C:/secret.txt":                      "about:blank#blocked",
	} {
		if got := addresses(list); got != want {
			t.Errorf("%q: %q, want %q", list, got, want)
		}
	}
}

// value is what an expression gives, a string.
func (o *own) value(expression string) string {
	o.t.Helper()
	s, _, err := o.b.page.Runtime.EvalText(expression, "test")
	if err != nil {
		o.t.Fatal(err)
	}
	return strings.Trim(s, `"`)
}
