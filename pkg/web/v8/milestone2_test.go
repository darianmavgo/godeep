package v8_test

import (
	"context"
	"strings"
	"testing"

	"godeep/pkg/web/v8"
)

func evalV8(t *testing.T, iso *v8.Isolate, src string) string {
	t.Helper()
	val, err := iso.Eval(context.Background(), src)
	if err != nil {
		t.Fatalf("Eval failed: %v\nsrc:\n%s", err, src)
	}
	return val.ToString()
}

func TestMilestone2DestructuringAndSpread(t *testing.T) {
	iso := v8.NewIsolate(v8.DefaultTierConfig())
	got := evalV8(t, iso, `
		const { a, b = 10, c: d, ...restObj } = { a: 1, c: 3, x: 4, y: 5 };
		const [x, , y = 20, ...restArr] = [7, 8, undefined, 9, 10];
		let s1 = 1, s2 = 2;
		[s1, s2] = [s2, s1];

		let pairs = [];
		for (const [k, v] of Object.entries({ p: 1, q: 2 })) {
			pairs.push(k + "=" + v);
		}

		function sumObj({ m, n = 5 } = {}, ...more) {
			let t = m + n;
			for (const v of more) t += v;
			return t;
		}
		const arrowSum = ([u, v = 2]) => u + v;

		class Box {
			constructor(x, y, z) { this.total = x + y + z; }
		}
		const nums = [10, 20, 30];
		const box = new Box(...nums);
		const mergedArr = [0, ...nums, 40];
		const mergedObj = { ...restObj, z: 6 };

		JSON.stringify({
			a, b, d, restObj,
			x, y, restArr,
			swapped: [s1, s2],
			pairs,
			fnRes: sumObj({ m: 3 }, ...[4, 5]),
			arrowRes: arrowSum([8]),
			boxTotal: box.total,
			mergedArr,
			mergedObj
		});
	`)
	for _, want := range []string{
		`"a":1`, `"b":10`, `"d":3`,
		`"x":7`, `"y":20`, `"restArr":[9,10]`,
		`"swapped":[2,1]`,
		`"pairs":["p=1","q=2"]`,
		`"fnRes":17`, `"arrowRes":10`,
		`"boxTotal":60`,
		`"mergedArr":[0,10,20,30,40]`,
		`"z":6`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}
}

func TestMilestone2TemplatesRegExpControlFlow(t *testing.T) {
	iso := v8.NewIsolate(v8.DefaultTierConfig())
	got := evalV8(t, iso, `
		const name = "V8";
		const tpl = ` + "`hello ${name} ${1 + 2} ${`[${name}]`}`" + `;

		const re = /([a-z]+)(\d+)/gi;
		const matched = "a1 b22 c333".match(re);
		const replaced = "foo1 bar2".replace(/([a-z]+)(\d+)/g, (_, w, n) => w.toUpperCase() + ":" + (Number(n) * 2));
		const split = "a, b;  c".split(/[,;]\s*/);
		const searched = "hello 123 world".search(/\d+/);
		const tested = /^\s+at\s+/.test("    at fn (<script>)");

		let hits = [];
		outer: for (let i = 0; i < 3; i++) {
			for (let j = 0; j < 3; j++) {
				if (j === 1) continue outer;
				hits.push(i + ":" + j);
				if (i === 2) break outer;
			}
		}

		let dw = 0;
		do { dw++; } while (dw < 3);

		let sw = "";
		switch (2) {
			case 1: sw = "one"; break;
			case 2: sw = "two"; break;
			default: sw = "other";
		}

		const undefType = typeof neverDeclaredIdentifier123;
		const voidVal = void 42;
		const inCheck = ("a" in { a: 1 }) && !("b" in { a: 1 });

		JSON.stringify({
			tpl, matched, replaced, split, searched, tested,
			hits, dw, sw, undefType, voidIsUndef: voidVal === undefined, inCheck
		});
	`)
	for _, want := range []string{
		`"tpl":"hello V8 3 [V8]"`,
		`"matched":["a1","b22","c333"]`,
		`"replaced":"FOO:2 BAR:4"`,
		`"split":["a","b","c"]`,
		`"searched":6`,
		`"tested":true`,
		`"hits":["0:0","1:0","2:0"]`,
		`"dw":3`, `"sw":"two"`,
		`"undefType":"undefined"`,
		`"voidIsUndef":true`,
		`"inCheck":true`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}
}

func TestMilestone2SymbolWeakProxyReflect(t *testing.T) {
	iso := v8.NewIsolate(v8.DefaultTierConfig())
	got := evalV8(t, iso, `
		const s1 = Symbol("id");
		const s2 = Symbol.for("shared");
		const s3 = Symbol.for("shared");

		class Range {
			constructor(n) { this.n = n; }
			get [Symbol.toStringTag]() { return "CustomRange"; }
			*[Symbol.iterator]() {
				for (let i = 0; i < this.n; i++) yield i * 10;
			}
		}
		const r = new Range(3);
		const tag = Object.prototype.toString.call(r);
		const spreadRange = [...r];

		const wm = new WeakMap();
		const ws = new WeakSet();
		const keyObj = { k: 1 };
		wm.set(keyObj, "secret");
		ws.add(keyObj);

		const target = { a: 1, b: 2 };
		const p = new Proxy(target, {
			get(t, prop, recv) {
				if (prop === "a") return Reflect.get(t, prop, recv) * 100;
				return Reflect.get(t, prop, recv);
			},
			has(t, prop) {
				return prop === "virtual" || Reflect.has(t, prop);
			}
		});

		const objWithSym = { [s1]: 42, plain: 7 };
		const ownKeysLen = Reflect.ownKeys(objWithSym).length;

		JSON.stringify({
			symEq: s2 === s3,
			symType: typeof s1,
			tag,
			spreadRange,
			wmVal: wm.get(keyObj),
			wsHas: ws.has(keyObj),
			proxyA: p.a,
			proxyB: p.b,
			proxyHas: ("virtual" in p) && ("a" in p),
			symVal: objWithSym[s1],
			keysOnlyPlain: Object.keys(objWithSym),
			ownKeysLen
		});
	`)
	for _, want := range []string{
		`"symEq":true`,
		`"symType":"symbol"`,
		`"tag":"[object CustomRange]"`,
		`"spreadRange":[0,10,20]`,
		`"wmVal":"secret"`,
		`"wsHas":true`,
		`"proxyA":100`, `"proxyB":2`,
		`"proxyHas":true`,
		`"symVal":42`,
		`"keysOnlyPlain":["plain"]`,
		`"ownKeysLen":2`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}
}

func TestMilestone2PromiseTypedArraysDate(t *testing.T) {
	iso := v8.NewIsolate(v8.DefaultTierConfig())
	ctx := context.Background()
	_, err := iso.Eval(ctx, `
		globalThis.out = {};
		const order = [];
		queueMicrotask(() => order.push("qm"));
		Promise.resolve(1)
			.then(v => { order.push("t1:" + v); return v + 2; })
			.then(v => { order.push("t2:" + v); return v * 3; })
			.finally(() => order.push("fin"))
			.then(v => { globalThis.out.chain = v; });

		Promise.all([Promise.resolve(10), 20, Promise.resolve(30)]).then(a => {
			globalThis.out.all = a;
		});
		Promise.allSettled([Promise.resolve("ok"), Promise.reject("bad")]).then(r => {
			globalThis.out.settled = r;
		});
		Promise.race([Promise.resolve("first"), Promise.resolve("second")]).then(v => {
			globalThis.out.race = v;
		});

		const ab = new ArrayBuffer(16);
		const dv = new DataView(ab);
		dv.setUint32(0, 0x12345678, true);
		dv.setFloat64(8, 3.5, true);
		const u8 = new Uint8Array(ab, 0, 4);
		const clamped = new Uint8ClampedArray([300, -5, 128]);
		const f64 = new Float64Array(ab, 8, 1);

		const d = new Date(Date.UTC(2025, 0, 15, 12, 30, 0));
		globalThis.out.order = order;
		globalThis.out.bytes = [u8[0], u8[1], u8[2], u8[3]];
		globalThis.out.clamped = [clamped[0], clamped[1], clamped[2]];
		globalThis.out.f64 = f64[0];
		globalThis.out.iso = d.toISOString();
		globalThis.out.nowOk = Date.now() > 1700000000000;
		globalThis.out.tzType = typeof d.getTimezoneOffset();
	`)
	if err != nil {
		t.Fatalf("Eval failed: %v", err)
	}
	if err := iso.DrainMicrotasks(ctx); err != nil {
		t.Fatalf("DrainMicrotasks: %v", err)
	}
	got := evalV8(t, iso, `JSON.stringify(globalThis.out)`)
	for _, want := range []string{
		`"chain":9`,
		`"all":[10,20,30]`,
		`"race":"first"`,
		`"status":"fulfilled"`,
		`"status":"rejected"`,
		`"bytes":[120,86,52,18]`,
		`"clamped":[255,0,128]`,
		`"f64":3.5`,
		`"iso":"2025-01-15T12:30:00.000Z"`,
		`"nowOk":true`,
		`"tzType":"number"`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}
}
