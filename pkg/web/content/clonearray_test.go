package content

import "testing"

// An array of as many properties as it is long may still have holes.
func TestCloneArrayWithHoles(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://a.test/", "<body>", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const js = `[[1,,3], Object.assign([,1], {y: 1}), Object.assign([1,2], {x: 5}), [,]].map((a) => { const b = structuredClone(a); return Object.keys(b) + "/" + b.length }).join(" ")`
	if got, err := p.EvalV8(t.Context(), js); err != nil || got != "0,2/3 1,y/2 0,1,x/2 /1" {
		t.Errorf("%v %v", got, err)
	}
}
