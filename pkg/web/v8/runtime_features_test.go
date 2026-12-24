package v8

import (
	"context"
	"strings"
	"testing"

	"godeep/pkg/web/v8/value"
)

func TestTryCatchFinallyAndErrorStacks(t *testing.T) {
	ctx := context.Background()
	iso := NewIsolate(DefaultTierConfig())

	res, err := iso.Eval(ctx, `
		let trace = [];
		function boom() {
			throw new TypeError("bad input");
		}
		function middle() {
			return boom();
		}
		function runWithFinally() {
			try {
				trace.push("try");
				return "from-try";
			} finally {
				trace.push("finally-after-return");
			}
		}
		let retVal = runWithFinally();

		let caughtName = "";
		let caughtMsg = "";
		let caughtIsError = false;
		let caughtIsTypeError = false;
		let caughtStack = "";
		try {
			try {
				middle();
			} finally {
				trace.push("inner-finally-on-throw");
			}
		} catch (e) {
			caughtName = e.name;
			caughtMsg = e.message;
			caughtIsError = e instanceof Error;
			caughtIsTypeError = e instanceof TypeError;
			caughtStack = e.stack;
			trace.push("caught");
		} finally {
			trace.push("outer-finally");
		}
		JSON.stringify({
			retVal: retVal,
			trace: trace,
			caughtName: caughtName,
			caughtMsg: caughtMsg,
			caughtIsError: caughtIsError,
			caughtIsTypeError: caughtIsTypeError,
			hasBoomFrame: caughtStack.includes("at boom"),
			hasMiddleFrame: caughtStack.includes("at middle"),
			hasHeader: caughtStack.startsWith("TypeError: bad input")
		});
	`)
	if err != nil {
		t.Fatalf("eval: %v", err)
	}
	got := res.ToString()
	for _, want := range []string{
		`"retVal":"from-try"`,
		`"trace":["try","finally-after-return","inner-finally-on-throw","caught","outer-finally"]`,
		`"caughtName":"TypeError"`,
		`"caughtMsg":"bad input"`,
		`"caughtIsError":true`,
		`"caughtIsTypeError":true`,
		`"hasBoomFrame":true`,
		`"hasMiddleFrame":true`,
		`"hasHeader":true`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}
}

func TestClassesExtendsSuperPrototypesAndDescriptors(t *testing.T) {
	ctx := context.Background()
	iso := NewIsolate(DefaultTierConfig())

	res, err := iso.Eval(ctx, `
		class NodeBase {
			constructor(tag) {
				this._tag = tag;
				this.children = [];
			}
			describe() {
				return "<" + this._tag + ">";
			}
			get tagName() {
				return this._tag.toUpperCase();
			}
			static kind() {
				return "NodeBase";
			}
		}

		class ElementNode extends NodeBase {
			constructor(tag, id) {
				super(tag);
				this._id = id;
			}
			describe() {
				return super.describe() + "#" + this._id;
			}
			get id() {
				return this._id;
			}
			set id(v) {
				this._id = String(v).trim();
			}
		}

		const el = new ElementNode("div", "hero");
		el.id = "  main  ";

		Object.defineProperty(ElementNode.prototype, "summary", {
			get: function() { return this.tagName + ":" + this.id; },
			enumerable: false,
			configurable: true
		});

		const proto = Object.getPrototypeOf(el);
		const raw = Object.create(null);
		Object.defineProperties(raw, {
			a: { value: 10, writable: true, enumerable: true, configurable: true },
			hidden: { value: 99, writable: false, enumerable: false, configurable: true }
		});
		const desc = Object.getOwnPropertyDescriptor(raw, "hidden");

		JSON.stringify({
			descStr: el.describe(),
			tagName: el.tagName,
			id: el.id,
			summary: el.summary,
			staticInherited: ElementNode.kind(),
			isElement: el instanceof ElementNode,
			isNode: el instanceof NodeBase,
			protoMatch: proto === ElementNode.prototype,
			protoChain: el.__proto__.__proto__ === NodeBase.prototype,
			rawKeys: Object.keys(raw),
			rawOwnNames: Object.getOwnPropertyNames(raw),
			hiddenWritable: desc.writable,
			hiddenEnum: desc.enumerable
		});
	`)
	if err != nil {
		t.Fatalf("eval: %v", err)
	}
	got := res.ToString()
	for _, want := range []string{
		`"descStr":"<div>#main"`,
		`"tagName":"DIV"`,
		`"id":"main"`,
		`"summary":"DIV:main"`,
		`"staticInherited":"NodeBase"`,
		`"isElement":true`,
		`"isNode":true`,
		`"protoMatch":true`,
		`"protoChain":true`,
		`"rawKeys":["a"]`,
		`"hiddenWritable":false`,
		`"hiddenEnum":false`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}
	if !strings.Contains(got, `"hidden"`) {
		t.Fatalf("expected hidden in getOwnPropertyNames: %s", got)
	}
}

func TestClosuresBlockScopeAndBuiltins(t *testing.T) {
	ctx := context.Background()
	iso := NewIsolate(DefaultTierConfig())

	res, err := iso.Eval(ctx, `
		// Block scope & per-iteration let closure capture
		const fns = [];
		for (let i = 0; i < 4; i++) {
			fns.push(() => i * 10);
		}
		const captured = fns.map(f => f());

		// Array methods
		const arr = [1, 2, 3, 4, 5];
		arr.push(6);
		const popped = arr.pop();
		const shifted = arr.shift();
		arr.unshift(10);
		const sliced = arr.slice(1, 4);
		const spliced = arr.splice(1, 2, 20, 30);
		const filtered = arr.filter(x => x >= 10);
		const sum = filtered.reduce((a, b) => a + b, 0);
		const found = arr.find(x => x === 30);
		const combined = [1, 2].concat([3, 4]);

		// String methods
		const s = "  Hello, GoDeep V8!  ".trim();
		const parts = s.split(" ");
		const replaced = s.replace("V8", "Turboshaft");

		// Function.prototype.call / apply / bind
		function greet(prefix, suffix) {
			return prefix + this.who + suffix;
		}
		const ctxObj = { who: "Gomium" };
		const c1 = greet.call(ctxObj, "[", "]");
		const c2 = greet.apply(ctxObj, ["<", ">"]);
		const bound = greet.bind(ctxObj, "(");
		const c3 = bound(")");

		// Map & Set
		const m = new Map([["a", 1], ["b", 2]]);
		m.set("c", 3);
		const mHas = m.has("b");
		m.delete("a");
		const st = new Set([1, 2, 2, 3]);
		st.add(4);

		// JSON roundtrip
		const parsed = JSON.parse('{"ok":true,"nums":[1,2,3]}');

		JSON.stringify({
			captured: captured,
			popped: popped,
			shifted: shifted,
			sliced: sliced,
			spliced: spliced,
			sum: sum,
			found: found,
			has30: arr.includes(30),
			idx30: arr.indexOf(30),
			someGt25: arr.some(x => x > 25),
			everyPos: arr.every(x => x > 0),
			joined: combined.join("-"),
			strLen: s.length,
			strLower: s.toLowerCase(),
			strUpper: s.toUpperCase().slice(0, 5),
			strSub: s.substring(0, 5),
			strStarts: s.startsWith("Hello"),
			strEnds: s.endsWith("!"),
			strChar: s.charAt(0),
			strCode: s.charCodeAt(0),
			strParts: parts.length,
			replaced: replaced,
			c1: c1,
			c2: c2,
			c3: c3,
			mapSize: m.size,
			mapHas: mHas,
			mapGet: m.get("c"),
			setSize: st.size,
			setHas3: st.has(3),
			parsedOk: parsed.ok,
			parsedLen: parsed.nums.length
		});
	`)
	if err != nil {
		t.Fatalf("eval: %v", err)
	}
	got := res.ToString()
	for _, want := range []string{
		`"captured":[0,10,20,30]`,
		`"popped":6`,
		`"shifted":1`,
		`"sliced":[2,3,4]`,
		`"spliced":[2,3]`,
		`"sum":60`,
		`"found":30`,
		`"has30":true`,
		`"idx30":2`,
		`"someGt25":true`,
		`"everyPos":true`,
		`"joined":"1-2-3-4"`,
		`"strLower":"hello, godeep v8!"`,
		`"strUpper":"HELLO"`,
		`"strSub":"Hello"`,
		`"strStarts":true`,
		`"strEnds":true`,
		`"strChar":"H"`,
		`"strCode":72`,
		`"strParts":3`,
		`"replaced":"Hello, GoDeep Turboshaft!"`,
		`"c1":"[Gomium]"`,
		`"c2":"<Gomium>"`,
		`"c3":"(Gomium)"`,
		`"mapSize":2`,
		`"mapHas":true`,
		`"mapGet":3`,
		`"setSize":4`,
		`"setHas3":true`,
		`"parsedOk":true`,
		`"parsedLen":3`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}
}

func TestDOMStyleIIFEWithHostFuncsAndTurboshaftTierUp(t *testing.T) {
	ctx := context.Background()
	iso := NewIsolate(TierConfig{
		SparkplugThreshold:  3,
		MaglevThreshold:     8,
		TurboshaftThreshold: 16,
		OSRLoopThreshold:    500,
		MaxDeoptsBeforePin:  3,
	})

	// Register real Go host functions (__dom, __console, __now)
	var hostLogs []string
	domStore := map[int]map[string]string{}
	nextID := 1
	iso.RegisterHostFunc("__now", func(_ context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
		return value.FromNumber(1234.5), nil
	})
	iso.RegisterHostFunc("__console", func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) >= 2 {
			hostLogs = append(hostLogs, args[0].ToString()+":"+args[1].ToString())
		}
		return value.Undefined(), nil
	})
	iso.RegisterHostFunc("__dom", func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.Undefined(), nil
		}
		op := args[0].ToString()
		switch op {
		case "createElement":
			id := nextID
			nextID++
			domStore[id] = map[string]string{"tag": args[1].ToString(), "text": ""}
			return value.Smi(int32(id)), nil
		case "setText":
			id := int(args[1].ToInt32())
			domStore[id]["text"] = args[2].ToString()
			return value.Undefined(), nil
		case "getText":
			id := int(args[1].ToInt32())
			return value.FromString(domStore[id]["text"]), nil
		}
		return value.Undefined(), nil
	})

	res, err := iso.Eval(ctx, `
		(function() {
			const __dom = globalThis.__dom;
			const __console = globalThis.__console;
			const __now = globalThis.__now;
			const cache = new Map();
			const tags = new Set();

			class Node {
				constructor(id) {
					this._id = id;
				}
				get nodeId() { return this._id; }
			}

			class Element extends Node {
				constructor(id, tag) {
					super(id);
					this.tagName = tag.toUpperCase();
					tags.add(this.tagName);
				}
				computeScore(n) {
					let acc = 0;
					let i = 0;
					while (i < n) {
						acc = acc + i;
						i = i + 1;
					}
					return acc;
				}
			}

			Object.defineProperty(Element.prototype, "textContent", {
				get: function() { return __dom("getText", this._id); },
				set: function(v) { __dom("setText", this._id, String(v)); },
				enumerable: true,
				configurable: true
			});

			function createElement(tag) {
				const id = __dom("createElement", tag);
				const el = new Element(id, tag);
				cache.set(id, el);
				return el;
			}

			const div = createElement("div");
			div.textContent = "hello-v8";

			let score = 0;
			for (let k = 0; k < 20; k++) {
				score = div.computeScore(25);
			}

			let caught = "";
			try {
				throw new RangeError("bounds");
			} catch (e) {
				caught = e.name + ":" + e.message;
			} finally {
				__console("info", "dom-iife-done@" + __now());
			}

			globalThis.__computeScoreFn = Element.prototype.computeScore;
			return JSON.stringify({
				id: div.nodeId,
				tag: div.tagName,
				text: div.textContent,
				cacheSize: cache.size,
				hasDivTag: tags.has("DIV"),
				score: score,
				caught: caught
			});
		})();
	`)
	if err != nil {
		t.Fatalf("eval DOM IIFE: %v", err)
	}
	got := res.ToString()
	for _, want := range []string{
		`"id":1`,
		`"tag":"DIV"`,
		`"text":"hello-v8"`,
		`"cacheSize":1`,
		`"hasDivTag":true`,
		`"score":300`,
		`"caught":"RangeError:bounds"`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}
	if len(hostLogs) != 1 || hostLogs[0] != "info:dom-iife-done@1234.5" {
		t.Fatalf("unexpected hostLogs: %v", hostLogs)
	}

	// Verify Element.prototype.computeScore tiered all the way up to Turboshaft!
	fnVal, ok := iso.GetGlobal("__computeScoreFn")
	if !ok || fnVal.Kind() != value.KindFunction || fnVal.Fn() == nil {
		t.Fatalf("__computeScoreFn not found")
	}
	if fnVal.Fn().CurrentTier != value.TierTurboshaft {
		t.Fatalf("Element.prototype.computeScore tier = %s, want Turboshaft", fnVal.Fn().CurrentTier)
	}
}
