package css

import (
	"testing"

	"godeep/pkg/web/dom"
)

// What a tree says of an element in its slot (::slotted) counts before what the element's
// own tree says of it (:host), whatever is the more specific, and the other way round for
// what is important. The wanted values are Chromium's.
func TestSlottedBeforeHost(t *testing.T) {
	doc, err := dom.ParseString(`<!doctype html><x-o><template shadowrootmode=open><style>::slotted(x-n){display:none;color:red !important;top:1px}</style><slot></slot></template><x-n><template shadowrootmode=open><style>:host{display:inline-flex;color:blue !important;left:2px}:host(x-n){top:3px}</style><slot></slot></template>x</x-n></x-o>`)
	if err != nil {
		t.Fatal(err)
	}
	doc.AttachShadowRoots()
	s := NewStyler(NewRuleSet(nil))
	s.Update(doc)
	var n *dom.Node
	doc.Walk(func(e *dom.Node) {
		if e.Tag == "x-n" {
			n = e
		}
	})
	st := s.Styles[n]
	if st.Display != "none" || st.Color.B != 255 || st.Color.R != 0 || st.Top.Value != 1 || st.Left.Value != 2 {
		t.Errorf("display %s, color %v, top %v, left %v", st.Display, st.Color, st.Top, st.Left)
	}
}
