package content

import "testing"

// Numbers with an exponent count in calc(), as scripts read them back.
func TestLargeNumbersInCalc(t *testing.T) {
	p := pressPage(t, `<div style="width: 300px"><div id=w>x</div></div>`)
	if got := eval(t, p, `w.style.width = "calc(100% + 1000000px)"; const was = w.style.width; w.style.width = was; was + " " + w.getBoundingClientRect().width`); got != "calc(100% + 1e+06px) 1000300" {
		t.Error(got)
	}
}

// What the developer tools hear of as an update of an element's style in Chromium 162.
func TestSeeStyle(t *testing.T) {
	p := pressPage(t, `<style>#b::before { content: "x" }</style><p id=a style="color: red">a</p><p id=b>b</p>`)
	for _, c := range []struct {
		do   string
		a, b bool
	}{
		{`a.style.color = "red"; b.style.color = "black"`, false, true},
		{`a.style.color = "blue"`, true, false},
		{`a.style.width = "50%"; b.style.width = "50%"`, true, true},
		{`a.append("more")`, false, false},
	} {
		p.RefreshStylesIfDue()
		a, _ := p.SeeStyle(p.Doc.ByID("a"), StyleSeen{})
		b, _ := p.SeeStyle(p.Doc.ByID("b"), StyleSeen{})
		eval(t, p, c.do)
		p.RefreshStylesIfDue()
		_, ofA := p.SeeStyle(p.Doc.ByID("a"), a)
		_, ofB := p.SeeStyle(p.Doc.ByID("b"), b)
		if ofA != c.a || ofB != c.b {
			t.Errorf("%s: a %v, b %v, not %v and %v", c.do, ofA, ofB, c.a, c.b)
		}
	}
}

// The browser's own rules that the developer tools show.
func TestBlocksIsolate(t *testing.T) {
	p := pressPage(t, `<div id=d><output id=o>o</output></div><span id=s>s</span>`)
	if got := eval(t, p, `[d, o, s].map(e => getComputedStyle(e).unicodeBidi).join()`); got != "isolate,isolate,normal" {
		t.Error(got)
	}
}

// The sides of a box differ by just its size: the developer tools show 49 for it, not 49.000.
func TestQuadsAreExact(t *testing.T) {
	p := pressPage(t, `<div style="height: 33.337px"></div><div style="height: 0.1px"></div><div id=d style="width: 669.51px; height: 49px; padding: 1.1px; margin-left: 7.3px"></div>`)
	q, ok := p.QuadsOf(p.Doc.ByID("d"))
	if c := q.Content; !ok || c[2]-c[0] != 669.5 || c[5]-c[3] != 49 {
		t.Errorf("%v by %v", c[2]-c[0], c[5]-c[3])
	}
}
