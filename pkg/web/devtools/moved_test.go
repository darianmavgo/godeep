package devtools

import (
	"strings"
	"testing"
	"time"
)

// On an enlarged page the wheel and scrollIntoView move the part that the device shows, and
// then the page; what a client does lands there, and the screen counts enlarged pixels. The
// numbers are Chromium 162's, but for where its window is on the screen.
func TestEnlargedPageMoved(t *testing.T) {
	c := newOwn(t, site(t, map[string]string{"/": `<!doctype html><meta name=viewport content="width=device-width,initial-scale=1,maximum-scale=5"><title>x</title>
<style>body{margin:0;height:3000px;position:relative}div{position:absolute;width:100px;height:100px}</style><body><script>
for (let y = 0; y < 30; y++) for (let x = 0; x < 4; x++) { const d = document.createElement("div"); d.id = "c" + x + "r" + y; d.style.left = x * 100 + "px"; d.style.top = y * 100 + "px"; document.body.append(d) }
let log = [];
for (const t of ["touchstart", "click"]) addEventListener(t, (e) => { const p = e.changedTouches ? e.changedTouches[0] : e; log.push([t, e.target.id, p.clientX, p.clientY, p.pageX, p.pageY, p.screenX, p.screenY].join(" ")) }, {passive: true});
function out() { const v = visualViewport, s = [v.scale, v.offsetLeft, v.offsetTop, scrollX, scrollY, ...log.splice(0)].join(); return s }</script>`})+"/")
	says := func(what, want string) {
		t.Helper()
		c.calm(500 * time.Millisecond)
		if got := strings.Join(c.do("Runtime.evaluate", `{"expression":"out()"}`), ""); !strings.Contains(got, `"value":"`+want+`"`) {
			t.Errorf("%s: not %s but %s", what, want, got)
		}
	}
	c.do("Emulation.setDeviceMetricsOverride", `{"width":400,"height":600,"deviceScaleFactor":1,"mobile":true}`)
	c.do("Emulation.setTouchEmulationEnabled", `{"enabled":true}`)
	c.do("Emulation.setPageScaleFactor", `{"pageScaleFactor":2}`)
	says("enlarged", "2,0,0,0,0")
	c.do("Input.dispatchMouseEvent", `{"type":"mouseWheel","x":100,"y":100,"deltaX":60,"deltaY":80}`)
	says("the wheel", "2,60,80,0,0")
	c.do("Runtime.evaluate", `{"expression":"document.getElementById('c3r5').scrollIntoView()"}`)
	says("scrollIntoView", "2,200,300,0,200")
	c.do("Input.dispatchTouchEvent", `{"type":"touchStart","touchPoints":[{"x":20,"y":50}]}`)
	c.do("Input.dispatchTouchEvent", `{"type":"touchEnd","touchPoints":[]}`)
	says("a touch", "2,200,300,0,200,touchstart c2r5 220 350 220 550 40 100,click c2r5 220 350 220 550 40 100")
	c.do("Input.dispatchMouseEvent", `{"type":"mousePressed","x":50,"y":60,"button":"left","clickCount":1}`)
	c.do("Input.dispatchMouseEvent", `{"type":"mouseReleased","x":50,"y":60,"button":"left","clickCount":1}`)
	says("a click", "2,200,300,0,200,click c2r5 250 360 250 560 100 120")
}
