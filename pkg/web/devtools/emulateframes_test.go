package devtools

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestDeviceOffWithFrames switches an emulated telephone off while a script lays out the
// page and its frames as soon as the window has another size.
func TestDeviceOffWithFrames(t *testing.T) {
	at := site(t, map[string]string{
		"/":   `<!doctype html><title>x</title><iframe style="width:50%;height:50vh" src=/in></iframe><script>window.seen = []; onresize = () => seen.push(document.querySelector("iframe").offsetWidth)</script>`,
		"/in": `<!doctype html><p>in</p>`,
	})
	o := newOwn(t, at+"/")
	for range 2 {
		o.do("Emulation.setDeviceMetricsOverride", `{"width":400,"height":700,"deviceScaleFactor":2,"mobile":true}`)
		o.settle(50 * time.Millisecond)
		o.do("Emulation.clearDeviceMetricsOverride", `{}`)
		o.settle(50 * time.Millisecond)
	}
	got := strings.Join(o.do("Runtime.evaluate", `{"expression":"seen.length > 1 && innerWidth > 700 && frames[0].screen.width == screen.width && frames[0].innerWidth > 350"}`), "")
	if !strings.Contains(got, `"value":true`) {
		t.Error(got)
	}
}

// TestDeviceOffWhileLoading has the frame's page still on its way when the telephone is
// switched off, or on: once it is there it is where the page around it is.
func TestDeviceOffWhileLoading(t *testing.T) {
	at := site(t, map[string]string{
		"/":        `<!doctype html><title>x</title><iframe style="width:50%;height:50vh"></iframe>`,
		"/in":      `<!doctype html><script src=/slow.js></script><p>came</p>`,
		"/slow.js": ``,
	})
	const on = `{"width":400,"height":700,"deviceScaleFactor":2,"mobile":true}`
	for _, off := range []bool{true, false} {
		o := newOwn(t, at+"/")
		if off {
			o.do("Emulation.setDeviceMetricsOverride", on)
		}
		o.begin(`document.querySelector("iframe").src = "/in"`)
		if off {
			o.do("Emulation.clearDeviceMetricsOverride", `{}`)
		} else {
			o.do("Emulation.setDeviceMetricsOverride", on)
		}
		o.calm(1500 * time.Millisecond)
		got := strings.Join(o.do("Runtime.evaluate", `{"expression":"[frames[0].document.body?.innerText, frames[0].screen.width == 400].join()"}`), "")
		if !strings.Contains(got, `"value":"came,`+strconv.FormatBool(!off)+`"`) {
			t.Errorf("off %v: %s", off, got)
		}
	}
}
