package devtools

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func (c *client) must(method, params string) {
	c.t.Helper()
	if got := c.ask(method, params); got != "{}" {
		c.t.Errorf("%s: %s", method, got)
	}
}

func (c *client) evals(js, want string) {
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
	c := newClient(t, b)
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
	c := newClient(t, b)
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
	c := newClient(t, b)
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
	c.must("Emulation.setUserAgentOverride", `{"userAgent":""}`)
	if now := c.eval("navigator.userAgent"); now != own {
		t.Errorf("the name is %q afterwards, not %q", now, own)
	}
}

// TestEmulationErrors has what Chromium says of what can't be.
func TestEmulationErrors(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": "<p>One<script></script>"})+"/")
	c := newClient(t, b)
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
