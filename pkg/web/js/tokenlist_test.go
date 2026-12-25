package js

import "testing"

// What Chromium 162 answers.
func TestWordsByNumber(t *testing.T) {
	rt := newStyleRuntime(t)
	got := evalString(t, rt, `(() => {
		const p = document.createElement("p"); p.className = "a b a"; const l = p.classList, out = [l[0], [...l].join(), l.length, l[2] === undefined];
		let each = ""; l.forEach((w, i, of) => each += w + i + (of === l)); out.push(each);
		p.className = "x y z"; out.push(l[2], [...l.entries()].join("|"), Array.from(l).join(), 2 in l);
		l.remove("x"); out.push(l[0], l.length, 2 in l, Object.keys(l).join());
		for (const w of p.classList) out.push(w);
		return out.join(" ");
	})()`)
	if want := "a a,b 2 true a0trueb1true z 0,x|1,y|2,z x,y,z true y 2 false 0,1 y z"; got != want {
		t.Errorf("%v, want %s", got, want)
	}
}
