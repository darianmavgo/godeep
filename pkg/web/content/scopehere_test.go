package content

import (
	"os"
	"testing"
)

// Which elements are the roots of a @scope that names none. The answers are
// Chromium 162's: the elements where a property is other than on the parent.
func TestScopeHere(t *testing.T) {
	page, err := os.ReadFile("testdata/scopehere.html")
	if err != nil {
		t.Fatal(err)
	}
	const want = `in: b=yes f=yes h.b=yes h.e=yes h.z=yes h.q=yes j.b=two j.e=two j.z=two j.q=two
root: a=yes h=yes j=two
kid: b=yes h.b=yes h.q=yes j.b=two j.q=two
lim: 
bare: b=yes d=yes f=yes
nested: f=yes
rel: b=yes d=yes
far: h.b=yes h.e=yes h.z=yes h.q=yes j.b=two j.e=two j.z=two j.q=two
in2: h.e=yes j.e=two
root2: h.w=yes j.w=two
made: j.b=yes j.e=yes j.z=yes j.q=yes
maderoot: j=yes
moved
in: d=yes h.b=yes h.e=yes h.z=yes h.q=yes j.b=two j.e=two j.z=two j.q=two
root: c=yes h=yes j=two
bare: d=yes`
	p := loadHTML(t, string(page))
	if got := eval(t, p, `o.textContent`); got != want {
		t.Errorf("got\n%s", got)
	}
}
