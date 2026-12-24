package content

import "testing"

// Text right in a flex box is placed by the align-items and justify-content
// of the box. The align-self and the margins of the box place the box. These
// are the places in Chrome: how far along the free width the text is, in
// percent, and where its middle is.
func TestFlexTextPlace(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.org/", `<!doctype html><style>body{margin:0;font:16px/20px Arial}div{width:300px;height:60px}.r{display:flex}.c{display:flex;flex-direction:column}</style>
<div class=r id=a style="align-items:center;align-self:stretch">Text</div>
<div class=r id=b style="align-items:center;margin:auto">Text</div>
<div class=r id=c style="justify-content:flex-end;margin:0 auto">Text</div>
<div class=r id=d style="align-items:flex-end;align-self:center">Text</div>
<div class=c id=e style="align-items:center;align-self:flex-start">Text</div>
<div class=c id=f style="justify-content:center;margin:auto 0">Text</div>
<div class=c id=g style="align-items:flex-end;margin:0 auto">Text</div>`, Options{ViewportWidth: 400})
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.EvalConsole(`[..."abcdefg"].map(i=>{const e=document.getElementById(i),r=document.createRange();r.selectNodeContents(e);const x=e.getBoundingClientRect(),y=r.getBoundingClientRect();return i+" "+Math.round((y.left-x.left)/(300-y.width)*100)+" "+Math.round(y.top+y.height/2-x.top)}).join("; ")`)
	if want := `"a 0 30; b 0 30; c 100 10; d 0 50; e 50 10; f 0 30; g 100 10"`; err != nil || got != want {
		t.Errorf("got  %s, %v\nwant %s", got, err, want)
	}
}
