package v8

import (
	"context"
	"fmt"
	"sync"
	"testing"
)

const sharedSrc = `
	"use strict";
	globalThis.made = (globalThis.made || 0) + 1;
	class Point { #x; static n = 0; constructor(x) { this.#x = x; Point.n++; } get x() { return this.#x; } }
	globalThis.Point = Point;
	globalThis.tag = () => ((s) => s)` + "`a${1}b`" + `;
	globalThis.work = (n) => {
		let sum = 0;
		for (let i = 0; i < n; i++) sum += new Point(i).x % 7;
		const gen = function* () { for (const k of ["a", "b"]) yield k; };
		try { null.x; } catch (e) { return sum + [...gen()].join("") + /b+/.exec("abbc")[0] + e.name; }
	};
	globalThis.never = function () { return () => () => 5; };
`

// Many isolates run one script at once. Each has functions, objects and
// feedback of its own, and all of them do the same as one that compiled it.
func TestSharedScript(t *testing.T) {
	code, err := CompileInternal(sharedSrc, "shared.js")
	if err != nil {
		t.Fatal(err)
	}
	const use = `(() => {
		const t = tag();
		if (made !== 1 || tag() !== t || t.mark) return "not its own: " + made;
		t.raw; Point.prototype.mark = 1;
		const r = work(20000);
		return r + " " + Point.n + " " + Object.keys(Point.prototype) + " " + never()()() + " " + never.toString();
	})()`
	ctx := context.Background()
	alone := NewIsolate(DefaultTierConfig())
	if _, err := alone.EvalInternal(ctx, sharedSrc, "shared.js"); err != nil {
		t.Fatal(err)
	}
	want, err := alone.Eval(ctx, use)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	got := make([]string, 24)
	for i := range got {
		wg.Go(func() {
			iso := NewIsolate(DefaultTierConfig())
			if _, err := iso.RunInternal(ctx, code); err != nil {
				got[i] = err.Error()
				return
			}
			v, err := iso.Eval(ctx, use)
			got[i] = v.ToString()
			if err != nil {
				got[i] = fmt.Sprint(err)
			}
		})
	}
	wg.Wait()
	for i, g := range got {
		if g != want.ToString() {
			t.Errorf("isolate %d:\n%s\nwant\n%s", i, g, want.ToString())
		}
	}
}

func TestCompileInternalError(t *testing.T) {
	if _, err := CompileInternal("let let = 1", "bad.js"); err == nil {
		t.Error("no error")
	}
}
