package v8

import (
	"context"
	"testing"
)

// Cases that test262 found and Chrome gets right.
func TestSmallDifferences(t *testing.T) {
	for _, c := range [][2]string{
		{`const log = []; const p = new Proxy([1], { get(t, k) { log.push(String(k)); return t[k] } });
		  const it = [][Symbol.iterator].call(p); it.next(); log.join()`, "length,0"},
		{`Object.defineProperty(Array.prototype, "3", { set() { throw 7 }, configurable: true });
		  let r; try { [1, 2, 3].splice(0, 0, 9); r = "no" } catch (e) { r = e } delete Array.prototype[3]; r`, "7"},
		{`let a; try { Function("a = 1", "let a"); a = "ok" } catch (e) { a = e.name } a`, "SyntaxError"},
		{`Function("a = 1", "var a; return a")()`, "1"},
		{`const big = "a".repeat(1 << 20); let q; try { big.replace(/(a+)/, "$1".repeat(1 << 12)); q = "ok" } catch (e) { q = e.name } q`, "RangeError"},
		{`const re = /a/; re[Symbol.split]("abba", { valueOf() { re.compile("b"); return -1 } }).join()`, ",bb,"},
		{`{ let seen = 0; const re = /./; re[Symbol.split]("abc", { valueOf() { Object.defineProperty(re, "unicode", { get() { seen++ } }); return 2 } }).length + "," + seen }`, "2,0"},
		{`/\p{Script=Unknown}/u.test("\u0378") + "," + /\p{Script=Zzzz}/u.test("a")`, "true,false"},
		{`/\p{Script=Latin}/u.test("a") + "," + /\p{scx=Greek}/u.test("a")`, "true,false"},
	} {
		v, err := NewIsolate(DefaultTierConfig()).Eval(context.Background(), c[0])
		if err != nil || v.ToString() != c[1] {
			t.Errorf("%s\n got %s, %v; want %s", c[0], v.ToString(), err, c[1])
		}
	}
}
