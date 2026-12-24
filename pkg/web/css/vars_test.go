package css

import (
	"fmt"
	"strings"
	"testing"

	"godeep/pkg/web/dom"
)

// What a custom property is when it needs others, itself, or what isn't
// there. The widths are Chrome's.
func TestVarsOfVars(t *testing.T) {
	doc, err := dom.ParseString(`<!doctype html><style>.p{--a:var(--b,3px);--e:;--l:50px;--n:var(--zz)}.p b{--b:9px}</style><div class=p>` +
		`<b style="width:var(--a)"></b>` +
		`<b style="--l:var(--l,1px);width:var(--l,20px)"></b>` +
		`<b style="--x:var(--y);--y:var(--x);--z:var(--x,8px);width:var(--z)"></b>` +
		`<b style="--x:var(--y,4px);--y:var(--q);width:var(--x)"></b>` +
		`<b style="width:12px;width:var(--n,7px)"></b>` +
		`<b style="--w:var(--e,5px)6px;width:var(--w)"></b>` +
		`<b style="--x:var(--l);--l:33px;width:var(--x)"></b>` +
		`<b style="--l:initial;width:var(--l,2px)"></b></div>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	rules := Parse(UserAgent, OriginUA, &order)
	rules = append(rules, Parse(doc.First("style").TextContent(), OriginAuthor, &order)...)
	styles := NewRuleSet(rules).Apply(doc)
	want := []float64{3, 20, 8, 4, 7, 6, 33, 2}
	i := 0
	for _, n := range doc.First("div").Children {
		if n.Tag != "b" {
			continue
		}
		if got := styles[n].Width; got.Unit != UnitPx || got.Value != want[i] {
			t.Errorf("%s: width %+v, want %vpx", n.Get("style"), got, want[i])
		}
		i++
	}
	if i != len(want) {
		t.Errorf("%d elements, want %d", i, len(want))
	}
}

// Elements that all declare the same many properties share one set of them.
func TestSameVarsAreShared(t *testing.T) {
	var many strings.Builder
	for i := range 40 {
		fmt.Fprintf(&many, "--a%d: var(--b%d, %dpx); --e%d: initial;", i, i, i, i)
	}
	order := 0
	rules := Parse("html { --b3: 7px } * {"+many.String()+"} .own { --b3: 9px } i { width: var(--a3); height: var(--e1, 4px) }", OriginAuthor, &order)
	doc, _ := dom.ParseString("<!DOCTYPE html><body><p><b><i></i></b></p><p class=own><b><i></i></b></p>")
	styles := NewRuleSet(rules).Apply(doc)
	var is []*Style
	doc.Walk(func(n *dom.Node) {
		if n.Tag == "i" {
			is = append(is, styles[n])
		}
	})
	if is[0].Width.Value != 7 || is[1].Width.Value != 9 || is[0].Height.Value != 4 {
		t.Errorf("widths %v and %v, height %v; want 7, 9 and 4", is[0].Width, is[1].Width, is[0].Height)
	}
	if is[0].Vars != styles[doc.First("p")].Vars {
		t.Error("an element with the same properties as its parent has a set of its own")
	}
}
