package js

import (
	"fmt"
	"strings"
	"testing"

	"godeep/pkg/web/dom"
)

const (
	uaChrome = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.6778.86 Safari/537.36"
	uaEdge   = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.2903.70"
	uaSafari = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15"
	uaFox    = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:133.0) Gecko/20100101 Firefox/133.0"
)

// fidelityRuntime starts a runtime with the full prelude over a small
// document. ua is what __host("userAgent") answers; scripts records every
// __host("script", id, inOrder) call.
func fidelityRuntime(t *testing.T, ua string, scripts *[]string) *Runtime {
	t.Helper()
	rt, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	doc, err := dom.ParseString(`<!doctype html><html><head><script id="parsed">1</script></head><body><input id="in"></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	BindDOM(rt, doc, nil)
	if err := rt.Register("__host", func(a []any) (any, error) {
		if len(a) == 0 {
			return nil, nil
		}
		switch a[0] {
		case "userAgent":
			return ua, nil
		case "script":
			if scripts != nil && len(a) > 2 {
				*scripts = append(*scripts, fmt.Sprintf("%v", a[2]))
			}
		}
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := rt.RunPrelude(); err != nil {
		t.Fatal(err)
	}
	return rt
}

func evalString(t *testing.T, rt *Runtime, src string) string {
	t.Helper()
	v, err := rt.EvalAny(src)
	if err != nil {
		t.Fatalf("%s: %v", src, err)
	}
	return fmt.Sprint(v)
}

func TestScriptForceAsyncAndInOrderFlag(t *testing.T) {
	var calls []string
	rt := fidelityRuntime(t, uaChrome, &calls)
	got := evalString(t, rt, `(() => {
		const out = [];
		const s = document.createElement("script");
		out.push(s.async);                      // force async: true
		s.async = false;
		out.push(s.async, s.hasAttribute("async"));
		s.async = true;
		out.push(s.async, s.hasAttribute("async"));
		out.push(document.getElementById("parsed").async); // parser-inserted: false
		return out.join(",");
	})()`)
	if got != "true,false,false,true,true,false" {
		t.Fatalf("async states = %s", got)
	}

	// The host learns, per inserted script, whether it joins the in-order list.
	calls = nil
	evalString(t, rt, `(() => {
		const mk = (src, async, type) => {
			const s = document.createElement("script");
			if (src) s.src = src;
			if (async !== undefined) s.async = async;
			if (type) s.type = type;
			document.head.appendChild(s);
		};
		mk("/a.js", false);            // in order
		mk("/b.js");                   // force async
		mk("/c.js", true);             // async
		mk("", false);                 // inline: runs at once, never queued
		mk("/m.js", false, "module");  // modules are never on the list
		const p = document.createElement("script");
		p.setAttribute("src", "/d.js"); // no .async set: force async
		document.head.appendChild(p);
		return 1;
	})()`)
	if want := "true,false,false,false,false,false"; strings.Join(calls, ",") != want {
		t.Fatalf("inOrder flags = %v, want %s", calls, want)
	}
}

func TestReserveInOrderRunsInReservationOrder(t *testing.T) {
	rt, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	var ran []string
	a, b, c := rt.ReserveInOrder(), rt.ReserveInOrder(), rt.ReserveInOrder()
	if rt.InOrderPending() != 3 {
		t.Fatalf("pending = %d", rt.InOrderPending())
	}
	c(func() { ran = append(ran, "c") })
	b(func() { ran = append(ran, "b") })
	if len(ran) != 0 {
		t.Fatalf("ran before the head was ready: %v", ran)
	}
	a(func() { ran = append(ran, "a") })
	if got := strings.Join(ran, ""); got != "abc" {
		t.Fatalf("order = %q, want abc", got)
	}
	a(func() { ran = append(ran, "again") }) // completing twice does nothing
	if got := strings.Join(ran, ""); got != "abc" || rt.InOrderPending() != 0 {
		t.Fatalf("after double completion: %q pending %d", got, rt.InOrderPending())
	}

	// A failed load completes its entry with nothing to run; later entries
	// still go, and an entry reserved while another runs waits its turn.
	ran = nil
	d, e := rt.ReserveInOrder(), rt.ReserveInOrder()
	var f func(func())
	e(func() { ran = append(ran, "e") })
	d(func() {
		ran = append(ran, "d")
		f = rt.ReserveInOrder()
	})
	if got := strings.Join(ran, ""); got != "de" || rt.InOrderPending() != 1 {
		t.Fatalf("got %q pending %d", got, rt.InOrderPending())
	}
	f(nil)
	if rt.InOrderPending() != 0 {
		t.Fatalf("pending = %d", rt.InOrderPending())
	}
}

func TestNavigatorAgreesWithUserAgent(t *testing.T) {
	cases := []struct {
		ua, want string
	}{
		{uaChrome, `Google Inc.|true|[{"brand":"Google Chrome","version":"131"},{"brand":"Chromium","version":"131"},{"brand":"Not_A Brand","version":"24"}]|macOS|object|[object NavigatorUAData]`},
		{uaEdge, `Google Inc.|true|[{"brand":"Microsoft Edge","version":"131"},{"brand":"Chromium","version":"131"},{"brand":"Not_A Brand","version":"24"}]|Windows|object|[object NavigatorUAData]`},
		{uaSafari, `Apple Computer, Inc.|false|undefined|undefined|undefined|`},
		{uaFox, `|false|undefined|undefined|undefined|`},
	}
	for _, tc := range cases {
		rt := fidelityRuntime(t, tc.ua, nil)
		got := evalString(t, rt, `(() => {
			const d = navigator.userAgentData;
			return [navigator.vendor, "userAgentData" in navigator, d ? JSON.stringify(d.brands) : "undefined",
				d ? d.platform : "undefined", typeof window.chrome, d ? Object.prototype.toString.call(d) : ""].join("|");
		})()`)
		if got != tc.want {
			t.Errorf("UA %s:\n got  %s\n want %s", tc.ua, got, tc.want)
		}
		if strings.Contains(got, "ChromiumGo") {
			t.Errorf("engine brand leaked: %s", got)
		}
	}

	rt := fidelityRuntime(t, uaChrome, nil)
	evalString(t, rt, `globalThis.__hev = null; navigator.userAgentData.getHighEntropyValues(["fullVersionList", "uaFullVersion", "platformVersion", "bogus"]).then((v) => { globalThis.__hev = v; }); 1`)
	got := evalString(t, rt, `JSON.stringify(globalThis.__hev)`)
	for _, want := range []string{`"uaFullVersion":"131.0.6778.86"`, `{"brand":"Google Chrome","version":"131.0.6778.86"}`, `"platformVersion":"15.0.0"`, `"mobile":false`, `"platform":"macOS"`} {
		if !strings.Contains(got, want) {
			t.Errorf("getHighEntropyValues = %s, missing %s", got, want)
		}
	}
	if strings.Contains(got, "bogus") {
		t.Errorf("unknown hint answered: %s", got)
	}
	if got := evalString(t, rt, `JSON.stringify(navigator.userAgentData)`); got != `{"brands":[{"brand":"Google Chrome","version":"131"},{"brand":"Chromium","version":"131"},{"brand":"Not_A Brand","version":"24"}],"mobile":false,"platform":"macOS"}` {
		t.Errorf("toJSON = %s", got)
	}
	if got := evalString(t, rt, `[typeof chrome.app, chrome.app.isInstalled, typeof chrome.loadTimes().requestTime, typeof chrome.csi().pageT].join(",")`); got != "object,false,number,number" {
		t.Errorf("window.chrome = %s", got)
	}
}

func TestBuiltinsStringifyAsNativeCode(t *testing.T) {
	rt := fidelityRuntime(t, uaChrome, nil)
	cases := map[string]string{
		`String(document.createElement)`:                                            "function createElement() { [native code] }",
		`Function.prototype.toString.call(document.querySelector)`:                  "function querySelector() { [native code] }",
		`Function.prototype.toString.call(Function.prototype.toString)`:             "function toString() { [native code] }",
		`String(Object.getOwnPropertyDescriptor(Node.prototype, "firstChild").get)`: "function get firstChild() { [native code] }",
		`String(HTMLElement)`:                        "function HTMLElement() { [native code] }",
		`String(fetch)`:                              "function fetch() { [native code] }",
		`String(console.log)`:                        "function log() { [native code] }",
		`String(navigator.permissions.query)`:        "function query() { [native code] }",
		`String(Array.prototype.push)`:               "function push() { [native code] }",
		`String(function mine(a) { return a + 1; })`: "function mine(a) { return a + 1; }",
		`(() => { Element.prototype.added = function added() { return 7; }; return String(Element.prototype.added); })()`:             "function added() { return 7; }",
		`(() => { const f = (x) => x * 2; window.pageFn = f; return String(window.pageFn); })()`:                                      "(x) => x * 2",
		`(() => { try { Function.prototype.toString.call({}); return "no throw"; } catch (e) { return e instanceof TypeError; } })()`: "true",
	}
	for src, want := range cases {
		if got := evalString(t, rt, src); got != want {
			t.Errorf("%s = %q, want %q", src, got, want)
		}
	}
}

func TestInterfaceBrands(t *testing.T) {
	rt := fidelityRuntime(t, uaChrome, nil)
	got := evalString(t, rt, `[
		Object.prototype.toString.call(window),
		Object.prototype.toString.call(navigator),
		navigator instanceof Navigator,
		Object.prototype.toString.call(document.createElement("div")),
		Object.prototype.toString.call(new Event("x")),
		Object.prototype.toString.call(new URL("https://example.com/")),
		Object.prototype.toString.call([]),
		Object.prototype.toString.call(new Map()),
		Object.prototype.toString.call({}),
		Symbol.toStringTag in {},
		typeof __engineGlobals,
	].join("|")`)
	want := "[object Window]|[object Navigator]|true|[object HTMLDivElement]|[object Event]|[object URL]|[object Array]|[object Map]|[object Object]|false|undefined"
	if got != want {
		t.Fatalf("brands:\n got  %s\n want %s", got, want)
	}
	if got := evalString(t, rt, `(() => { try { new Navigator(); return "constructed"; } catch (e) { return e.constructor.name; } })()`); got != "TypeError" {
		t.Fatalf("new Navigator() = %s", got)
	}
}

func TestNotificationLikeDesktopChrome(t *testing.T) {
	rt := fidelityRuntime(t, uaChrome, nil)
	evalString(t, rt, `globalThis.__perm = []; Notification.requestPermission((p) => __perm.push("cb:" + p)).then((p) => __perm.push("p:" + p));
		globalThis.__nerr = 0; const n = new Notification("hi", { body: "b" }); n.onerror = () => __nerr++; 1`)
	got := evalString(t, rt, `[Notification.permission, __perm.sort().join("+"), __nerr, typeof Notification.maxActions].join(",")`)
	if got != "default,cb:default+p:default,1,number" {
		t.Fatalf("Notification = %s", got)
	}
	if got := evalString(t, rt, `(() => { try { new Notification(); return "ok"; } catch (e) { return e.constructor.name; } })()`); got != "TypeError" {
		t.Fatalf("new Notification() = %s", got)
	}
}

func TestIntlTimeZoneAgreesWithDate(t *testing.T) {
	rt := fidelityRuntime(t, uaChrome, nil)
	cases := map[string]string{
		`__tzName(0, 0)`:       "UTC",
		`__tzName(300, 240)`:   "America/New_York",
		`__tzName(480, 420)`:   "America/Los_Angeles",
		`__tzName(-60, -120)`:  "Europe/Berlin",
		`__tzName(-330, -330)`: "Asia/Kolkata",
		`__tzName(-660, -600)`: "Australia/Sydney",
		`__tzName(300, 300)`:   "America/Bogota",
		`__tzName(-720, -720)`: "Etc/GMT-12",
		`__tzName(660, 660)`:   "Etc/GMT+11",
		`__tzName(17, 17)`:     "UTC",
	}
	for src, want := range cases {
		if got := evalString(t, rt, src); got != want {
			t.Errorf("%s = %q, want %q", src, got, want)
		}
	}
	got := evalString(t, rt, `(() => { const y = new Date().getFullYear();
		return Intl.DateTimeFormat().resolvedOptions().timeZone === __tzName(new Date(y, 0, 1).getTimezoneOffset(), new Date(y, 6, 1).getTimezoneOffset()); })()`)
	if got != "true" {
		t.Fatalf("Intl default time zone disagrees with Date's offsets")
	}
	if got := evalString(t, rt, `new Intl.DateTimeFormat("en-US", { timeZone: "Asia/Tokyo" }).resolvedOptions().timeZone`); got != "Asia/Tokyo" {
		t.Fatalf("explicit timeZone = %s", got)
	}
}

func TestKeyboardEventLegacyKeyFields(t *testing.T) {
	rt := fidelityRuntime(t, uaChrome, nil)
	cases := map[string]string{
		`(() => { const e = new KeyboardEvent("keydown", { key: "Enter" }); return [e.keyCode, e.which, e.code].join(","); })()`:  "13,13,Enter",
		`(() => { const e = new KeyboardEvent("keyup", { key: "a" }); return [e.keyCode, e.which, e.code].join(","); })()`:        "65,65,KeyA",
		`(() => { const e = new KeyboardEvent("keydown", { key: "7" }); return [e.keyCode, e.code].join(","); })()`:               "55,Digit7",
		`(() => { const e = new KeyboardEvent("keydown", { key: "Backspace" }); return [e.keyCode, e.code].join(","); })()`:       "8,Backspace",
		`(() => { const e = new KeyboardEvent("keydown", { key: "ArrowDown" }); return e.keyCode; })()`:                           "40",
		`(() => { const e = new KeyboardEvent("keydown", { key: "." }); return [e.keyCode, e.code].join(","); })()`:               "190,Period",
		`(() => { const e = new KeyboardEvent("keydown", { key: "F5" }); return e.keyCode; })()`:                                  "116",
		`(() => { const e = new KeyboardEvent("keypress", { key: "a" }); return [e.charCode, e.keyCode, e.which].join(","); })()`: "97,97,97",
		`(() => { const e = new KeyboardEvent("keypress", { key: "Enter" }); return e.charCode; })()`:                             "13",
		// What the page gives wins.
		`(() => { const e = new KeyboardEvent("keydown", { key: "Enter", keyCode: 0 }); return [e.keyCode, e.which].join(","); })()`: "0,0",
		`(() => { const e = new KeyboardEvent("keydown", { key: "a", code: "KeyQ" }); return [e.keyCode, e.code].join(","); })()`:    "65,KeyQ",
		`(() => { const e = new KeyboardEvent("keydown"); return [e.keyCode, e.which, e.code === ""].join(","); })()`:                "0,0,true",
		`(() => { const e = new KeyboardEvent("keydown", { key: "Unidentified" }); return e.keyCode; })()`:                           "0",
	}
	for src, want := range cases {
		if got := evalString(t, rt, src); got != want {
			t.Errorf("%s = %q, want %q", src, got, want)
		}
	}
	// A Closure-style keydown handler sees Enter as keyCode 13 when the
	// event bubbles from a focused input (accounts.google.com's identifier).
	got := evalString(t, rt, `(() => { let seen = -1;
		document.body.addEventListener("keydown", (e) => { seen = e.keyCode; });
		document.getElementById("in").dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
		return seen; })()`)
	if got != "13" {
		t.Fatalf("bubbled keyCode = %s", got)
	}
}

func TestStandardsParityFixes(t *testing.T) {
	// Chrome 136 on macOS: GREASE brand, order, and architecture must match fetch.ClientHintsFor.
	uaChrome136Mac := "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/136.0.0.0 Safari/537.36"
	rt := fidelityRuntime(t, uaChrome136Mac, nil)
	gotBrands := evalString(t, rt, `JSON.stringify(navigator.userAgentData.brands)`)
	wantBrands := `[{"brand":"Chromium","version":"136"},{"brand":"Google Chrome","version":"136"},{"brand":"Not.A/Brand","version":"99"}]`
	if gotBrands != wantBrands {
		t.Errorf("Chrome 136 brands:\n got  %s\n want %s", gotBrands, wantBrands)
	}
	evalString(t, rt, `globalThis.__hev136 = null; navigator.userAgentData.getHighEntropyValues(["architecture","bitness","platformVersion","fullVersionList"]).then((v) => { globalThis.__hev136 = v; }); 1`)
	gotHEV := evalString(t, rt, `JSON.stringify(globalThis.__hev136)`)
	for _, want := range []string{`"architecture":"arm"`, `"bitness":"64"`, `"platformVersion":"15.0.0"`, `{"brand":"Not.A/Brand","version":"99.0.0.0"}`} {
		if !strings.Contains(gotHEV, want) {
			t.Errorf("Chrome 136 highEntropy = %s, missing %s", gotHEV, want)
		}
	}

	// NavigatorPlugins, PushManager, PerformanceNavigationTiming, iframe.contentWindow, no enumerable __* globals.
	got := evalString(t, rt, `(() => {
		const f = document.createElement("iframe");
		const cw = f.contentWindow;
		return JSON.stringify({
			pluginsTag: Object.prototype.toString.call(navigator.plugins),
			pluginsLen: navigator.plugins.length,
			pluginIsInstance: navigator.plugins instanceof PluginArray,
			mimeTypesTag: Object.prototype.toString.call(navigator.mimeTypes),
			mimeTypesLen: navigator.mimeTypes.length,
			pdfViewerEnabled: navigator.pdfViewerEnabled,
			javaEnabled: navigator.javaEnabled(),
			productSub: navigator.productSub,
			vendorSub: navigator.vendorSub,
			doNotTrack: navigator.doNotTrack,
			pushManager: typeof window.PushManager,
			pushEnc: PushManager.supportedContentEncodings.join(","),
			navTimingCount: performance.getEntriesByType("navigation").length,
			iframeHasString: typeof cw.String === "function",
			iframeHasEval: cw.eval.toString(),
			iframePostMsg: cw.postMessage.toString(),
			enumInternal: Object.keys(window).filter((k) => k.startsWith("__") && k !== "__hev136"),
		});
	})()`)
	for _, want := range []string{
		`"pluginsTag":"[object PluginArray]"`,
		`"pluginsLen":5`,
		`"pluginIsInstance":true`,
		`"mimeTypesTag":"[object MimeTypeArray]"`,
		`"mimeTypesLen":2`,
		`"pdfViewerEnabled":true`,
		`"javaEnabled":false`,
		`"productSub":"20030107"`,
		`"vendorSub":""`,
		`"doNotTrack":null`,
		`"pushManager":"function"`,
		`"pushEnc":"aes128gcm,aesgcm"`,
		`"navTimingCount":1`,
		`"iframeHasString":true`,
		`"iframeHasEval":"function eval() { [native code] }"`,
		`"iframePostMsg":"function postMessage() { [native code] }"`,
		`"enumInternal":[]`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("standards parity check missing %s in:\n%s", want, got)
		}
	}
}
