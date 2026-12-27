package content

import "testing"

// A page wider than its window, scrolled to the right: what is fixed to the window stays
// there for the eye, for scripts and for the mouse. The numbers are Chromium 162's.
func TestScrolledAcross(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://wide.test/", `<!doctype html><body style="margin:0"><div id=w style="width:3000px;height:2000px"></div>
<div id=f style="position:fixed;left:20px;top:10px;width:100px;height:30px"></div>
<div id=r style="position:fixed;right:20px;bottom:10px;width:50px;height:30px;transform:rotate(10deg)"></div>
<script>
const q=e=>{const r=document.getElementById(e).getBoundingClientRect();return [r.x,r.y,r.width].map(v=>Math.round(v*100)/100).join()};
function now(){return [scrollX,scrollY,document.scrollingElement.scrollWidth,document.scrollingElement.scrollHeight,q("w"),q("f"),q("r"),document.elementFromPoint(30,20)?.id,document.elementFromPoint(500,300)?.id].join(" ")}
</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.SetViewport(782, 804)
	p.LayoutBox(782, nil)
	most := func(want float64, may bool) {
		t.Helper()
		if got, hand := p.Across(); got != want || hand != may {
			t.Errorf("it scrolls %v to the right, by hand %v; want %v, %v", got, hand, want, may)
		}
	}
	most(2218, true)
	for _, c := range [][2]string{
		{`scrollTo(700,300),now()`, "700 300 3000 2000 -700,-300,3000 20,10,100 709.78,759.89,54.45 f w"},
		{`scrollTo(9000,0),now()`, "2218 0 3000 2000 -2218,0,3000 20,10,100 709.78,759.89,54.45 f w"},
		// A layout again, of all and of a part.
		{`document.body.style.paddingTop="1px",document.body.style.paddingTop="",document.getElementById("f").style.width="101px",now()`, "2218 0 3000 2000 -2218,0,3000 20,10,101 709.78,759.89,54.45 f w"},
		{`scrollTo(0,0),now()`, "0 0 3000 2000 0,0,3000 20,10,101 709.78,759.89,54.45 f w"},
		{`document.body.style.overflowX="hidden",scrollTo(400,0),now()`, "400 0 3000 2000 -400,0,3000 20,10,101 709.78,759.89,54.45 f w"},
	} {
		if got, _, err := p.Runtime.EvalText("("+c[0]+")", "t"); err != nil || got != c[1] {
			t.Errorf("%s:\n got %s %v\nwant %s", c[0], got, err, c[1])
		}
		p.LayoutBox(782, nil)
	}
	most(2218, false)
	if _, _, err := p.Runtime.EvalText(`document.getElementById("w").style.width="50px"`, "t"); err != nil {
		t.Fatal(err)
	}
	p.LayoutBox(782, nil)
	most(0, false)
}
