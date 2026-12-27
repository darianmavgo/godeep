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
		c.calm(1500 * time.Millisecond)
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
