package v8

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
)

func largeTestScript(tag string) string {
	var b strings.Builder
	b.WriteString("var total = 0;\n")
	b.WriteString("function compute(x) { return x * 3 + 7; }\n")
	// Pad past DefaultScriptCacheMinEntry (4 KiB) with realistic functions.
	for i := 0; i < 120; i++ {
		fmt.Fprintf(&b, "function fn_%s_%d(a, b) { return (a + b + %d) ^ %d; }\n", tag, i, i, i*7)
	}
	b.WriteString("for (var i = 0; i < 10; i++) total += compute(i);\n")
	b.WriteString("total + fn_" + tag + "_42(10, 20);\n")
	return b.String()
}

func TestScriptCacheHitAndParity(t *testing.T) {
	ctx := context.Background()
	src := largeTestScript("alpha")
	if len(src) < DefaultScriptCacheMinEntry {
		t.Fatalf("test script too small: %d < %d", len(src), DefaultScriptCacheMinEntry)
	}

	// Baseline without cache.
	plain := NewIsolate(DefaultTierConfig())
	wantVal, err := plain.EvalAt(ctx, src, "bundle.js", 2, 4)
	if err != nil {
		t.Fatalf("uncached eval: %v", err)
	}

	cache := NewScriptCache(0)

	// First isolate: cache miss, populates cache.
	iso1 := NewIsolate(DefaultTierConfig())
	iso1.ScriptCache = cache
	v1, err := iso1.EvalAt(ctx, src, "bundle.js", 2, 4)
	if err != nil {
		t.Fatalf("first cached eval: %v", err)
	}
	if v1.ToString() != wantVal.ToString() {
		t.Fatalf("first eval = %s, want %s", v1.ToString(), wantVal.ToString())
	}
	st := cache.Stats()
	if st.Misses != 1 || st.Hits != 0 || st.Entries != 1 {
		t.Fatalf("after first eval stats = %+v, want misses=1 hits=0 entries=1", st)
	}

	// Second isolate: cache hit, skips parse/compile.
	iso2 := NewIsolate(DefaultTierConfig())
	iso2.ScriptCache = cache
	v2, err := iso2.EvalAt(ctx, src, "bundle.js", 2, 4)
	if err != nil {
		t.Fatalf("second cached eval: %v", err)
	}
	if v2.ToString() != wantVal.ToString() {
		t.Fatalf("second eval = %s, want %s", v2.ToString(), wantVal.ToString())
	}
	st = cache.Stats()
	if st.Misses != 1 || st.Hits != 1 || st.Entries != 1 {
		t.Fatalf("after second eval stats = %+v, want misses=1 hits=1 entries=1", st)
	}

	// Syntax errors must not be cached and must preserve line/col offsets.
	badSrc := strings.Repeat("var ok = 1;\n", 400) + "function ("
	_, err = iso2.EvalAt(ctx, badSrc, "bad.js", 10, 0)
	if err == nil {
		t.Fatal("expected syntax error")
	}
	if st := cache.Stats(); st.Entries != 1 {
		t.Fatalf("syntax error should not be cached: entries = %d", st.Entries)
	}
}

func TestScriptCacheConcurrentAndLRU(t *testing.T) {
	ctx := context.Background()
	srcA := largeTestScript("a")
	srcB := largeTestScript("b")
	srcC := largeTestScript("c")

	// Budget holds 2 of the 3 scripts so inserting the 3rd evicts the LRU.
	budget := int64(len(srcA)+len(srcB)) + 64
	cache := NewScriptCache(budget)

	// Run concurrently across 8 isolates on srcA to stress ignition.Shared.Copy()
	// and lazy sub-function compilation under -race.
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			iso := NewIsolate(DefaultTierConfig())
			iso.ScriptCache = cache
			v, err := iso.EvalNamed(ctx, srcA, "a.js")
			if err != nil {
				errs <- fmt.Errorf("goroutine %d: %w", id, err)
				return
			}
			if v.ToString() == "" {
				errs <- fmt.Errorf("goroutine %d: empty result", id)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	// Insert srcB and srcC; LRU must evict srcA so total bytes stay within budget.
	iso := NewIsolate(DefaultTierConfig())
	iso.ScriptCache = cache
	if _, err := iso.EvalNamed(ctx, srcB, "b.js"); err != nil {
		t.Fatalf("eval B: %v", err)
	}
	if _, err := iso.EvalNamed(ctx, srcC, "c.js"); err != nil {
		t.Fatalf("eval C: %v", err)
	}
	st := cache.Stats()
	if st.Bytes > budget {
		t.Fatalf("cache bytes %d exceeded budget %d", st.Bytes, budget)
	}
	if st.Entries != 2 {
		t.Fatalf("entries = %d, want 2 after LRU eviction", st.Entries)
	}
}

// Coverage counts the blocks of a module as if the cache weren't there, and what it
// compiles for that doesn't get in there.
func TestScriptCacheModuleCoverage(t *testing.T) {
	src := "/*" + strings.Repeat("-", DefaultScriptCacheMinEntry) + `*/
		export function f(x) { if (x) { return 1; } else { return 2; } }
		for (let i = 0; i < 3; i++) f(true);`
	run := func(cache *ScriptCache, cover bool) (all []ScriptCoverage) {
		iso := NewIsolate(DefaultTierConfig())
		iso.ScriptCache = cache
		if cover {
			iso.StartCoverage(true, true, nil)
			defer iso.StopCoverage()
		}
		if _, err := iso.EvalModule(context.Background(), src, "test:main"); err != nil {
			t.Fatal(err)
		}
		all, _ = iso.Coverage()
		return all
	}
	text := func(all []ScriptCoverage) (s string) {
		for _, c := range all {
			s += fmt.Sprintf("%+v\n", c.Functions)
		}
		return s
	}
	want := text(run(nil, true))
	if !strings.Contains(want, "Blocks:[{") {
		t.Fatal("no blocks without the cache:", want)
	}
	cache := NewScriptCache(0)
	if run(cache, true); cache.Stats().Entries != 0 {
		t.Error("a module with counters is in the cache")
	}
	run(cache, false)
	if n := cache.Stats().Entries; n != 1 {
		t.Fatalf("%d modules in the cache", n)
	}
	if got := text(run(cache, true)); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// Isolates that run the same modules, also at once, each have their own variables.
func TestScriptCacheModules(t *testing.T) {
	pad := "/*" + strings.Repeat("-", DefaultScriptCacheMinEntry) + "*/\n"
	lib := sources{
		"main": pad + `import {next, seen as was} from "count"; import * as all from "count";
			function twice() { return next() + next(); }
			export default class { static #n = twice(); static get n() { return this.#n; } }
			globalThis.out = [was, twice(), all.seen, typeof later, Object.keys(all), (s => s.raw[0])` + "`a\\n`" + `].join();
			var later = await 1; out += later;`,
		"count": pad + `export let seen = 0; export function next() { return ++seen; }`,
	}
	cache := NewScriptCache(0)
	run := func(cache *ScriptCache) string {
		iso := NewIsolate(DefaultTierConfig())
		iso.ScriptCache, iso.ModuleHost = cache, lib
		ctx := context.Background()
		if _, err := iso.EvalModule(ctx, lib["main"], "test:main"); err != nil {
			return err.Error()
		}
		iso.DrainMicrotasks(ctx)
		v, err := iso.Eval(ctx, "out")
		if err != nil {
			return err.Error()
		}
		return v.ToString()
	}
	want := run(nil)
	if !strings.HasSuffix(want, "a\\n1") {
		t.Fatal("without the cache:", want)
	}
	var all sync.WaitGroup
	for range 4 {
		all.Go(func() {
			for range 5 {
				if got := run(cache); got != want {
					t.Errorf("%s, want %s", got, want)
				}
			}
		})
	}
	all.Wait()
	if s := cache.Stats(); s.Entries != 2 || s.Hits < 32 {
		t.Errorf("the cache has %+v", s)
	}
}
