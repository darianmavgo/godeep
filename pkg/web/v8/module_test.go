package v8

import (
	"context"
	"errors"
	"strings"
	"testing"

	"godeep/pkg/web/v8/value"
)

// sources is a ModuleHost over source texts by URL.
type sources map[string]string

func (s sources) ResolveModule(_, spec string) (string, error) { return "m:" + spec, nil }
func (s sources) LoadModule(_ Ctx, url, _ string) (string, error) {
	if src, ok := s[url[2:]]; ok {
		return src, nil
	}
	return "", errors.New("no " + url)
}
func (s sources) InitImportMeta(url string, m *value.Object) { m.Set("url", value.FromString(url)) }

func TestModules(t *testing.T) {
	lib := sources{
		"live":    "export let n = 1; export function inc() { n++; } export default class { x() { return n } }",
		"re":      "export * from 'live'; export { n as m, default as D } from 'live'; export * as ns from 'live'; export const own = 5",
		"cycleA":  "import { b, useA } from 'cycleB'; export function a() { return 'a' + b } export const late = useA()",
		"cycleB":  "import { a, late } from 'cycleA'; export const b = 'b'; export function useA() { try { late } catch (e) { return e.name + a() } }",
		"tla":     "export let v = await Promise.resolve(7); v++",
		"useTla":  "import { v } from 'tla'; export const w = v * 2",
		"throws":  "throw new Error('boom')",
		"amb1":    "export * from 'x1'; export * from 'x2'",
		"x1":      "export const q = 1",
		"x2":      "export const q = 2",
		"data":    `{"k": [1, 2]}`,
		"default": "export default function () { return 3 }",
		"expr":    "export default () => 4",
		"str":     "const x = 1; export { x as 'a b' }",
		"min":     "import{n as e,inc as t}from'live';const a=()=>e;export{a as r,t as i}",
	}
	for src, want := range map[string]string{
		"import { n, inc } from 'live'; inc(); inc(); out = [n]":                                                                         "3",
		"import C, * as ns from 'live'; ns.inc(); out = [new C().x(), ns.n, Object.keys(ns), Object.prototype.toString.call(ns)]":        "2,2,default,inc,n,[object Module]",
		"import { n, m, D, ns, own, inc } from 're'; inc(); out = [n, m, ns.n, own, D.name]":                                             "2,2,2,5,default",
		"import { a, late } from 'cycleA'; out = [a(), late]":                                                                            "ab,ReferenceErrorab",
		"import { w } from 'useTla'; out = [w]":                                                                                          "16",
		"import f from 'default'; import g from 'expr'; out = [f(), f.name, g(), g.name]":                                                "3,default,4,default",
		"import d from 'data' with { type: 'json' }; out = d.k":                                                                          "1,2",
		"import { 'a b' as y } from 'str'; out = [y]":                                                                                    "1",
		"import{r,i}from'min';i();out=[r()]":                                                                                             "2",
		"import { w } from 'useTla'; const a = await import('useTla'), b = await import('tla'); out = [w, a.w, b.v]":                     "16,16,8",
		"const ns = await import('live'); out = [ns.n, (await import('live')) === ns]":                                                   "1,true",
		"try { await import('throws') } catch (e) { out = [e.message] }":                                                                 "boom",
		"try { await import('none') } catch (e) { out = [e.name] }":                                                                      "TypeError",
		"import { n } from 'live'; try { n = 5 } catch (e) { out = [e.name, n] }":                                                        "TypeError,1",
		"import * as ns from 'live'; try { ns.n = 5 } catch (e) { out = [e.name, Reflect.set(ns, 'n', 1), delete ns.zz] }":               "TypeError,false,true",
		"import { nope } from 'live'":                                                                                                    "SyntaxError: The requested module 'live' does not provide an export named 'nope'",
		"import { q } from 'amb1'":                                                                                                       "SyntaxError: The requested module 'amb1' contains conflicting star exports for name 'q'",
		"export { zz }":                                                                                                                  "SyntaxError: Export 'zz' is not defined in module",
		"import { n } from 'live'; { let s = 0; const f = () => n; for (let i = 0; i < 3000; i++) s += f(); out = [s, eval('n')] }":      "3000,1",
		"out = [typeof this, import.meta.url, typeof import.meta]; using d = { [Symbol.dispose]() { out.push('bye') } }; out.push('hi')": "undefined,main,object,hi,bye",
	} {
		iso := NewIsolate(DefaultTierConfig())
		iso.ModuleHost = lib
		ctx := context.Background()
		_, _ = iso.Eval(ctx, "var out = null")
		p, err := iso.EvalModule(ctx, src, "main")
		if err == nil {
			err = iso.DrainMicrotasks(ctx)
		}
		if err == nil {
			if s, v := PromiseResult(p); s != value.PromiseFulfilled {
				err = errors.New("not fulfilled: " + v.ToString())
			}
		}
		v, _ := iso.GetGlobal("out")
		got := v.ToString()
		if err != nil {
			got = err.Error()
		}
		if got != want && !(err != nil && strings.Contains(got, want)) {
			t.Errorf("%s\n got %s\nwant %s", src, got, want)
		}
	}
}

func TestDeferredForIn(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	iso.ModuleHost = sources{
		"deferred1": "Object.defineProperty(globalThis.targetProto, 'addedDuringEval', { value: 1, enumerable: true, configurable: true, writable: true }); export const m1 = 1;",
		"deferred2": "delete globalThis.receiver2.b; export const m2 = 1;",
		"deferred3": "delete globalThis.receiver3.b; export const m3 = 1;",
	}
	ctx := context.Background()
	_, _ = iso.Eval(ctx, "var out = null")
	p, err := iso.EvalModule(ctx, `
		import defer * as ns1 from 'deferred1';
		import defer * as ns2 from 'deferred2';
		import defer * as ns3 from 'deferred3';
		function forInKeys(object) {
		  const keys = [];
		  for (const key in object) keys.push(key);
		  return keys;
		}
		globalThis.targetProto = Object.create(ns1);
		const proto1 = Object.create(globalThis.targetProto);
		const receiver1 = { own: 1 };
		Object.setPrototypeOf(receiver1, proto1);
		forInKeys(receiver1);
		const a = forInKeys(receiver1);
		globalThis.receiver2 = { a: 1, b: 2 };
		Object.setPrototypeOf(globalThis.receiver2, ns2);
		const b = forInKeys(globalThis.receiver2);
		globalThis.receiver3 = { 0: 1, m3: 2, b: 3 };
		Object.setPrototypeOf(globalThis.receiver3, Object.create(ns3));
		const c = forInKeys(globalThis.receiver3);
		out = [a, b, c];
	`, "main")
	if err == nil {
		err = iso.DrainMicrotasks(ctx)
	}
	if err == nil {
		if s, v := PromiseResult(p); s != value.PromiseFulfilled {
			err = errors.New("not fulfilled: " + v.ToString())
		}
	}
	v, _ := iso.GetGlobal("out")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := v.ToString(), "own,addedDuringEval,m1,a,m2,0,m3"; got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestDeferredStackOverflow(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	iso.ModuleHost = sources{"deferred": ""}
	ctx := context.Background()
	_, _ = iso.Eval(ctx, "var out = null")
	p, err := iso.EvalModule(ctx, `
		import defer * as ns from 'deferred';
		function recurse() {
		  try { recurse(); } catch (e) {}
		  Object.defineProperty(ns, 'x', { value: 1 });
		}
		try { recurse(); out = 'no throw'; } catch (e) { out = e.name; }
	`, "main")
	if err == nil {
		err = iso.DrainMicrotasks(ctx)
	}
	if err == nil {
		if s, v := PromiseResult(p); s != value.PromiseFulfilled {
			err = errors.New("not fulfilled: " + v.ToString())
		}
	}
	v, _ := iso.GetGlobal("out")
	if err != nil {
		t.Fatal(err)
	}
	if got := v.ToString(); got != "RangeError" {
		t.Fatalf("got %s", got)
	}
}

func (s sources) CheckAttribute(key, _ string) error {
	if key != "type" {
		return errors.New("bad attribute " + key)
	}
	return nil
}
