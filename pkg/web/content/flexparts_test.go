package content

import "testing"

func placesIn(t *testing.T, html, js, want string) {
	t.Helper()
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.org/", html, Options{ViewportWidth: 400})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := p.EvalConsole(js); err != nil || got != "\""+want+"\"" {
		t.Errorf("got  %s, %v\nwant %s", got, err, want)
	}
}

// Pictures that are part of the page get narrower in a flex row that is too
// small for them, unlike other pictures, and what is in a line of an item may
// be as high as the item gets. The places are those in Chrome.
func TestFlexItemParts(t *testing.T) {
	placesIn(t, `<!doctype html><style>body{margin:0;font:16px/24px Arial}.o{width:12px;display:flex;justify-content:center;align-items:center}svg{width:24px;height:24px;display:inline-block}.i{height:47px;display:flex;align-items:stretch;gap:8px}p{margin:0}.a{display:inline-flex;align-items:center;height:100%}</style>
<div class=o><svg id=a viewBox="0 0 24 24"></svg></div>
<div class=o><svg id=b></svg></div>
<div class=o><svg id=c viewBox="0 0 24 24" width=24 height=24></svg></div>
<div class=o><canvas id=d width=10 height=10 style="width:24px;height:24px"></canvas></div>
<div class=o><div id=e style="width:24px;height:24px"></div></div>
<div class=o><svg id=f viewBox="0 0 24 24" style="height:24px;width:auto"></svg></div>
<div class=o><svg id=f2 viewBox="0 0 24 24" style="flex-shrink:0"></svg></div>
<div class=o><img id=f3 src="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24'/%3E" style="width:24px;height:24px"></div>
<div class=i><div><a class=a><p id=g>Deals</p></a></div><div><span id=h style="display:inline-block;height:100%">x</span></div><div><b><a class=a><p id=j>Deep</p></a></b></div><div style="align-self:center"><a class=a><p id=k>Mid</p></a></div><div style="padding:5px 0"><a class=a><p id=l>Pad</p></a></div></div>
<div style="display:grid;height:60px"><div><a class=a><p id=m>Grid</p></a></div></div>
<div style="display:flex;flex-direction:column;height:80px"><div style="flex:1"><a class=a><p id=n>Col</p></a></div></div>`, `["a","b","c","d","e","f","f2","f3","g","h","j","k","l","m","n"].map(i=>{const e=document.getElementById(i),x=e.getBoundingClientRect(),y=e.closest(".o,.i,[style*=grid],[style*=column]").getBoundingClientRect();return i+" "+[x.left-y.left,x.top-y.top,i<"g"?x.width:0,x.height].map(v=>Math.round(v*2)/2).join(",")}).join("; ")`,
		"a 0,0,12,24; b 0,0,12,24; c 0,0,12,24; d -6,0,24,24; e 0,0,12,24; f 0,0,12,24; f2 -6,0,24,24; f3 -6,0,24,24; g 0,11.5,0,24; h 49,0,0,47; j 65,11.5,0,24; k 112,11.5,0,24; l 146,11.5,0,24; m 0,18,0,24; n 0,28,0,24")
}

// How small such pictures get, as in Chrome.
func TestFlexSVGShrinks(t *testing.T) {
	placesIn(t, `<!doctype html><style>body{margin:0;font:16px/24px Arial}.o{width:60px;height:30px;display:flex;align-items:flex-start}s{flex:0 0 56px}</style>
<div class=o><s></s><svg id=a viewBox="0 0 24 24" width=24 height=24></svg></div>
<div class=o><s></s><svg id=b viewBox="0 0 24 24" style="width:24px;min-width:10px"></svg></div>
<div class=o><s></s><svg id=c width=24 height=24></svg></div>
<div class=o><s></s><svg id=d viewBox="0 0 24 24" style="height:24px"></svg></div>
<div class=o><s></s><svg id=e viewBox="0 0 24 12" style="width:24px"></svg></div>
<div class=o><s></s><svg id=f viewBox="0 0 24 24" style="width:24px;height:24px;padding:3px"></svg></div>
<div class=o><s></s><span><svg id=g viewBox="0 0 24 24" width=24 height=24></svg></span></div>
<div class=o><s></s><svg id=h viewBox="0 0 24 24" width=1em height=1em></svg></div>
<div class=o><s></s><svg id=i viewBox="0 0 24 24" style="flex:1"></svg></div>
<div class=o style="flex-direction:column;height:20px"><s style="flex-basis:16px"></s><svg id=j viewBox="0 0 24 24" width=24 height=24></svg></div>`, `[..."abcdefghij"].map(i=>{const x=document.getElementById(i).getBoundingClientRect();return i+" "+[x.width,x.height].map(v=>Math.round(v*2)/2).join("x")}).join("; ")`,
		"a 4x24; b 10x10; c 4x24; d 4x24; e 4x2; f 6x30; g 24x24; h 4x16; i 4x4; j 24x4")
}

// Only what could scroll gets smaller than what is in it, not what overflow: clip cuts
// off, as it does pictures in Chromium's own style sheet. The sizes are Chromium 162's.
func TestFlexItemsThatClip(t *testing.T) {
	placesIn(t, `<!doctype html><style>body{margin:0;width:400px}.r{display:flex;width:12px}.c{display:flex;flex-direction:column;height:12px}.g{display:grid;width:12px;grid-template-columns:1fr}.h{display:grid;height:12px;grid-template-rows:1fr}i{display:block;width:24px;height:24px}.k{overflow:clip}.s{overflow:hidden}</style>
<div class=r><canvas id=a width=24 height=24></canvas></div>
<div class=r><div id=c class=k><i></i></div></div><div class=c><div id=d class=k><i></i></div></div>
<div class=r><div id=e class=s><i></i></div></div><div class=c><div id=f class=s><i></i></div></div>
<div class=g><div id=g class=k><i></i></div></div><div class=h><div id=h class=k><i></i></div></div>
<div class=g><div id=j class=s><i></i></div></div><div class=h><div id=k class=s><i></i></div></div>`,
		`[..."acdefghjk"].map(i=>{const r=document.getElementById(i).getBoundingClientRect();return i+" "+r.width+"x"+r.height}).join("; ")`,
		"a 24x24; c 24x24; d 400x24; e 12x24; f 400x12; g 24x24; h 400x24; j 12x24; k 400x12")
}
