package devtools

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// What fingers do to a page, as Chromium 162 has it (testdata/touch.txt, written with
// DEVTOOLS_CHROMIUM).
func TestFingers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><title>x</title><body style="margin:0;height:3000px">
<button id=b style="position:absolute;left:0;top:0;width:100px;height:40px">b</button>
<button id=c style="position:absolute;left:0;top:50px;width:100px;height:40px">c</button>
<div id=still style="position:absolute;left:0;top:100px;width:100px;height:100px;touch-action:none">still</div>
<div id=kept style="position:absolute;left:200px;top:0;width:100px;height:100px">kept</div>
<input id=i style="position:absolute;left:200px;top:120px;width:100px;height:30px;box-sizing:border-box">
<script>var log = [];
const of = (l) => [...l].map((p) => p.identifier + "@" + p.target.id + ":" + p.clientX + "," + p.clientY + "/" + p.pageY + "r" + p.radiusX + "," + p.radiusY + "a" + p.rotationAngle + "f" + p.force).join(" ");
for (const n of ["touchstart", "touchmove", "touchend", "touchcancel"]) document.addEventListener(n, (e) => log.push(n + " " + e.target.id + " [" + of(e.touches) + "] [" + of(e.targetTouches) + "] [" + of(e.changedTouches) + "] " + e.cancelable + e.bubbles + e.composed + e.isTrusted + (e.ctrlKey ? "C" : "") + e.detail), { passive: false });
let first = 0;
for (const n of ["pointerover", "pointerenter", "pointerdown", "pointermove", "pointerup", "pointercancel", "pointerout", "pointerleave", "gotpointercapture", "lostpointercapture", "mouseover", "mousemove", "mousedown", "mouseup", "click", "dblclick", "contextmenu"])
  document.addEventListener(n, (e) => { if (!e.target.id) return; if (n === "pointerover" && !first) first = e.pointerId; const p = "pointerId" in e; log.push(n + " " + e.target.id + " " + e.clientX + "," + e.clientY + " b" + e.button + "/" + e.buttons + " d" + e.detail + (p ? " " + e.pointerType + (e.isPrimary ? "P" : "") + " #" + (e.pointerId - first) + " " + e.width + "x" + e.height + " p" + e.pressure : "") + " " + e.cancelable + (e.ctrlKey ? "C" : "")); }, true);
for (const n of ["focus", "blur", "scroll"]) document.addEventListener(n, (e) => log.push(n + " " + (e.target.id ?? "")), true);
kept.addEventListener("touchstart", (e) => e.preventDefault(), { passive: false });
const said = () => log.splice(0).join("\n") + "\n:focus " + document.activeElement.id + " scroll " + (scrollY > 0);
</script>`))
	}))
	defer srv.Close()
	steps := [][2]string{
		{"touchStart", `[{"x":10,"y":10}]`}, {"touchEnd", `[]`},
		{"touchStart", `[{"x":10,"y":60,"radiusX":5,"radiusY":7,"rotationAngle":30,"force":0.5,"id":4}]`}, {"touchMove", `[{"x":12,"y":61,"id":4}]`}, {"touchEnd", `[]`},
		{"touchStart", `[{"x":210,"y":10}]`}, {"touchMove", `[{"x":211,"y":40}]`}, {"touchEnd", `[]`},
		{"touchStart", `[{"x":10,"y":110}]`}, {"touchMove", `[{"x":10,"y":150}]`}, {"touchMove", `[{"x":10,"y":150}]`}, {"touchMove", `[{"x":10,"y":170}]`}, {"touchEnd", `[]`},
		{"touchStart", `[{"x":10,"y":110,"id":1}]`}, {"touchStart", `[{"x":10,"y":110,"id":1},{"x":10,"y":60,"id":2}]`}, {"touchMove", `[{"x":20,"y":120,"id":1},{"x":20,"y":61,"id":2}]`}, {"touchEnd", `[{"x":20,"y":61,"id":2}]`}, {"touchCancel", `[]`},
		{"touchStart", `[{"x":210,"y":130}]`}, {"touchEnd", `[]`},
		{"touchStart", `[{"x":400,"y":130}]`}, {"touchEnd", `[]`},
		{"touchEnd", `[]`}, {"touchMove", `[{"x":1,"y":1}]`}, {"touchStart", `[]`}, {"touchEnd", `[{"x":1,"y":1}]`}, {"touchCancel", `[{"x":1,"y":1}]`}, {"touch", `[]`},
		{"touchStart", `[{"x":1}]`}, {"touchStart", `[{"x":10,"y":10,"force":2}]`}, {"touchStart", `[{"x":10,"y":10,"id":1},{"x":10,"y":20}]`}, {"touchStart", `[{"x":10,"y":10,"id":1},{"x":10,"y":20,"id":1}]`},
		{"touchStart", `[{"x":10,"y":10}],"modifiers":2`}, {"touchCancel", `[]`},
		{"touchStart", `[{"x":10,"y":10}],"modifiers":2`}, {"touchMove", `[{"x":10,"y":30}],"modifiers":2`}, {"touchEnd", `[],"modifiers":2`},
	}
	say := func(c asker) string {
		var b strings.Builder
		at := time.Now()
		for _, s := range steps {
			at = at.Add(50 * time.Millisecond) // a busy computer makes no long press of a tap
			stamp := strconv.FormatFloat(float64(at.UnixMicro())/1e6, 'f', 6, 64)
			b.WriteString("=== " + s[0] + " " + s[1] + "\n")
			for _, m := range c.do("Input.dispatchTouchEvent", `{"type":"`+s[0]+`","timestamp":`+stamp+`,"touchPoints":`+s[1]+`}`) {
				if _, why, ok := strings.Cut(m, `"message":"`); ok {
					b.WriteString("error: " + why[:strings.Index(why, `"`)] + "\n")
				}
			}
			c.run("0")
			for _, m := range c.do("Runtime.evaluate", `{"expression":"said()"}`) {
				if _, v, ok := strings.Cut(m, `"value":"`); ok {
					b.WriteString(strings.ReplaceAll(v[:strings.Index(v, `"`)], `\n`, "\n") + "\n")
				}
			}
		}
		return b.String()
	}
	file := filepath.Join("testdata", "touch.txt")
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		c := newChromium(t, chromium, srv.URL+"/")
		time.Sleep(time.Second)
		if err := os.WriteFile(file, []byte(say(c)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "=== ")
	got := strings.Split(say(newOwn(t, srv.URL+"/")), "=== ")
	for i := range min(len(got), len(want)) {
		if got[i] != want[i] {
			t.Errorf("step %d\n--- got\n%s--- want\n%s", i, got[i], want[i])
		}
	}
}
