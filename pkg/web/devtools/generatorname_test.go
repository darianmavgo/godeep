package devtools

import "testing"

// A generator is described by the name of its function. The answers are those of
// Chromium 162.
func TestGeneratorNames(t *testing.T) {
	p := newProbe(t, "")
	for x, want := range map[string]string{
		`(function* gen(){})()`:                                         "gen",
		`(function*(){})()`:                                             "Generator",
		`(async function* ag(){})()`:                                    "ag",
		`(async function*(){})()`:                                       "AsyncGenerator",
		`({*m(){}}).m()`:                                                "m",
		`(() => { const k = function*(){}; return k() })()`:             "k",
		`(() => { function* q(){}; q.prototype = {}; return q() })()`:   "q",
		`(() => { function* q(){}; q.prototype = null; return q() })()`: "q",
		`(() => { function* q(){}; Object.defineProperty(q,'name',{value:'zz'}); return q() })()`: "zz",
		`(() => { function* q(){}; return Object.setPrototypeOf(q(), null) })()`:                  "q",
		`(() => { function* q(){}; return q.prototype })()`:                                       "Generator",
		`(() => { function* q(){}; return Object.create(q()) })()`:                                "Generator",
		`Object.getPrototypeOf(function*(){})`:                                                    "GeneratorFunction",
		`new (class A { *[Symbol.iterator](){} })()[Symbol.iterator]()`:                           "[Symbol.iterator]",
		`(() => { function* q(){ yield 1 }; const g = q(); g.next(); g.next(); return g })()`:     "q",
	} {
		v := p.eval(x, `,"generatePreview":true`)
		if at(v, "result.className") != want || at(v, "result.description") != want || at(v, "result.preview.description") != want {
			t.Errorf("%s: %v, %v, %v, want %s", x, at(v, "result.className"), at(v, "result.description"), at(v, "result.preview.description"), want)
		}
	}
}
