package devtools

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestLongPress has fingers that stay and that let go in the
// middle of a drag, as Chromium 162 tells a page of them (testdata/longpress.txt).
func TestLongPress(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!DOCTYPE html><title>x</title><body style="margin:0;height:9000px"><button id=b style="position:absolute;left:0;top:0;width:100px;height:60px">b</button>
<a id=a href="#x" style="position:absolute;left:0;top:100px">link</a><p id=p style="position:absolute;left:0;top:150px;margin:0">words here</p><div id=v style="position:absolute;left:0;top:300px;width:400px;height:300px"></div>
<div id=no style="position:absolute;left:0;top:200px;width:100px;height:50px">no</div><script>var log = [];
no.addEventListener("contextmenu", (e) => e.preventDefault());
for (const n of ["pointerdown","pointermove","pointerup","pointercancel","touchstart","touchmove","touchend","touchcancel","mousemove","mousedown","mouseup","click","contextmenu","selectstart","dragstart"])
	document.addEventListener(n, (e) => log.push(n + " " + (e.target.id || e.target.nodeName) + (e.pointerType ? " " + e.pointerType : "") + (n === "contextmenu" ? " " + [e.button, e.buttons, e.detail, e.clientX, e.clientY, e.constructor.name, e.cancelable] : "")), {capture: true, passive: true});
const said = () => log.splice(0).join("\n") + "\nselected " + getSelection() + "\nscroll " + scrollY + "\nscale " + visualViewport.scale.toFixed(2) + (getSelection().empty(), scrollTo(0, 0), "");</script>`))
	}))
	defer srv.Close()
	type step struct {
		wait   int // ms before it
		kind   string
		points string
	}
	drag := func(ms, by, n int) (l []step) {
		l = append(l, step{0, "touchStart", `[{"x":200,"y":550}]`})
		for i := range n {
			l = append(l, step{ms, "touchMove", fmt.Sprintf(`[{"x":200,"y":%d}]`, 550-by*(i+1))})
		}
		return append(l, step{ms, "touchEnd", `[]`})
	}
	at := func(x, y, stay int) []step {
		return []step{{0, "touchStart", fmt.Sprintf(`[{"x":%d,"y":%d}]`, x, y)}, {stay, "touchEnd", `[]`}}
	}
	cases := []struct {
		name  string
		steps []step
	}{
		{"button, long", at(10, 10, 1500)}, {"link, long", at(5, 108, 1500)}, {"words, long", at(10, 158, 1500)}, {"prevented, long", at(10, 210, 1500)}, {"nothing there, long", at(300, 100, 1500)},
		{"button, 300 ms", at(10, 10, 300)},
		{"long, then moved", []step{{0, "touchStart", `[{"x":10,"y":10}]`}, {1500, "touchMove", `[{"x":10,"y":60}]`}, {20, "touchEnd", `[]`}}},
		{"fling", drag(16, 20, 8)}, {"slow", drag(100, 20, 8)},
	}
	say := func(c asker) string {
		var b strings.Builder
		for _, k := range cases {
			b.WriteString("=== " + k.name + "\n")
			start := time.Now()
			at := start
			for _, s := range k.steps {
				at = at.Add(time.Duration(s.wait) * time.Millisecond)
				if o, ok := c.(*own); ok {
					for time.Now().Before(at) {
						o.b.tick()
						time.Sleep(time.Millisecond)
					}
				} else {
					time.Sleep(time.Until(at))
				}
				c.do("Input.dispatchTouchEvent", `{"type":"`+s.kind+`","timestamp":`+strconv.FormatFloat(float64(at.UnixMicro())/1e6, 'f', 6, 64)+`,"touchPoints":`+s.points+`}`)
			}
			if o, ok := c.(*own); ok {
				o.calm(2 * time.Second)
			} else {
				time.Sleep(2 * time.Second)
			}
			for _, m := range c.do("Runtime.evaluate", `{"expression":"said()"}`) {
				if _, v, ok := strings.Cut(m, `"value":"`); ok {
					b.WriteString(strings.ReplaceAll(v[:strings.Index(v, `"`)], `\n`, "\n") + "\n")
				}
			}
		}
		return b.String()
	}
	file := filepath.Join("testdata", "longpress.txt")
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
