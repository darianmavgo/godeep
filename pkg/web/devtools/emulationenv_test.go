package devtools

import (
	"strings"
	"testing"
)

// What the edges of a device, large text, a slow processor and missing kinds of pictures
// are to a page. The values are those that Chromium 162 gave for the same page.
func TestEmulatedSurroundings(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<!DOCTYPE html><meta name="text-scale" content="scale"><style>
#a{padding-top:env(safe-area-inset-top,3px);width:calc(100px*env(preferred-text-scale));height:env(safe-area-max-inset-bottom,7px);margin-left:env(nothing,9px)}#c{font-size:large}
</style><div id=a>x</div><div id=b style="padding-left:env(safe-area-inset-left)">x</div><div id=c>y</div><code id=d>z</code><p style="font-size:20px" id=e>v</p><script>
function say(){const s=i=>getComputedStyle(document.getElementById(i)),a=s("a");return [a.paddingTop,a.width,a.height,a.marginLeft,s("b").paddingLeft,...["a","b","c","d","e"].map(i=>s(i).fontSize)].join(" ").replaceAll("px","")+" "+navigator.cpuPerformance}
function pic(){return new Promise(r=>{const i=new Image;i.onload=()=>r("shown");i.onerror=()=>r("error");i.src="data:image/webp;base64,UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA"})}
</script>`})+"/")
	c := newTalker(t, b)
	const plain = "0 100 0 9 0 16 16 18 13 20 "
	for _, a := range [][3]string{
		{"", "", plain + "4"},
		{"setEmulatedOSTextScale", `{"scale":1.45}`, "0 150 0 9 0 24 24 28.8 20 20 4"},
		{"setEmulatedOSTextScale", `{"scale":3}`, "0 300 0 9 0 48 48 57.6 39 20 4"},
		{"setSafeAreaInsetsOverride", `{"insets":{"top":11,"left":4,"bottomMax":21}}`, "11 300 21 9 4 48 48 57.6 39 20 4"},
		{"no", "", "11 100 21 9 4 16 16 18 13 20 4"},
		{"scale", "", "11 300 21 9 4 48 48 57.6 39 20 4"},
		{"setEmulatedOSTextScale", `{}`, "11 100 21 9 4 16 16 18 13 20 4"},
		{"setSafeAreaInsetsOverride", `{"insets":{}}`, plain + "4"},
		{"setCPUPerformanceOverride", `{"performanceTier":"low"}`, plain + "1"},
		{"setCPUPerformanceOverride", `{"performanceTier":"unknown"}`, plain + "0"},
		{"setCPUPerformanceOverride", `{}`, plain + "4"},
	} {
		if strings.HasPrefix(a[0], "set") {
			c.must("Emulation."+a[0], a[1])
		} else if a[0] != "" {
			c.evals(`document.querySelector("meta").content = "`+a[0]+`"`, a[0])
		}
		if got := c.eval("say()"); got != a[2] {
			t.Errorf("%s %s:\n%s, Chromium:\n%s", a[0], a[1], got, a[2])
		}
	}
	for _, a := range [][3]string{
		{"setCPUPerformanceOverride", `{"performanceTier":"x"}`, "Invalid performanceTier enum value"},
		{"setDisabledImageTypes", `{"imageTypes":["png"]}`, "Invalid image type"},
		{"setDisabledImageTypes", `{}`, "Invalid parameters"},
		{"setSafeAreaInsetsOverride", `{}`, "Invalid parameters"},
	} {
		if got := c.ask("Emulation."+a[0], a[1]); got != "error: "+a[2] {
			t.Errorf("%s %s: %s", a[0], a[1], got)
		}
	}
	c.evals(`matchMedia("(prefers-reduced-data)").matches + matchMedia("(prefers-reduced-data)").media`, "false(prefers-reduced-data)")

	const picture = `document.body.innerHTML = '<picture><source type="image/webp" srcset="/a.webp"><source type="image/avif" srcset="/b.avif"><img src=/c.png></picture>', document.body.offsetWidth, document.querySelector("img").currentSrc.slice(-6)`
	c.must("Emulation.setDisabledImageTypes", `{"imageTypes":["webp"]}`)
	if got := c.wait(b, "pic()"); got != "error" {
		t.Errorf("a picture: %s, not %s", got, "error")
	}
	if got := c.wait(b, "new Promise(r => { "+picture+"; setTimeout(() => r(document.querySelector('img').currentSrc.slice(-6)), 50) })"); got != "b.avif" {
		t.Errorf("a picture: %s, not %s", got, "b.avif")
	}
	c.must("Emulation.setDisabledImageTypes", `{"imageTypes":[]}`)
	if got := c.wait(b, "pic()"); got != "shown" {
		t.Errorf("a picture: %s, not %s", got, "shown")
	}
}

func TestMediaQueryResultChanged(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<!DOCTYPE html><style>@media print{p{color:red}}</style><p id=p>x<script>1</script>`})+"/")
	c := newTalker(t, b)
	c.must("DOM.enable", "{}")
	c.must("CSS.enable", "{}")
	b.page.LayoutBox(800, nil)
	seen := 0
	told := func() (n int) {
		c.eval("getComputedStyle(p).color")
		all := c.said()
		for _, s := range all[seen:] {
			if strings.Contains(s, "CSS.mediaQueryResultChanged") {
				n++
			}
		}
		seen = len(all)
		return n
	}
	told()
	c.eval(`p.className = "a"`)
	if n := told(); n != 0 {
		t.Errorf("%d times for a class", n)
	}
	c.must("Emulation.setEmulatedMedia", `{"media":"print"}`)
	if n := told(); n != 1 {
		t.Errorf("%d times for another medium", n)
	}
	c.must("Emulation.setDeviceMetricsOverride", `{"width":300,"height":200,"deviceScaleFactor":0,"mobile":false}`)
	if n := told(); n != 1 {
		t.Errorf("%d times for another size", n)
	}
	if n := told(); n != 0 {
		t.Errorf("%d times for nothing", n)
	}
}
