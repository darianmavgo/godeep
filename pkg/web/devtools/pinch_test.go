package devtools

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The pinch that the browser makes itself enlarges a device's page by the factor that it is
// asked for: Chromium's gesture goes further by what its fingers go before they pinch.
func TestSynthesizedPinch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!DOCTYPE html><meta name=viewport content="width=device-width"><title>x</title><body style="margin:0;height:3000px">`))
	}))
	defer srv.Close()
	c := newOwn(t, srv.URL+"/")
	c.do("Emulation.setDeviceMetricsOverride", `{"width":390,"height":844,"deviceScaleFactor":1,"mobile":true}`)
	is := func(factor, want string) {
		t.Helper()
		c.do("Input.synthesizePinchGesture", `{"x":200,"y":400,"scaleFactor":`+factor+`}`)
		c.calm(1500 * time.Millisecond)
		if got := strings.Join(c.do("Runtime.evaluate", `{"expression":"visualViewport.scale.toFixed(2)"}`), ""); !strings.Contains(got, `"value":"`+want+`"`) {
			t.Errorf("by %s the scale is not %s but %s", factor, want, got)
		}
	}
	is("2", "2.00")
	is("1.5", "3.00")
	is("0.5", "1.50")
	is("0.1", "1.00")
	c.do("Emulation.setPageScaleFactor", `{"pageScaleFactor":4}`)
	is("9", "5.00")
}
