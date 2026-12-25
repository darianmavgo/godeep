package content

import "testing"

// TestContainStretched: a column that is as big as if it were empty, but as high as
// its row, with another in it.
func TestContainStretched(t *testing.T) {
	p := loadHTML(t, `<!DOCTYPE html><style>body{margin:0}.v,.h{display:flex;position:relative}.v{flex-direction:column}.c{contain:layout size style}</style>
<div class=h style="height:300px"><div class="v c" style="flex:0 0 100px"><div class=v id=in style="flex:auto;overflow:hidden">
<div class="v c" id=big style="flex:auto"><div style="height:300px"></div></div><div class="v c" id=low style="flex:none;flex-basis:80px"></div></div></div></div><script>1</script>`)
	defer p.Close()
	evals(t, p, [][2]string{{`["in", "big", "low"].map(i => document.getElementById(i).offsetHeight).join(" ")`, "300 220 80"}})
}

// The answers are Chrome's, but for m and l, which are off the screen: there
// content-visibility: auto still counts what is in it.
func TestContain(t *testing.T) {
	p := loadHTML(t, `
<!DOCTYPE html><style>body{margin:0;font:16px/20px Arial}.b{width:200px;margin:0 0 10px;background:#ccc}</style>
<div class=b id=a style="contain:paint"><div id=a1 style="position:absolute;top:5px;left:5px">x</div><div id=a2 style="position:fixed;top:7px;left:5px">y</div><div id=a3 style="margin:15px 0;height:20px">m</div></div>
<div class=b id=b style="contain:layout"><div id=b1 style="position:absolute;top:5px;left:5px">x</div><div id=b2 style="position:fixed;top:7px;left:5px">y</div><div id=b3 style="margin:15px 0;height:20px">m</div></div>
<div class=b id=c style="contain:size;border:2px solid"><div style="height:50px">s</div></div>
<div class=b id=d style="contain:strict"><div style="height:50px">s</div></div>
<div class=b id=e style="contain:content"><div id=e1 style="float:left;height:50px">f</div></div>
<div class=b id=f style="contain:size;contain-intrinsic-size:80px 40px;display:inline-block;width:auto"><div style="height:50px">s</div></div>
<div class=b id=g style="contain:inline-size;display:inline-block;width:auto">hello world</div>
<div class=b id=h style="content-visibility:hidden"><div id=h1 style="height:50px">s</div></div>
<div class=b id=i style="content-visibility:auto"><div id=i1 style="position:absolute;top:3px;height:50px">s</div>t</div>
<div class=b style="position:relative"><span id=j style="contain:paint">inline<i id=j1 style="position:absolute;top:0;left:0">q</i></span></div>
<div class=b id=k style="content-visibility:auto;contain-intrinsic-size:auto 500px;"><div id=k1 style="height:50px">s</div></div>
<div class=b id=n style="display:flow-root">base <span id=n1 style="display:inline-block;contain:layout">a<br>b</span></div>
<script>const n=v=>+v.toFixed(1), at=i=>{const e=document.getElementById(i),r=e.getBoundingClientRect(),c=getComputedStyle(e);return [r.x,r.y+scrollY,r.width,r.height].map(n).join(" ")+" | "+c.contain+" | "+c.contentVisibility+" | "+c.containIntrinsicSize};
const set=s=>{const d=document.createElement("i");d.style.cssText=s;return d.style.cssText}</script>`)
	defer p.Close()
	evals(t, p, [][2]string{
		{`at("a")`, "0 0 200 50 | paint | visible | none"},
		{`at("a1")`, "5 5 8 20 | none | visible | none"},
		{`at("a2")`, "5 7 8 20 | none | visible | none"},
		{`at("a3")`, "0 15 200 20 | none | visible | none"},
		{`at("b")`, "0 60 200 50 | layout | visible | none"},
		{`at("b1")`, "5 65 8 20 | none | visible | none"},
		{`at("b2")`, "5 67 8 20 | none | visible | none"},
		{`at("c")`, "0 120 204 4 | size | visible | none"},
		{`at("d")`, "0 134 200 0 | strict | visible | none"},
		{`at("e")`, "0 144 200 50 | content | visible | none"},
		{`at("f")`, "0 224 80 40 | size | visible | 80px 40px"},
		{`at("g").split(" ").slice(2).filter((v, i) => i != 1).join(" ")`, "0 | inline-size | visible | none"},
		{`at("h")`, "0 274 200 0 | none | hidden | none"},
		{`at("h1")`, "0 274 200 50 | none | visible | none"},
		{`at("i")`, "0 284 200 20 | none | auto | auto none"},
		{`at("i1")`, "0 287 8 50 | none | visible | none"},
		{`at("k")`, "0 344 200 50 | none | auto | auto 500px"},
		{`["contain:layout paint style","contain:size layout paint style","contain:none paint","contain:inline-size layout","contain:size inline-size","contain:STRICT","content-visibility:foo","contain-intrinsic-width:none"].map(set).join("|")`,
			"contain: layout style paint;|contain: size layout style paint;||contain: inline-size layout;||contain: strict;||contain-intrinsic-width: none;"},
	})
}
