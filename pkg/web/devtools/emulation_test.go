package devtools

import (
	"cmp"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func (c *talker) must(method, params string) {
	c.t.Helper()
	if got := c.ask(method, params); got != "{}" {
		c.t.Errorf("%s: %s", method, got)
	}
}

func (c *talker) evals(js, want string) {
	c.t.Helper()
	if got := c.eval("String(" + js + ")"); got != want {
		c.t.Errorf("%s is %q, not %q", js, got, want)
	}
}

const phone = `{"width":390,"height":844,"deviceScaleFactor":3,"mobile":true,"screenWidth":390,"screenHeight":844,"positionX":0,"positionY":0,
	"scale":0.5,"screenOrientation":{"type":"portraitPrimary","angle":0}}`

const size = `[innerWidth, innerHeight, document.documentElement.clientWidth, devicePixelRatio]`

func TestEmulatedSizes(t *testing.T) {
	at := site(t, map[string]string{
		"/":     `<!DOCTYPE html><meta name="viewport" content="width=device-width, initial-scale=1"><body style="margin:0"><script></script><p id=p>One`,
		"/none": `<!DOCTYPE html><body style="margin:0"><script></script><p>Two`,
		"/wide": `<!DOCTYPE html><meta name="viewport" content="width=device-width"><body style="margin:0"><script></script><div style="width:780px;height:10px">`,
	})
	b := newTab(t, at+"/")
	c := newTalker(t, b)
	c.evals(size, "800,600,800,1")
	if _, _, ok := b.page.ViewSize(); ok || b.page.ShownScale(2) != 2 {
		t.Error("the page is on a device already")
	}
	c.evals(`(globalThis.heard = [], addEventListener("resize", () => heard.push(innerWidth)), matchMedia("(max-width: 500px)").onchange = (e) => heard.push(e.matches), 1)`, "1")
	c.must("Emulation.setDeviceMetricsOverride", phone)
	for range 4 {
		b.tick()
	}
	c.evals(size, "390,844,390,3")
	c.evals("heard", "390,true")
	c.evals("[screen.width, screen.height, screen.availHeight, screen.orientation.type, screenX, outerWidth]", "390,844,844,portrait-primary,0,390")
	c.evals(`matchMedia("(resolution: 3dppx) and (orientation: portrait) and (device-width: 390px)").matches`, "true")
	if w, h, ok := b.page.ViewSize(); !ok || w != 390 || h != 844 || b.page.ShownScale(2) != 1 {
		t.Errorf("the window is to show %v by %v (%v) at %v", w, h, ok, b.page.ShownScale(2))
	}

	b.Navigate(at + "/none")
	b.tick()
	c.evals(size, "980,2121,980,3")
	c.evals("visualViewport.scale.toFixed(3)", "0.398")
	b.Navigate(at + "/wide")
	b.tick()
	b.page.LayoutBox(390, nil)
	c.evals(size, "780,1688,390,3")

	c.must("Emulation.clearDeviceMetricsOverride", "{}")
	c.evals(size, "800,600,800,1")
	c.must("Emulation.setDeviceMetricsOverride", `{"width":500,"height":0,"deviceScaleFactor":0,"mobile":false}`)
	c.evals(size, "500,600,500,1")
	c.s.Close()
	b.tick()
	c.evals(size, "800,600,800,1")
	if _, _, ok := b.page.ViewSize(); ok {
		t.Error("the page is on a device still")
	}
}

func TestEmulatedMedia(t *testing.T) {
	at := site(t, map[string]string{"/": `<style>p { color: red } @media print { p { color: blue } } @media (prefers-color-scheme: dark) { p { background: lime } }</style><p>One<script></script>`})
	b := newTab(t, at+"/")
	c := newTalker(t, b)
	const looks = `(({color, backgroundColor}) => color + backgroundColor)(getComputedStyle(document.querySelector("p")))`
	c.evals(looks, "rgb(255, 0, 0)rgba(0, 0, 0, 0)")
	c.must("Emulation.setEmulatedMedia", `{"media":"print","features":[{"name":"prefers-color-scheme","value":"dark"},{"name":"prefers-contrast","value":"nonsense"},{"name":"color-gamut","value":"p3"}]}`)
	c.evals(looks, "rgb(0, 0, 255)rgb(0, 255, 0)")
	c.evals(`["(prefers-contrast)", "(color-gamut: srgb)", "(color-gamut: rec2020)", "screen"].map((q) => matchMedia(q).matches)`, "false,true,false,false")
	c.must("Emulation.setEmulatedMedia", `{"media":"","features":[]}`)
	c.evals(looks, "rgb(255, 0, 0)rgba(0, 0, 0, 0)")
	c.must("Emulation.setTouchEmulationEnabled", `{"enabled":true,"maxTouchPoints":5}`)
	c.evals(`[matchMedia("(pointer: coarse) and (hover: none)").matches, navigator.maxTouchPoints, "ontouchstart" in window]`, "true,5,false")
	b.Reload(false)
	b.tick()
	c.evals(`[navigator.maxTouchPoints, "ontouchstart" in window, "ontouchend" in document.body]`, "5,true,true")
	c.must("Emulation.setTouchEmulationEnabled", `{"enabled":false}`)
	c.evals(`[matchMedia("(pointer: coarse)").matches, navigator.maxTouchPoints]`, "false,0")
}

func TestEmulatedIdentity(t *testing.T) {
	var sent []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent = append(sent, strings.Join([]string{r.URL.Path, r.UserAgent(), r.Header.Get("Accept-Language"), r.Header.Get("Sec-Ch-Ua-Mobile"), r.Header.Get("Sec-Ch-Ua-Platform")}, "|"))
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<p>One<script></script>")
	}))
	defer s.Close()
	b := newTab(t, s.URL+"/")
	c := newTalker(t, b)
	own := c.eval("navigator.userAgent")
	c.must("Emulation.setUserAgentOverride", `{"userAgent":"Phone/1","acceptLanguage":"fr-FR,fr,de","platform":"Linux armv81",
		"userAgentMetadata":{"brands":[{"brand":"Ph\"one","version":"1"}],"platform":"Android","platformVersion":"15","architecture":"","model":"P1","mobile":true}}`)
	c.must("Emulation.setHardwareConcurrencyOverride", `{"hardwareConcurrency":3}`)
	c.evals(`[navigator.userAgent, navigator.appVersion, navigator.platform, navigator.languages, navigator.language, navigator.hardwareConcurrency]`, "Phone/1,Phone/1,Linux armv81,fr-FR,fr,de,fr-FR,3")
	c.evals(`JSON.stringify(navigator.userAgentData)`, `{"brands":[{"brand":"Ph\"one","version":"1"}],"mobile":true,"platform":"Android"}`)
	sent = nil
	c.eval(`fetch("/asked"), 1`)
	for len(sent) == 0 && t.Context().Err() == nil {
		b.tick()
	}
	if want := `/asked|Phone/1|fr-FR,fr;q=0.9,de;q=0.8|?1|"Android"`; sent[0] != want {
		t.Errorf("sent %q, not %q", sent[0], want)
	}
	sent = nil
	b.Reload(false)
	b.tick()
	if want := `/|Phone/1|fr-FR,fr;q=0.9,de;q=0.8|?1|"Android"`; sent[0] != want {
		t.Errorf("the document was asked for with %q, not %q", sent[0], want)
	}
	c.must("Emulation.setUserAgentOverride", `{"userAgent":"Phone/2"}`)
	c.evals(`JSON.stringify(navigator.userAgentData)`, `{"brands":[],"mobile":false,"platform":""}`)
	c.must("Network.setUserAgentOverride", `{"userAgent":"Phone/3"}`)
	c.evals("navigator.userAgent", "Phone/3")
	c.must("Network.setUserAgentOverride", `{"userAgent":""}`)
	if now := c.eval("navigator.userAgent"); now != own {
		t.Errorf("the name is %q afterwards, not %q", now, own)
	}
}

// TestEmulationErrors has what Chromium says of what can't be.
func TestEmulationErrors(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": "<p>One<script></script>"})+"/")
	c := newTalker(t, b)
	m := func(more string) string {
		return `{"width":1,"height":1,"deviceScaleFactor":1,"mobile":false` + more + `}`
	}
	for _, a := range [][3]string{
		{"setDeviceMetricsOverride", `{"width":-1,"height":1,"deviceScaleFactor":1,"mobile":false}`, "Width and height values must be positive, not greater than 10000000"},
		{"setDeviceMetricsOverride", `{"width":1,"height":1,"deviceScaleFactor":1000,"mobile":false}`, "deviceScaleFactor must be zero or between 0.01 and 100"},
		{"setDeviceMetricsOverride", m(`,"screenWidth":-1`), "Screen width and height values must be positive, not greater than 10000000"},
		{"setDeviceMetricsOverride", m(`,"positionX":2`), "View position should be on the screen"},
		{"setDeviceMetricsOverride", m(`,"scale":0`), "scale must be positive, not greater than 10"},
		{"setDeviceMetricsOverride", m(`,"screenOrientation":{"type":"up","angle":0}`), "Invalid screen orientation type value"},
		{"setDeviceMetricsOverride", m(`,"screenOrientation":{"type":"portraitPrimary","angle":360}`), "Screen orientation angle must be non-negative, less than 360"},
		{"setDeviceMetricsOverride", m(`,"scrollbarType":"x"`), "Invalid scrollbarType: x"},
		{"setDeviceMetricsOverride", `{}`, "Invalid parameters"},
		{"setTouchEmulationEnabled", `{"enabled":true,"maxTouchPoints":0}`, "Touch points must be greater than 0"},
		{"setHardwareConcurrencyOverride", `{"hardwareConcurrency":0}`, "HardwareConcurrency must be a positive number"},
		{"setUserAgentOverride", `{"userAgent":"a\nb"}`, "Invalid characters found in userAgent"},
		{"setUserAgentOverride", `{"userAgent":"","userAgentMetadata":{}}`, "Empty userAgent invalid with userAgentMetadata provided"},
		{"setCPUThrottlingRate", `{"rate":1}`, ""},
		{"setTimezoneOverride", `{"timezoneId":"Mars/One"}`, "Invalid timezone id"},
		{"setLocaleOverride", `{"locale":"???"}`, "Invalid locale name"},
		{"setGeolocationOverride", `{"latitude":91,"longitude":0,"accuracy":1}`, "Invalid geolocation"},
	} {
		want := "error: " + a[2]
		if a[2] == "" {
			want = "{}"
		}
		if got := c.ask("Emulation."+a[0], a[1]); got != want {
			t.Errorf("%s %s: %q, not %q", a[0], a[1], got, want)
		}
	}
	c.evals(size, "800,600,800,1")
}

// TestTouch has what Chromium 162 tells a page of a tap, a drag and a scroll.
func TestTouch(t *testing.T) {
	at := site(t, map[string]string{"/": `<!DOCTYPE html><meta name="viewport" content="width=device-width, initial-scale=1"><body style="margin:0;height:3000px">
<button id=b style="position:absolute;left:0;top:0;width:100px;height:60px">b</button><div id=n style="position:absolute;left:0;top:100px;width:100px;height:100px;touch-action:none"></div><div id=v style="position:absolute;left:0;top:300px;width:100px;height:100px"></div>
<script>var log = [];
for (const n of ["pointerover","pointerenter","pointerdown","pointermove","pointerup","pointercancel","pointerout","pointerleave","touchstart","touchmove","touchend","touchcancel","mouseover","mousemove","mousedown","mouseup","mouseout","click","contextmenu","gotpointercapture","lostpointercapture"])
	document.addEventListener(n, (e) => { if (e.target.id) log.push(n + (e.pointerType ? "/" + e.pointerType + e.button + e.buttons + "p" + e.pressure + "w" + e.width : "") + (e.touches ? "/" + e.touches.length + e.targetTouches.length + e.changedTouches.length + "," + e.changedTouches[0].clientY + (e.cancelable ? "C" : "") : "")); }, {capture: true, passive: false});
const said = () => log.splice(0).join(" ");</script>`})
	b := newTab(t, at+"/")
	c := newTalker(t, b)
	c.must("Emulation.setDeviceMetricsOverride", `{"width":390,"height":844,"deviceScaleFactor":1,"mobile":true}`)
	c.must("Emulation.setTouchEmulationEnabled", `{"enabled":true}`)
	c.must("Emulation.setEmitTouchEventsForMouse", `{"enabled":true,"configuration":"mobile"}`)
	b.Reload(false)
	b.tick()
	mouse := func(kind string, y int) {
		c.must("Input.dispatchMouseEvent", `{"type":"mouse`+kind+`","x":50,"y":`+strconv.Itoa(y)+`,"button":"left","clickCount":1}`)
	}
	const (
		starts = "pointerover/touch01p1w23 pointerenter/touch01p1w23 pointerdown/touch01p1w23 touchstart/111,"
		leaves = " lostpointercapture/touch00p0w1 pointerout/touch00p0w1 pointerleave/touch00p0w1"
		moves  = " pointermove/touch-11p1w23"
	)
	mouse("Moved", 30)
	c.evals("said()", "")
	mouse("Pressed", 30)
	mouse("Released", 30)
	c.evals("said()", starts+"30C gotpointercapture/touch00p0w1 pointerup/touch00p0w1"+leaves+" touchend/001,30C mouseover mousemove mousedown mouseup click/touch00p0w1")
	drag := func(from int, to ...int) {
		mouse("Pressed", from)
		for _, y := range to {
			mouse("Moved", y)
		}
		time.Sleep(50 * time.Millisecond) // else the finger flings the page
		mouse("Released", to[len(to)-1])
	}
	drag(130, 144, 160)
	c.evals("said()", starts+"130C gotpointercapture/touch-11p1w23"+moves+" touchmove/111,144C"+moves+" touchmove/111,160 pointerup/touch00p0w1"+leaves+" touchend/001,160")
	c.evals("scrollY", "0")
	drag(380, 375, 340, 320)
	c.evals("said()", starts+"380C gotpointercapture/touch-11p1w23"+moves+moves+" touchmove/111,340C pointercancel/touch00p0w1"+leaves+" touchmove/111,320 touchend/001,320")
	c.evals("scrollY", "52")
	c.evals(`(scrollTo(0, 0), addEventListener("touchmove", (e) => e.preventDefault(), {passive: false}), said(), scrollY)`, "0")
	drag(380, 340, 320)
	c.evals("scrollY", "0")

	// What a script takes away under the finger does no harm.
	c.evals(`(addEventListener("touchstart", (e) => e.target.remove()), 1)`, "1")
	drag(380, 340)
	mouse("Pressed", 30)
	b.page.CancelPress()
	mouse("Released", 30)
	c.must("Emulation.setEmitTouchEventsForMouse", `{"enabled":false}`)
	c.eval("said()")
	mouse("Moved", 130)
	c.evals("said().split(' ').pop()", "mousemove")
}

func TestEmulatedPlace(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": "<p>One<script></script>"})+"/")
	c := newTalker(t, b)
	const now = `[new Date(0).getHours(), new Date(0).getTimezoneOffset(), Intl.DateTimeFormat().resolvedOptions().timeZone, new Date(0).toString()]`
	own, ownNumber := c.eval("String("+now+")"), c.eval("(1234.5).toLocaleString()")
	c.must("Emulation.setTimezoneOverride", `{"timezoneId":"Asia/Tokyo"}`)
	c.evals(now, "9,-540,Asia/Tokyo,Thu Jan 01 1970 09:00:00 GMT+0900 (Japan Standard Time)")
	c.must("Emulation.setLocaleOverride", `{"locale":"de_DE"}`)
	c.evals("(1234.5).toLocaleString()", "1.234,5")
	c.must("Emulation.setGeolocationOverride", `{"latitude":52.5,"longitude":13.4,"accuracy":150}`)
	c.evals(`(globalThis.at = [], navigator.geolocation.watchPosition((p) => at.push(p.coords.latitude, p.coords.longitude, p.coords.accuracy, p.coords.speed), (e) => at.push(e.code)), 1)`, "1")
	b.tick()
	b.tick()
	c.evals("at", "52.5,13.4,150,")
	c.must("Emulation.setGeolocationOverride", `{}`)
	b.tick()
	c.evals("at.at(-1)", "2")
	b.Reload(false)
	b.tick()
	c.evals(now, "9,-540,Asia/Tokyo,Thu Jan 01 1970 09:00:00 GMT+0900 (Japan Standard Time)")
	c.must("Emulation.setTimezoneOverride", `{"timezoneId":""}`)
	c.must("Emulation.setLocaleOverride", `{}`)
	c.must("Emulation.clearGeolocationOverride", `{}`)
	c.evals(now, own)
	c.evals("(1234.5).toLocaleString()", ownNumber)
}

// TestSlowScripts has a script find that it is slower, also while the page loads.
func TestSlowScripts(t *testing.T) {
	const work = `(() => { const f = (n) => { let x = 0; for (let i = 0; i < n; i++) x = (x * 31 + i) % 1000003; return x; };
		self.n ??= +location.search.slice(1) || (() => { let n = 1e4; for (;;) { const t = performance.now(); f(n); if (performance.now() - t > 40) return n; n *= 2; } })();
		const t = performance.now(); f(n); return performance.now() - t; })()`
	b := newTab(t, site(t, map[string]string{"/": "<script>var loading = " + work + "</script>"})+"/")
	c := newTalker(t, b)
	ms := func(js string) float64 {
		t.Helper()
		_, got, _ := strings.Cut(c.asked(js), `"value":`)
		f, err := strconv.ParseFloat(strings.FieldsFunc(got+"}", func(r rune) bool { return r == ',' || r == '}' })[0], 64)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	plain := min(ms(work), ms(work), ms(work))
	c.must("Emulation.setCPUThrottlingRate", `{"rate":6}`)
	if d := min(ms(work), ms(work)); d < 4*plain || d > 12*plain {
		t.Errorf("a script of %.0f ms takes %.0f ms when it's six times slower", plain, d)
	}
	b.Navigate(b.page.URL + "?" + strconv.Itoa(int(ms("n"))))
	b.tick()
	if d := ms("loading"); d < 4*plain {
		t.Errorf("while the page loads it takes %.0f ms, not six times %.0f", d, plain)
	}
	c.must("Emulation.setCPUThrottlingRate", `{"rate":1}`)
	if d := min(ms(work), ms(work)); d > 3*plain {
		t.Errorf("a script of %.0f ms takes %.0f ms afterwards", plain, d)
	}
}

// A device without a size has that of the window, also when that changes.
func TestDeviceInWindow(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<!DOCTYPE html><meta name=viewport content="width=device-width"><p>x</p><script>var n = 0; onresize = () => n++</script>`})+"/")
	c := newTalker(t, b)
	c.must("Emulation.setDeviceMetricsOverride", `{"width":0,"height":0,"deviceScaleFactor":2,"mobile":true}`)
	size := `innerWidth + " " + innerHeight + " " + document.documentElement.clientWidth`
	c.evals(size, "800 600 800")
	b.page.SetViewport(400, 738)
	c.evals(size, "400 738 400")
	c.evals("String(n > 0)", "true")
	b.page.SetViewport(500, 700)
	c.evals(size, "500 700 500")
	c.must("Emulation.clearDeviceMetricsOverride", "{}")
	c.evals(size, "500 700 500")
	c.must("Emulation.setDeviceMetricsOverride", `{"width":320,"height":480,"deviceScaleFactor":2,"mobile":true}`)
	b.page.SetViewport(320, 480)
	c.evals(size, "320 480 320")
}

func TestEmulatedSwitches(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<!DOCTYPE html><style>div{overflow:auto;width:100px;height:100px}</style><div id=d><p style="height:500px">x</p></div><script>document.cookie = "a=1"; var seen = []; document.onvisibilitychange = () => seen.push(document.visibilityState)</script>`})+"/")
	c := newTalker(t, b)
	c.evals("document.cookie + navigator.cookieEnabled", "a=1true")
	c.must("Emulation.setDocumentCookieDisabled", `{"disabled":true}`)
	c.evals("(document.cookie = 'b=2', document.cookie) + navigator.cookieEnabled", "false")
	c.must("Emulation.setDocumentCookieDisabled", `{"disabled":false}`)
	c.evals("navigator.webdriver", "false")
	c.must("Emulation.setAutomationOverride", `{"enabled":true}`)
	c.evals("navigator.webdriver", "true")
	c.must("Emulation.setAutomationOverride", `{"enabled":false}`)
	c.evals("navigator.webdriver", "false")
	c.evals("document.cookie + navigator.cookieEnabled", "a=1true")

	b.page.SetHidden(true)
	c.evals("document.hasFocus() + document.visibilityState + seen", "falsehiddenhidden")
	c.must("Emulation.setFocusEmulationEnabled", `{"enabled":true}`)
	c.evals("document.hasFocus() + document.visibilityState + seen", "truevisiblehidden,visible")
	b.page.SetHidden(false)
	b.page.SetHidden(true)
	c.evals("document.hasFocus() + document.visibilityState + seen", "truevisiblehidden,visible")
	c.must("Emulation.setFocusEmulationEnabled", `{"enabled":false}`)
	c.evals("document.hasFocus() + document.visibilityState", "falsehidden")
	b.page.SetHidden(false)

	d := b.page.Doc.ByID("d")
	b.page.LayoutBox(800, nil)
	if _, ok := b.page.ScrollBarOf(d); !ok {
		t.Error("no scroll bar")
	}
	c.must("Emulation.setScrollbarsHidden", `{"hidden":true}`)
	b.page.LayoutBox(800, nil)
	if _, ok := b.page.ScrollBarOf(d); ok {
		t.Error("a hidden scroll bar")
	}
	c.must("Emulation.setScrollbarsHidden", `{"hidden":false}`)

	c.must("Emulation.setEmulatedVisionDeficiency", `{"type":"tritanopia"}`)
	c.must("Emulation.setEmulatedVisionDeficiency", `{"type":"none"}`)
	for _, a := range [][3]string{
		{"setEmulatedVisionDeficiency", `{"type":"x"}`, "Unknown vision deficiency type"},
		{"setFocusEmulationEnabled", `{"enabled":1}`, "Invalid parameters"},
		{"setFocusEmulationEnabled", `{}`, "Invalid parameters"},
	} {
		if got := c.ask("Emulation."+a[0], a[1]); got != "error: "+a[2] {
			t.Errorf("%s %s: %s", a[0], a[1], got)
		}
	}
}

// A device without a size of its own takes all of the room, which has more of the page the
// smaller the device is shown. What a client does at a point of the window is there too.
// Measured with Chromium 162.
func TestEmulatedScale(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<meta name=viewport content="width=device-width"><body style="margin:0;height:3000px"><script>var got = []; for (const n of ["mousedown", "touchstart"]) addEventListener(n, (e) => got.push(n + [(e.touches?.[0] ?? e).clientX, (e.touches?.[0] ?? e).clientY]))</script>`})+"/")
	c := newTalker(t, b)
	const size = `[innerWidth, innerHeight, devicePixelRatio]`
	device := func(scale string) {
		c.must("Emulation.setDeviceMetricsOverride", `{"width":0,"height":0,"deviceScaleFactor":1,"mobile":true,"scale":`+scale+`}`)
	}
	device("1")
	c.evals(size, "800,600,1")
	device("0.5")
	c.evals(size, "1600,1200,1")
	c.must("Input.dispatchMouseEvent", `{"type":"mousePressed","x":60,"y":100,"button":"left","clickCount":1}`)
	c.must("Input.dispatchMouseEvent", `{"type":"mouseReleased","x":60,"y":100,"button":"left","clickCount":1}`)
	c.must("Input.dispatchTouchEvent", `{"type":"touchStart","touchPoints":[{"x":50,"y":70}]}`)
	c.must("Input.dispatchTouchEvent", `{"type":"touchCancel","touchPoints":[]}`)
	c.evals("got.join(' ')", "mousedown120,200 touchstart100,140")
	device("1")
	c.evals(size, "800,600,1")
}

// A script that asks for the width gets that of the <meta name="viewport"> that is there
// by then, though nothing has been laid out since.
func TestEmulatedMetaNow(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": "<!doctype html><title>t</title><p>text<script></script>"}))
	c := newTalker(t, b)
	c.must("Emulation.setDeviceMetricsOverride", `{"width":0,"height":0,"deviceScaleFactor":0,"mobile":true}`)
	const widths = `[document.documentElement.clientWidth, document.documentElement.offsetWidth, innerWidth].join()`
	c.evals(widths, "980,980,980")
	c.asked(`var m = document.createElement("meta"); m.name = "viewport"; m.content = "width=320"; document.head.append(m)`)
	c.evals(widths, "320,320,320")
	c.asked(`m.content = "width=500"`)
	c.evals(widths, "500,500,500")
	c.asked(`m.remove()`)
	c.evals(widths, "980,980,980")
}

// TestOverridesInEffect: one session of a tab gives it a timezone and a language at a time,
// as Chromium's timezone_controller.cc and locale_controller.cc have it.
func TestOverridesInEffect(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": "<p>One<script>1</script>"})+"/")
	one, two := newTalker(t, b), newTalker(t, b)
	const zone, zoneError = "Intl.DateTimeFormat().resolvedOptions().timeZone", "Timezone override is already in effect"
	const localeError = "Another locale override is already in effect"
	for i, s := range []struct {
		c                    *talker
		method, value, error string
		script, want         string
	}{
		{one, "Timezone", "Asia/Tokyo", "", zone, "Asia/Tokyo"},
		{two, "Timezone", "Europe/Berlin", zoneError, zone, "Asia/Tokyo"},
		{two, "Timezone", "Nowhere", zoneError, zone, "Asia/Tokyo"},
		{two, "Timezone", "Asia/Tokyo", "", zone, "Asia/Tokyo"},
		{two, "Timezone", "", "", zone, "Asia/Tokyo"},
		{one, "Timezone", "Nowhere", "", zone, "Asia/Tokyo"},
		{one, "Timezone", "Europe/Paris", "", zone, "Europe/Paris"},
		{one, "Timezone", "", "", "String(1)", "1"},
		{two, "Timezone", "Nowhere", "Invalid timezone id", "String(1)", "1"},
		{two, "Timezone", "Europe/Berlin", "", zone, "Europe/Berlin"},
		{two, "Timezone", "", "", "String(1)", "1"},
		{one, "Locale", "de_DE", "", "(1.5).toLocaleString()", "1,5"},
		{two, "Locale", "en_US", localeError, "(1.5).toLocaleString()", "1,5"},
		{two, "Locale", "", localeError, "(1.5).toLocaleString()", "1,5"},
		{one, "Locale", "???", "Invalid locale name", "(1.5).toLocaleString()", "1,5"},
	} {
		name := "locale"
		if s.method == "Timezone" {
			name = "timezoneId"
		}
		if got := s.c.ask("Emulation.set"+s.method+"Override", fmt.Sprintf(`{%q:%q}`, name, s.value)); got != cmp.Or(strings.TrimSuffix("error: "+s.error, "error: "), "{}") {
			t.Errorf("%d: %s", i, got)
		}
		if got := one.eval(s.script); got != s.want {
			t.Errorf("%d: %s is %s, not %s", i, s.script, got, s.want)
		}
	}
	one.s.Close()
	if got := two.ask("Emulation.setLocaleOverride", `{"locale":"fr"}`); got != "{}" {
		t.Error("after the other session has gone:", got)
	}
}
