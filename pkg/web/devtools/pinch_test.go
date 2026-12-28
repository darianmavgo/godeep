package devtools

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The pinch that the browser makes itself enlarges a device's page by the factor that it is
// asked for, and scripts hear of a wheel with Ctrl: the numbers are Chromium 162's.
func TestSynthesizedPinch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!DOCTYPE html><meta name=viewport content="width=device-width"><title>x</title><body style="margin:0;height:3000px"><script>var l = [], stop = 0; addEventListener("wheel", (e) => { l.push([e.deltaY, e.ctrlKey, Math.round(e.clientX), Math.round(e.clientY), e.cancelable]); if (stop) e.preventDefault(); }, {passive: false});
// the sum hangs a little on how many there are
function said() { const w = l.splice(0); return w.length > 1 && [w[0].slice(1), w[1].slice(1), Math.round(w.reduce((a, x) => a + x[0], 0) / 5) * 5].join(); }</script>`))
	}))
	defer srv.Close()
	c := newOwn(t, srv.URL+"/")
	c.do("Emulation.setDeviceMetricsOverride", `{"width":390,"height":844,"deviceScaleFactor":1,"mobile":true}`)
	says := func(what, want string) {
		t.Helper()
		if got := strings.Join(c.do("Runtime.evaluate", `{"expression":"`+what+`"}`), ""); !strings.Contains(got, `"value":"`+want+`"`) {
			t.Errorf("%s is not %s but %s", what, want, got)
		}
	}
	is := func(factor, want string) {
		t.Helper()
		c.do("Input.synthesizePinchGesture", `{"x":70,"y":150,"scaleFactor":`+factor+`}`)
		c.calm(2500 * time.Millisecond) // those by 0.1 and 9 take more than 2 s
		if got := strings.Join(c.do("Runtime.evaluate", `{"expression":"visualViewport.scale.toFixed(2)"}`), ""); !strings.Contains(got, `"value":"`+want+`"`) {
			t.Errorf("by %s the scale is not %s but %s", factor, want, got)
		}
	}
	is("2", "2.00")
	says("said()", "true,70,150,true,true,70,150,false,-50")
	c.do("Runtime.evaluate", `{"expression":"stop = 1"}`)
	is("2", "2.00")
	c.do("Runtime.evaluate", `{"expression":"stop = 0"}`)
	is("1.5", "3.00")
	is("0.5", "1.50")
	is("0.1", "1.00")
	c.do("Emulation.setPageScaleFactor", `{"pageScaleFactor":4}`)
	is("9", "5.00")
	// with touch only scripts hear of it
	c.calm(2 * time.Second)
	c.do("Emulation.setPageScaleFactor", `{"pageScaleFactor":1}`)
	c.do("Runtime.evaluate", `{"expression":"var n = {}; for (const t of ['touchstart', 'touchmove', 'touchend']) addEventListener(t, () => n[t] = 1)"}`)
	c.do("Input.synthesizePinchGesture", `{"x":70,"y":150,"scaleFactor":2,"gestureSourceType":"touch"}`)
	c.calm(1500 * time.Millisecond)
	says("Object.keys(n).join() + visualViewport.scale", "touchstart,touchmove,touchend1")
}

// Without an emulated device a client enlarges the page too, and the wheel goes on in CSS
// pixels: the cases are those of Chromium's dispatch-mouse-wheel-scaled.
func TestScaleWithoutDevice(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!DOCTYPE html><title>x</title><style>html{overflow:hidden}body{margin:0}</style>
			<div id=s style="width:200px;height:200px;overflow:scroll"><div id=c style="width:2000px;height:2000px"></div></div>
			<script>var l = [], stop = 0; addEventListener("wheel", (e) => { l.push([e.target.id, e.deltaX, e.deltaY]); if (stop) e.preventDefault(); }, {passive: false});
			function said() { return l.splice(0).join() + " " + Math.round(s.scrollLeft) + " " + Math.round(s.scrollTop); }</script>`))
	}))
	defer srv.Close()
	c := newOwn(t, srv.URL+"/")
	says := func(what, want string) {
		t.Helper()
		if got := strings.Join(c.do("Runtime.evaluate", `{"expression":"String(`+what+`)"}`), ""); !strings.Contains(got, `"value":"`+want+`"`) {
			t.Errorf("%s is not %s but %s", what, want, got)
		}
	}
	wheel := func(x, y string) {
		t.Helper()
		c.do("Input.dispatchMouseEvent", `{"type":"mouseWheel","x":15,"y":15,"deltaX":`+x+`,"deltaY":`+y+`}`)
		c.calm(time.Second)
	}
	says("innerWidth + ' ' + visualViewport.width", "800 800")
	for _, scale := range []string{"1", "1.2", "1.5", "1.7"} {
		c.do("Runtime.evaluate", `{"expression":"stop = 0; s.scrollTo(0, 0)"}`)
		c.do("Emulation.setPageScaleFactor", `{"pageScaleFactor":`+scale+`}`)
		says("visualViewport.scale.toFixed(4) * 1", scale)
		wheel("55", "70")
		says("said()", "c,55,70 55 70")
		wheel("-6", "-10")
		says("said()", "c,-6,-10 49 60")
		c.do("Runtime.evaluate", `{"expression":"stop = 1"}`)
		wheel("0.1", "-0.2")
		says("said()", "c,0.1,-0.2 49 60")
	}
	says("innerWidth + ' ' + Math.round(visualViewport.width)", "800 471")
	// another medium leaves it, and so does the end of that
	c.do("Emulation.setEmulatedMedia", `{"media":"print"}`)
	says("visualViewport.scale.toFixed(1) + matchMedia('print').matches", "1.7true")
	c.do("Emulation.setEmulatedMedia", `{"media":""}`)
	says("visualViewport.scale.toFixed(1) + matchMedia('print').matches", "1.7false")
	c.do("Emulation.setPageScaleFactor", `{"pageScaleFactor":9}`)
	says("visualViewport.scale", "4")
	c.do("Emulation.resetPageScaleFactor", ``)
	says("visualViewport.scale + ' ' + visualViewport.width", "1 800")
}
