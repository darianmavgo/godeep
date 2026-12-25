package content

import "testing"

// Values of another page's scripts keep their kind when they are copied or go
// into the history, as in Chromium 162.
func TestCloneFromAnotherFrame(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body>`)
	evals(t, p, [][2]string{
		{`var f = document.createElement("iframe"); document.body.append(f); var w = f.contentWindow; var c = structuredClone({d: new w.Date(5), m: new w.Map([[1, {a: 2}]]), r: new w.RegExp("a", "g"), u: new w.Uint8Array([7]), l: [new w.Date(6)]}); [c.d instanceof Date, +c.d, c.m.get(1).a, String(c.r), c.u[0], +c.l[0]].join()`, "true,5,2,/a/g,7,6"},
		{`w.history.pushState({d: new Date(5)}, ""); w.history.state.d instanceof w.Date && +w.history.state.d`, "5"},
		{`try { structuredClone(new w.Map([[1, w.alert]])) } catch (e) { e.name + (e instanceof DOMException) }`, "DataCloneErrortrue"},
		{`var d = new w.Date(1); c = structuredClone([d, d]); c[0] === c[1]`, "true"},
	})
}
