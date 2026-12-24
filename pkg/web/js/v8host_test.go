package js

import (
	"context"
	"strings"
	"testing"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/v8/value"
)

func TestRuntimeV8IntegrationAndCleanWindowSurface(t *testing.T) {
	var logs []string
	rt, err := New(Options{
		Virtual: true,
		Console: func(level, msg, _ string) {
			logs = append(logs, level+":"+msg)
		},
	})
	if err != nil {
		t.Fatalf("js.New: %v", err)
	}
	defer rt.Close()
	doc, err := dom.ParseString(`<!doctype html><html><body></body></html>`)
	if err != nil {
		t.Fatalf("dom.ParseString: %v", err)
	}
	BindDOM(rt, doc, nil)
	if err := rt.RunPrelude(); err != nil {
		t.Fatalf("RunPrelude: %v", err)
	}

	// Verify __v8 is stripped from globalThis after RunPrelude (zero WebIDL leak).
	leaked, err := rt.EvalAny(`Object.getOwnPropertyNames(globalThis).includes("__v8")`)
	if err != nil {
		t.Fatalf("check __v8 leak: %v", err)
	}
	if leaked != false {
		t.Fatalf("__v8 leaked onto globalThis")
	}

	// Evaluate a page script function directly on V8 and drive it from Ignition -> Turboshaft.
	if err := rt.Eval(`
		function hotSum(n) {
			let s = 0;
			let i = 0;
			while (i < n) {
				s = s + i;
				i = i + 1;
			}
			return s;
		}
	`, "hot.js"); err != nil {
		t.Fatalf("rt.Eval hotSum: %v", err)
	}

	ctx := context.Background()
	for i := 0; i < 140; i++ {
		res, err := rt.CallV8(ctx, "hotSum", value.Smi(20))
		if err != nil {
			t.Fatalf("CallV8 iter %d: %v", i, err)
		}
		if res.ToNumber() != 190 {
			t.Fatalf("CallV8 iter %d = %v, want 190", i, res.ToNumber())
		}
	}

	stats := rt.V8Stats()
	if len(stats.Funcs) != 1 {
		t.Fatalf("expected 1 V8 function, got %d", len(stats.Funcs))
	}
	f := stats.Funcs[0]
	if f.Tier != value.TierTurboshaft {
		t.Fatalf("hotSum tier = %s, want Turboshaft", f.Tier)
	}
	if f.ARM64Bytes == 0 || f.AMD64Bytes == 0 {
		t.Fatalf("expected native codegen bytes > 0, got arm64=%d amd64=%d", f.ARM64Bytes, f.AMD64Bytes)
	}
	if !strings.Contains(stats.Format(), "tier=Turboshaft") {
		t.Fatalf("unexpected V8Stats format: %s", stats.Format())
	}

	// Verify EvalV8 forwards console.log to Runtime.console.
	if _, err := rt.EvalV8(ctx, `console.log("v8-integrated", 42)`); err != nil {
		t.Fatalf("EvalV8: %v", err)
	}
	found := false
	for _, l := range logs {
		if l == "log:v8-integrated 42" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected console.log forwarded, got %v", logs)
	}
}

func TestEvalV8RealRuntimeDOMHostBridge(t *testing.T) {
	var logs []string
	rt, err := New(Options{
		Virtual: true,
		Console: func(level, msg, _ string) {
			logs = append(logs, level+":"+msg)
		},
	})
	if err != nil {
		t.Fatalf("js.New: %v", err)
	}
	defer rt.Close()

	doc, err := dom.ParseString(`<!doctype html><html><body><div id="app">initial</div></body></html>`)
	if err != nil {
		t.Fatalf("dom.ParseString: %v", err)
	}
	BindDOM(rt, doc, nil)

	// Execute a real DOM-style IIFE directly on Pure-Go V8 calling the real Go
	// __dom, __console, and __now host bindings, with classes, getters/setters,
	// try/catch/finally, Map/Set, JSON, closures, and a hot Turboshaft loop.
	ctx := context.Background()
	res, err := rt.EvalV8(ctx, `
		(function() {
			const wrappers = new Map();
			const seenTags = new Set();

			class V8Node {
				constructor(id) { this._id = id; }
				get id() { return this._id; }
			}
			class V8Element extends V8Node {
				constructor(id) {
					super(id);
					const info = __dom("info", id);
					seenTags.add(info[1].toUpperCase());
				}
				hotWork(n) {
					let s = 0;
					let i = 0;
					while (i < n) {
						s = s + i;
						i = i + 1;
					}
					return s;
				}
			}
			Object.defineProperty(V8Element.prototype, "textContent", {
				get: function() { return __dom("text", this._id); },
				set: function(v) { __dom("setText", this._id, String(v)); },
				enumerable: true,
				configurable: true
			});

			const docId = __dom("doc");
			const appId = __dom("byId", docId, "app");
			const app = new V8Element(appId);
			wrappers.set(appId, app);

			const before = app.textContent;
			app.textContent = "updated-by-pure-go-v8";
			const after = app.textContent;

			let total = 0;
			for (let k = 0; k < 140; k++) {
				total = app.hotWork(20);
			}

			let errMsg = "";
			try {
				throw new TypeError("v8-bridge-check");
			} catch (e) {
				errMsg = e.name + ":" + e.message;
			} finally {
				__console("warn", "bridge-ok@" + __now());
			}

			globalThis.__v8HotMethod = V8Element.prototype.hotWork;
			return JSON.stringify({
				appId: app.id,
				before: before,
				after: after,
				hasDiv: seenTags.has("DIV"),
				wrappersSize: wrappers.size,
				total: total,
				errMsg: errMsg
			});
		})();
	`)
	if err != nil {
		t.Fatalf("EvalV8 DOM bridge IIFE: %v", err)
	}
	got := res.ToString()
	for _, want := range []string{
		`"before":"initial"`,
		`"after":"updated-by-pure-go-v8"`,
		`"hasDiv":true`,
		`"wrappersSize":1`,
		`"total":190`,
		`"errMsg":"TypeError:v8-bridge-check"`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}

	// Verify the actual Go dom.Node tree was mutated by Pure-Go V8!
	if !strings.Contains(doc.TextContent(), "updated-by-pure-go-v8") {
		t.Fatalf("expected real Go dom.Node tree to contain updated text, got %q", doc.TextContent())
	}

	// Verify __console forwarded to Runtime.console
	foundWarn := false
	for _, l := range logs {
		if strings.HasPrefix(l, "warn:bridge-ok@") {
			foundWarn = true
		}
	}
	if !foundWarn {
		t.Fatalf("expected warn:bridge-ok@... in logs, got %v", logs)
	}

	// Verify V8Element.prototype.hotWork promoted to Turboshaft!
	fnVal, ok := rt.V8().GetGlobal("__v8HotMethod")
	if !ok || fnVal.Kind() != value.KindFunction || fnVal.Fn() == nil {
		t.Fatalf("__v8HotMethod not found")
	}
	if fnVal.Fn().CurrentTier != value.TierTurboshaft {
		t.Fatalf("V8Element.prototype.hotWork tier = %s, want Turboshaft", fnVal.Fn().CurrentTier)
	}
}

func TestV8ExecutesPrelude(t *testing.T) {
	var logs []string
	rt, err := New(Options{
		Virtual: true,
		Console: func(level, msg, _ string) {
			logs = append(logs, level+":"+msg)
		},
	})
	if err != nil {
		t.Fatalf("js.New: %v", err)
	}
	defer rt.Close()

	doc, err := dom.ParseString(`<!doctype html><html><head><title>V8 Prelude</title></head><body><div id="root"></div></body></html>`)
	if err != nil {
		t.Fatalf("dom.ParseString: %v", err)
	}
	BindDOM(rt, doc, nil)

	ctx := context.Background()
	if err := rt.RunPreludeV8(ctx); err != nil {
		t.Fatalf("RunPreludeV8: %v", err)
	}

	// Exercise real DOM, Events, Promise/microtask queue, and URL directly on r.v8iso!
	res, err := rt.EvalV8(ctx, `
		(function() {
			const root = document.getElementById("root");
			const btn = document.createElement("button");
			btn.id = "go";
			btn.className = "primary";
			btn.textContent = "Click Me";
			root.appendChild(btn);

			const found = document.querySelector("#root button.primary");
			let clicked = 0;
			let eventPhaseSeen = 0;
			found.addEventListener("click", function(e) {
				clicked++;
				eventPhaseSeen = e.eventPhase;
			});
			found.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));

			const u = new URL("https://example.com:8443/path/to/page?foo=bar&n=42#top");

			globalThis.__promiseResult = "";
			Promise.resolve("micro").then(v => v + "-task").then(v => {
				globalThis.__promiseResult = v;
			});

			return JSON.stringify({
				tag: found.tagName,
				text: found.textContent,
				clicked: clicked,
				phase: eventPhaseSeen,
				host: u.hostname,
				port: u.port,
				path: u.pathname,
				foo: u.searchParams.get("foo"),
				hash: u.hash,
				title: document.title
			});
		})();
	`)
	if err != nil {
		t.Fatalf("EvalV8 DOM/Event/URL check: %v", err)
	}
	if err := rt.V8().DrainMicrotasks(ctx); err != nil {
		t.Fatalf("DrainMicrotasks: %v", err)
	}

	got := res.ToString()
	for _, want := range []string{
		`"tag":"BUTTON"`,
		`"text":"Click Me"`,
		`"clicked":1`,
		`"phase":2`,
		`"host":"example.com"`,
		`"port":"8443"`,
		`"path":"/path/to/page"`,
		`"foo":"bar"`,
		`"hash":"#top"`,
		`"title":"V8 Prelude"`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}

	pRes, ok := rt.V8().GetGlobal("__promiseResult")
	if !ok || pRes.ToString() != "micro-task" {
		t.Fatalf("__promiseResult = %v (ok=%v), want micro-task", pRes.ToString(), ok)
	}

	// Verify real Go dom.Node tree contains the created <button>
	if !strings.Contains(doc.TextContent(), "Click Me") {
		t.Fatalf("expected Go dom.Node tree to contain 'Click Me', got %q", doc.TextContent())
	}
}
