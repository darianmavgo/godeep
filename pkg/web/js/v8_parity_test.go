package js

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestV8ParityErrorStack(t *testing.T) {
	rt := fidelityRuntime(t, uaChrome, nil)
	got := evalString(t, rt, `(() => {
		const e1 = new Error("foo");
		const e2 = new Error();
		const e3 = new TypeError("bad");
		const eDom = new DOMException("nope", "SyntaxError");
		class CustomSub extends Error { constructor(m) { super(m); this.name = "CustomSub"; } }
		const eSub = new CustomSub("submsg");
		const ifr = document.createElement("iframe"); document.documentElement.append(ifr);
		const eIfr = new ifr.contentWindow.Error("ifr");
		function inner() { const o = { name: "CustomErr", message: "boom" }; Error.captureStackTrace(o, inner); return o.stack; }
		function outer() { return inner(); }
		const captured = outer();
		const e4 = new Error("mut");
		e4.stack = "custom-stack";
		const prevLim = Error.stackTraceLimit;
		Error.stackTraceLimit = 1;
		function d3() { return new Error("lim").stack; }
		function d2() { return d3(); }
		function d1() { return d2(); }
		const limited = d1();
		Error.stackTraceLimit = prevLim;
		return JSON.stringify({
			protoDesc: (() => {
				const d = Object.getOwnPropertyDescriptor(Error.prototype, "stack");
				return d ? { hasGet: !!d.get, hasSet: !!d.set, hasVal: "value" in d } : null;
			})(),
			ownDesc: (() => {
				const d = Object.getOwnPropertyDescriptor(e1, "stack");
				return d ? { hasGet: !!d.get, hasSet: !!d.set, hasVal: "value" in d } : null;
			})(),
			e1Stack: e1.stack,
			e2Stack: e2.stack,
			e3Stack: e3.stack,
			eDomStack: eDom.stack,
			eSubStack: eSub.stack,
			eIfrStack: eIfr.stack,
			captured,
			e4Stack: e4.stack,
			limitDefault: prevLim,
			limited,
			capToString: Function.prototype.toString.call(Error.captureStackTrace),
			errToString: Function.prototype.toString.call(Error),
		});
	})()`)
	var m map[string]any
	if err := json.Unmarshal([]byte(got), &m); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, got)
	}
	t.Logf("Error diagnostics: %s", got)
	if s, _ := m["e1Stack"].(string); !strings.HasPrefix(s, "Error: foo\n    at ") || strings.Contains(s, "at construct (") {
		t.Errorf("e1.stack = %q, want prefix \"Error: foo\\n    at \" without construct trap", s)
	}
	if s, _ := m["e2Stack"].(string); !strings.HasPrefix(s, "Error\n    at ") {
		t.Errorf("e2.stack = %q, want prefix \"Error\\n    at \"", s)
	}
	if s, _ := m["e3Stack"].(string); !strings.HasPrefix(s, "TypeError: bad\n    at ") {
		t.Errorf("e3.stack = %q, want prefix \"TypeError: bad\\n    at \"", s)
	}
	if s, _ := m["eDomStack"].(string); !strings.HasPrefix(s, "SyntaxError: nope\n    at ") {
		t.Errorf("eDom.stack = %q, want SyntaxError: nope header", s)
	}
	if s, _ := m["eSubStack"].(string); !strings.HasPrefix(s, "CustomSub: submsg\n    at ") { // as in V8, which reads the name when the stack is first read
		t.Errorf("eSub.stack = %q, want CustomSub: submsg header", s)
	}
	if s, _ := m["eIfrStack"].(string); !strings.HasPrefix(s, "Error: ifr\n    at ") {
		t.Errorf("eIfr.stack = %q, want Error: ifr header", s)
	}
	if s, _ := m["captured"].(string); !strings.HasPrefix(s, "CustomErr: boom\n    at ") || strings.Contains(s, "inner") {
		t.Errorf("captured = %q, want CustomErr: boom header without inner frame", s)
	}
	if s, _ := m["e4Stack"].(string); s != "custom-stack" {
		t.Errorf("e4.stack = %q, want custom-stack", s)
	}
	if m["limitDefault"] != float64(10) {
		t.Errorf("Error.stackTraceLimit = %v, want 10", m["limitDefault"])
	}
	if s, _ := m["limited"].(string); strings.Count(s, "\n    at ") != 1 || !strings.Contains(s, "at d3 (") {
		t.Errorf("limited stack = %q, want 1 frame at d3", s)
	}
	if s, _ := m["capToString"].(string); s != "function captureStackTrace() { [native code] }" {
		t.Errorf("Error.captureStackTrace.toString() = %q", s)
	}
	if s, _ := m["errToString"].(string); s != "function Error() { [native code] }" {
		t.Errorf("Error.toString() = %q", s)
	}
}

func TestV8ParityBrandsAndDescriptors(t *testing.T) {
	rt := fidelityRuntime(t, uaChrome, nil)
	got := evalString(t, rt, `(() => {
		const tag = (v) => Object.prototype.toString.call(v);
		const c2 = document.createElement("canvas");
		const ctx2d = c2.getContext("2d");
		const cgl = document.createElement("canvas");
		const gl = cgl.getContext("webgl");
		const navUAGet = Object.getOwnPropertyDescriptor(Navigator.prototype, "userAgent")?.get;
		const navWDGet = Object.getOwnPropertyDescriptor(Navigator.prototype, "webdriver")?.get;
		const winIWGet = Object.getOwnPropertyDescriptor(window, "innerWidth")?.get;
		const docVisGet = Object.getOwnPropertyDescriptor(Document.prototype, "visibilityState")?.get;
		const dtfOpts = Intl.DateTimeFormat().resolvedOptions();
		return JSON.stringify({
			window: tag(window),
			document: tag(document),
			docIsHTMLDoc: document instanceof HTMLDocument,
			docIsDoc: document instanceof Document,
			newDocTag: tag(new Document()),
			navigator: tag(navigator),
			screen: tag(screen),
			history: tag(history),
			historyInst: history instanceof History,
			location: tag(location),
			locationInst: location instanceof Location,
			performance: tag(performance),
			performanceInst: performance instanceof Performance,
			performanceET: performance instanceof EventTarget,
			crypto: tag(crypto),
			localStorage: tag(localStorage),
			sessionStorage: tag(sessionStorage),
			plugins: tag(navigator.plugins),
			mimeTypes: tag(navigator.mimeTypes),
			permissions: tag(navigator.permissions),
			connection: tag(navigator.connection),
			ctx2d: tag(ctx2d),
			webgl: tag(gl),
			intl: tag(Intl),
			console: tag(console),
			navUAGet: navUAGet ? Function.prototype.toString.call(navUAGet) : null,
			navWDGet: navWDGet ? Function.prototype.toString.call(navWDGet) : null,
			navWebdriver: navigator.webdriver,
			winIWGet: winIWGet ? Function.prototype.toString.call(winIWGet) : null,
			docVisGet: docVisGet ? Function.prototype.toString.call(docVisGet) : null,
			docVis: document.visibilityState,
			docHidden: document.hidden,
			docHasFocus: document.hasFocus(),
			chromeRuntime: typeof window.chrome?.runtime,
			chromeLoadTimes: typeof window.chrome?.loadTimes,
			chromeCsi: typeof window.chrome?.csi,
			chromeApp: typeof window.chrome?.app,
			dtfKeys: Object.keys(dtfOpts).sort(),
			dtfOpts,
			deviceMemory: navigator.deviceMemory,
			screenAvailTop: screen.availTop,
			screenAvailLeft: screen.availLeft,
			outerW: window.outerWidth,
			outerH: window.outerHeight,
			screenX: window.screenX,
			screenY: window.screenY,
			dpr: window.devicePixelRatio,
		});
	})()`)
	var m map[string]any
	if err := json.Unmarshal([]byte(got), &m); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, got)
	}
	t.Logf("Brands & descriptors: %s", got)
	wantEq := map[string]any{
		"window":          "[object Window]",
		"document":        "[object HTMLDocument]",
		"docIsHTMLDoc":    true,
		"docIsDoc":        true,
		"newDocTag":       "[object Document]",
		"navigator":       "[object Navigator]",
		"screen":          "[object Screen]",
		"history":         "[object History]",
		"historyInst":     true,
		"location":        "[object Location]",
		"locationInst":    true,
		"performance":     "[object Performance]",
		"performanceInst": true,
		"performanceET":   true,
		"crypto":          "[object Crypto]",
		"localStorage":    "[object Storage]",
		"sessionStorage":  "[object Storage]",
		"plugins":         "[object PluginArray]",
		"mimeTypes":       "[object MimeTypeArray]",
		"permissions":     "[object Permissions]",
		"connection":      "[object NetworkInformation]",
		"ctx2d":           "[object CanvasRenderingContext2D]",
		"webgl":           "[object WebGLRenderingContext]",
		"intl":            "[object Intl]",
		"console":         "[object console]",
		"navUAGet":        "function get userAgent() { [native code] }",
		"navWDGet":        "function get webdriver() { [native code] }",
		"navWebdriver":    false,
		"winIWGet":        "function get innerWidth() { [native code] }",
		"docVisGet":       "function get visibilityState() { [native code] }",
		"docVis":          "visible",
		"docHidden":       false,
		"docHasFocus":     true,
		"chromeRuntime":   "undefined", // as in Chrome, where no extension can be reached
		"chromeLoadTimes": "function",
		"chromeCsi":       "function",
		"chromeApp":       "object",
	}
	for k, want := range wantEq {
		if m[k] != want {
			t.Errorf("%s = %#v, want %#v", k, m[k], want)
		}
	}
	if opts, ok := m["dtfOpts"].(map[string]any); ok {
		for _, req := range []string{"locale", "calendar", "numberingSystem", "timeZone", "year", "month", "day"} {
			if _, ok := opts[req]; !ok {
				t.Errorf("Intl.DateTimeFormat().resolvedOptions() missing %q: %v", req, opts)
			}
		}
	}
}

func TestEventNodeBrandChecksAndOfflineAudioDSP(t *testing.T) {
	rt := fidelityRuntime(t, uaChrome, nil)
	got := evalString(t, rt, `(function() {
		const throws = (fn) => { try { fn(); return false; } catch (e) { return e instanceof TypeError; } };
		const ev = new Event("click", { bubbles: true });
		const a = document.createElement("div");
		a.setHTMLUnsafe("<b>ok</b>");
		const html = a.getHTML();

		const oac = new OfflineAudioContext(1, 500, 44100);
		const osc = oac.createOscillator();
		osc.type = "triangle";
		osc.frequency.setValueAtTime(1000, 0);
		const comp = oac.createDynamicsCompressor();
		comp.threshold.setValueAtTime(-50, 0);
		comp.knee.setValueAtTime(40, 0);
		comp.ratio.setValueAtTime(12, 0);
		osc.connect(comp);
		comp.connect(oac.destination);
		osc.start(0);

		let completed = false;
		let sum = 0;
		let bufLen = 0;
		oac.oncomplete = (e) => {
			completed = true;
			const ch = e.renderedBuffer.getChannelData(0);
			bufLen = ch.length;
			for (let i = 0; i < ch.length; i++) sum += Math.abs(ch[i]);
		};
		oac.startRendering();
		window.__oacState = () => ({ completed, bufLen, nonZero: sum > 1.0 });

		return JSON.stringify({
			evProtoTypeThrows: throws(() => Event.prototype.type),
			evProtoTargetThrows: throws(() => Event.prototype.target),
			evProtoTimeStampThrows: throws(() => Event.prototype.timeStamp),
			evType: ev.type,
			evBubbles: ev.bubbles,
			nodeProtoTypeThrows: throws(() => Node.prototype.nodeType),
			nodeProtoNameThrows: throws(() => Node.prototype.nodeName),
			nodeProtoTextThrows: throws(() => Node.prototype.textContent),
			nodeEntity: Node.ENTITY_NODE,
			nodeEntityRef: Node.ENTITY_REFERENCE_NODE,
			nodeNotation: Node.NOTATION_NODE,
			getHTML: html,
			oacIsBase: oac instanceof BaseAudioContext,
			acIsBase: (new AudioContext()) instanceof BaseAudioContext,
		});
	})()`)
	rt.microtasks()
	oacRes := evalString(t, rt, `JSON.stringify(window.__oacState())`)
	var m map[string]any
	if err := json.Unmarshal([]byte(got), &m); err != nil {
		t.Fatalf("unmarshal: %v (%s)", err, got)
	}
	for _, k := range []string{"evProtoTypeThrows", "evProtoTargetThrows", "evProtoTimeStampThrows", "evBubbles", "nodeProtoTypeThrows", "nodeProtoNameThrows", "nodeProtoTextThrows", "oacIsBase", "acIsBase"} {
		if m[k] != true {
			t.Errorf("%s = %#v, want true", k, m[k])
		}
	}
	if m["evType"] != "click" {
		t.Errorf("evType = %#v, want click", m["evType"])
	}
	if m["getHTML"] != "<b>ok</b>" {
		t.Errorf("getHTML = %#v, want <b>ok</b>", m["getHTML"])
	}
	if m["nodeEntity"] != float64(6) || m["nodeEntityRef"] != float64(5) || m["nodeNotation"] != float64(12) {
		t.Errorf("node constants = %v/%v/%v, want 6/5/12", m["nodeEntity"], m["nodeEntityRef"], m["nodeNotation"])
	}
	var oacMap map[string]any
	if err := json.Unmarshal([]byte(oacRes), &oacMap); err != nil {
		t.Fatalf("unmarshal oac: %v (%s)", err, oacRes)
	}
	if oacMap["completed"] != true || oacMap["bufLen"] != float64(500) || oacMap["nonZero"] != true {
		t.Errorf("OfflineAudioContext DSP = %#v, want completed=true, bufLen=500, nonZero=true", oacMap)
	}
}
