package content

import (
	"strings"
	"testing"
)

// The Tab key goes through shadow trees and slots in the order of Chromium 162.
func TestTabOrder(t *testing.T) {
	p := pressPage(t, `<button id=b1>1</button><button id=b2 tabindex=2>2</button><button id=b3 tabindex=1>3</button>
<div id=h1><template shadowrootmode=open><button id=s1>s</button><slot name=x></slot><button id=s2 tabindex=1>s</button><slot tabindex=-1></slot></template><button id=l1>no</button><button id=l2 slot=x>l</button><button id=l3 slot=x tabindex=1>l</button><button id=l4 slot=none>n</button></div>
<div id=h2 tabindex=-1><template shadowrootmode=open><button id=s3>s</button></template></div>
<div id=h3 tabindex=0><template shadowrootmode=open><button id=s4>s</button><slot><button id=fb>f</button></slot></template></div>
<div id=h4 tabindex=0><template shadowrootmode=open shadowrootdelegatesfocus><button id=s5>s</button></template></div>
<div id=h5 tabindex=3><template shadowrootmode=open><button id=s6>s</button></template></div>
<button id=v style="visibility:hidden">v</button><div inert><button id=in>i</button></div><button id=d style="display:none">d</button><button id=last>last</button>`)
	want := "b3 b2 h5 s6 b1 s2 s1 l3 l2 h3 s4 fb s5 last"
	var got []string
	eval(t, p, `1`)
	n := keys(p, nil, "Tab")
	for range strings.Fields(want) {
		id := n.Get("id")
		got = append(got, id)
		if at := eval(t, p, `(() => { let a = document.activeElement; while (a.shadowRoot?.activeElement) a = a.shadowRoot.activeElement; return a.id })()`); at != id {
			t.Errorf("the scripts see the focus at %s, not at %s", at, id)
		}
		n = keys(p, n, "Tab")
	}
	if s := strings.Join(got, " "); s != want {
		t.Errorf("Tab goes\n to %s\nnot %s", s, want)
	}
}

// A click on what is shown in a label of a shadow tree is one on its field.
func TestLabelInShadowTree(t *testing.T) {
	p := pressPage(t, `<div id=h><template shadowrootmode=open><input type=checkbox id=c><label for=c><slot></slot></label></template><span id=w>word</span></div><div id=c>other</div>`)
	x, y, w, h, _ := p.Rect(p.Doc.ByID("w"))
	p.Click(x+w/2, y+h/2, nil)
	if got := eval(t, p, `h.shadowRoot.querySelector("input").checked`); got != "true" {
		t.Error("checked:", got)
	}
}
