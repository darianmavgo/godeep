package devtools

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// once is s with each run of moves that are told in two ways told once.
func once(s string) string {
	const move = "pointermove v touch\ntouchmove v 1/1\n"
	for strings.Contains(s, move+move) {
		s = strings.ReplaceAll(s, move+move, move)
	}
	return s
}

// TestGestures has gestures that the browser makes itself, as Chromium 162 tells a page
// of them. How many moves there are is a matter of time: each kind is told once in a row.
func TestGestures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!DOCTYPE html><title>x</title><body style="margin:0;height:3000px"><button id=b style="position:absolute;left:0;top:0;width:100px;height:60px">b</button><div id=v style="position:absolute;left:0;top:100px;width:100px;height:900px"></div>
<script>var log = [];
for (const n of ["pointerdown","pointermove","pointerup","pointercancel","touchstart","touchmove","touchend","touchcancel","mousemove","mousedown","mouseup","click","dblclick","contextmenu","wheel"])
	document.addEventListener(n, (e) => { const s = n + " " + (e.target.id || e.target.nodeName) + " " + (e.pointerType || "") + (e.touches ? e.touches.length + "/" + e.changedTouches.length : "") + (/click|down|start/.test(n) ? " d" + e.detail + " " + Math.round(e.clientX ?? e.changedTouches[0].clientX) + "," + Math.round(e.clientY ?? e.changedTouches[0].clientY) : ""); if (log.at(-1) !== s) log.push(s); }, {capture: true, passive: true});
const said = () => log.splice(0).join("\n") + "\nscroll " + Math.round(scrollX) + "," + Math.round(scrollY) + " scale " + (visualViewport.scale > 1.01) + (scrollTo(0, 0), "");</script>`))
	}))
	defer srv.Close()
	steps := [][2]string{
		{"synthesizeTapGesture", `{"x":10,"y":10}`}, {"synthesizeTapGesture", `{"x":10,"y":10,"tapCount":2,"duration":20}`},
		{"synthesizeTapGesture", `{"x":10,"y":10,"gestureSourceType":"mouse"}`}, {"synthesizeTapGesture", `{"x":10,"y":10,"duration":0,"gestureSourceType":"touch"}`},
		{"synthesizeTapGesture", `{"x":10,"y":10,"tapCount":0}`},
		{"synthesizeScrollGesture", `{"x":50,"y":400,"yDistance":-200,"gestureSourceType":"touch"}`}, {"synthesizeScrollGesture", `{"x":50,"y":400,"yDistance":-200,"gestureSourceType":"mouse"}`},
		{"synthesizeScrollGesture", `{"x":50,"y":400,"yDistance":-200}`}, {"synthesizeScrollGesture", `{"x":50,"y":400,"yDistance":-100,"yOverscroll":-40,"gestureSourceType":"touch"}`},
		{"synthesizeScrollGesture", `{"x":50,"y":400,"yDistance":-50,"repeatCount":2,"repeatDelayMs":10,"speed":2000,"gestureSourceType":"mouse"}`}, {"synthesizeScrollGesture", `{"x":50,"y":400}`},
		{"synthesizePinchGesture", `{"x":50,"y":300,"scaleFactor":1}`},
		{"emulateTouchFromMouseEvent", `{"type":"mousePressed","x":10,"y":10,"button":"left","clickCount":1}`}, {"emulateTouchFromMouseEvent", `{"type":"mouseReleased","x":10,"y":10,"button":"left","clickCount":1}`},
		{"emulateTouchFromMouseEvent", `{"type":"mouseMoved","x":50,"y":200,"button":"none"}`}, {"emulateTouchFromMouseEvent", `{"type":"mouseWheel","x":50,"y":200,"button":"none","deltaX":0,"deltaY":-50}`},
		{"synthesizeTapGesture", `{"x":10}`}, {"synthesizeTapGesture", `{"x":10,"y":10,"duration":-1}`}, {"synthesizeTapGesture", `{"x":10,"y":10,"tapCount":-1}`}, {"synthesizeTapGesture", `{"x":-10,"y":10}`},
		{"synthesizeTapGesture", `{"x":10,"y":10,"gestureSourceType":"pen"}`}, {"synthesizeScrollGesture", `{"x":99999,"y":10}`}, {"synthesizeScrollGesture", `{"x":10,"y":10,"speed":0}`},
		{"synthesizeScrollGesture", `{"x":10,"y":10,"repeatCount":-1}`}, {"synthesizeScrollGesture", `{"x":10,"y":10,"repeatDelayMs":-1}`}, {"synthesizeScrollGesture", `{"x":10,"y":10,"yDistance":1e300}`}, {"synthesizeScrollGesture", `{"x":10,"y":10,"gestureSourceType":"pen"}`},
		{"synthesizePinchGesture", `{"x":10,"y":10,"scaleFactor":0}`}, {"synthesizePinchGesture", `{"x":10,"y":10,"scaleFactor":2,"relativeSpeed":0}`}, {"synthesizePinchGesture", `{"x":-1,"y":10,"scaleFactor":2}`},
		{"emulateTouchFromMouseEvent", `{"type":"mouse","x":10,"y":10,"button":"left"}`}, {"emulateTouchFromMouseEvent", `{"type":"mousePressed","x":10,"y":10,"button":"x"}`}, {"emulateTouchFromMouseEvent", `{"type":"mouseWheel","x":10,"y":10,"button":"none"}`},
	}
	steps = append(steps, [][2]string{
		{"dispatchMouseEvent", `{"type":"mousePressed","x":10,"y":10,"button":"left","buttons":1,"clickCount":1}`}, {"dispatchMouseEvent", `{"type":"mouseReleased","x":50,"y":300,"button":"left","clickCount":1}`},
		{"dispatchMouseEvent", `{"type":"mouseMoved","x":50,"y":310}`},
		{"Emulation.setTouchEmulationEnabled", `{"enabled":true}`},
		{"synthesizeTapGesture", `{"x":10,"y":10,"gestureSourceType":"touch"}`}, {"synthesizeTapGesture", `{"x":10,"y":10,"duration":900}`},
		{"synthesizeScrollGesture", `{"x":50,"y":400,"yDistance":-200,"preventFling":false,"gestureSourceType":"touch"}`}, {"synthesizeScrollGesture", `{"x":50,"y":400,"yDistance":-200}`},
		{"Emulation.setDeviceMetricsOverride", `{"width":400,"height":700,"deviceScaleFactor":2,"mobile":true}`},
		{"synthesizeTapGesture", `{"x":10,"y":10}`}, {"synthesizeScrollGesture", `{"x":50,"y":400,"yDistance":-200,"gestureSourceType":"touch"}`},
		{"Runtime.evaluate", `{"expression":"addEventListener('touchstart', (e) => e.preventDefault(), {passive: false}); 0"}`},
		{"synthesizeTapGesture", `{"x":10,"y":10}`}, {"synthesizeScrollGesture", `{"x":50,"y":400,"yDistance":-200,"gestureSourceType":"touch"}`},
	}...)
	say := func(c asker) string {
		var b strings.Builder
		for _, s := range steps {
			b.WriteString("=== " + s[0] + " " + s[1] + "\n")
			if !strings.Contains(s[0], ".") {
				s[0] = "Input." + s[0]
			}
			l := c.do(s[0], s[1])
			if o, ok := c.(*own); ok {
				o.calm(1500 * time.Millisecond)
				l = append(l, o.take()...)
			}
			if len(l) == 0 {
				t.Errorf("%s %s has no answer", s[0], s[1])
			}
			for _, m := range l {
				if _, why, ok := strings.Cut(m, `"message":"`); ok {
					b.WriteString("error: " + why[:strings.Index(why, `"`)] + "\n")
				}
			}
			time.Sleep(400 * time.Millisecond) // a scroll goes on by itself
			c.run("0")
			for _, m := range c.do("Runtime.evaluate", `{"expression":"said()"}`) {
				if _, v, ok := strings.Cut(m, `"value":"`); ok {
					b.WriteString(strings.ReplaceAll(v[:strings.Index(v, `"`)], `\n`, "\n") + "\n")
				}
			}
		}
		return b.String()
	}
	file := filepath.Join("testdata", "gestures.txt")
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
	if len(got) != len(want) {
		t.Errorf("%d steps, not %d", len(got), len(want))
	}
	for i := range min(len(got), len(want)) {
		if got[i] = once(got[i]); got[i] != once(want[i]) {
			t.Errorf("step %d\n--- got\n%s--- want\n%s", i, got[i], want[i])
		}
	}
}
