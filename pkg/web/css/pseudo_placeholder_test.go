package css

import (
	"image/color"
	"testing"

	"godeep/pkg/web/dom"
)

func TestPlaceholderColor(t *testing.T) {
	doc, err := dom.ParseString(`<input id="a" placeholder="x"><input id="b" placeholder="x"><p id="c">x</p>`)
	if err != nil {
		t.Fatal(err)
	}
	order := 0
	st := NewRuleSet(Parse(`#a::placeholder{color:#5f6368} p::placeholder{color:red} input{color:#000}`, OriginAuthor, &order)).Apply(doc)
	if p := st[doc.ByID("a")].Placeholder; p == nil || p.Color != (color.NRGBA{0x5f, 0x63, 0x68, 0xff}) {
		t.Errorf("#a: %+v", p)
	}
	if st[doc.ByID("b")].Placeholder != nil || st[doc.ByID("c")].Placeholder != nil {
		t.Error("a placeholder style without a rule for it")
	}
}
