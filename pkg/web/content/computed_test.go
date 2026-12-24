package content

import (
	"context"
	"testing"
)

// The answers here are what Chromium gives for the same page.
func TestComputedStyleOfEverything(t *testing.T) {
	const page = `<!doctype html><style>
:root{--c:#0a0;--d:3s} body{margin:8px}
@layer low, high;
@layer high{#a{scroll-behavior:smooth;hyphens:auto !important}}
@layer low{#a{scroll-behavior:auto;hyphens:none !important}}
#a{cursor:url(x.png) 2 3,GRAB;touch-action:pan-x pan-y;scroll-padding:1em 2px;scrollbar-color:red blue}
#b{column-rule:2px dotted var(--c);scroll-margin:0 1em 2em;page-break-after:always;touch-action:nope;hyphens:bogus;cursor:inherit}
@media (min-width:5000px){#b{resize:horizontal}} @media (min-width:500px){#b{text-align-last:right}}
#c{background:url(a.png) right 10px bottom 5px/50% auto repeat-x,linear-gradient(to right,red,blue) center/contain;box-shadow:inset 1px 2px 3px 4px #123,0 0 1em currentColor;color:navy;text-emphasis:filled red}
#d{direction:rtl;border-inline-start:2px solid lime;border-start-end-radius:5px;position:relative;inset-inline-start:4px;width:200px}
#e{display:grid;grid-gap:3px 4px;grid-template-columns:repeat(2,1fr);width:104px;-webkit-box-shadow:1px 1px 1px red;-webkit-justify-content:center}
#f{tab-size:4;line-break:anywhere;all:unset} #g{translate:10px 1em;rotate:45deg;clip-path:polygon(0 0,100% 0,50% 1em)}
#h{position:absolute;left:20px;top:30px;width:50px;height:20px;color:rgba(255,0,0,0)}
</style><div id=a>x<div id=b>y</div></div><div id=c>c</div><div id=d>d</div><div id=e><i>1</i><i>2</i><i>3</i></div><div id=f>f</div><div id=g>g</div><div id=h></div><a id=i href=x>i</a>`
	p, err := LoadHTMLWithOptions(context.Background(), "https://a.test/", page, Options{ViewportWidth: 1000, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	ask := func(js, want string) {
		t.Helper()
		if got, err := p.EvalV8(context.Background(), js); err != nil || got != want {
			t.Errorf("%s = %q, %v, want %q", js, got, err, want)
		}
	}
	for _, c := range [][3]string{
		{"a", "scroll-behavior", "smooth"}, {"a", "hyphens", "none"}, {"b", "hyphens", "none"},
		{"a", "cursor", `url("https://a.test/x.png") 2 3, grab`}, {"b", "cursor", `url("https://a.test/x.png") 2 3, grab`},
		{"a", "touch-action", "pan-x pan-y"}, {"b", "touch-action", "auto"}, {"a", "scroll-padding-left", "2px"},
		{"b", "scrollbar-color", "rgb(255, 0, 0) rgb(0, 0, 255)"}, {"b", "scroll-margin-top", "0px"}, {"b", "scroll-margin-block-end", "32px"},
		{"b", "column-rule-width", "2px"}, {"b", "column-rule-style", "dotted"}, {"b", "column-rule-color", "rgb(0, 170, 0)"},
		{"b", "break-after", "page"}, {"b", "resize", "none"}, {"b", "text-align-last", "right"},
		{"c", "background-position", "calc(100% - 10px) calc(100% - 5px), 50% 50%"}, {"c", "background-size", "50% auto, contain"},
		{"c", "background-clip", "border-box, border-box"}, {"c", "text-emphasis-style", "dot"},
		{"c", "box-shadow", "rgb(17, 34, 51) 1px 2px 3px 4px inset, rgb(0, 0, 128) 0px 0px 16px 0px"},
		{"d", "border-right-width", "2px"}, {"d", "border-left-width", "0px"}, {"d", "border-inline-start-color", "rgb(0, 255, 0)"},
		{"d", "border-top-left-radius", "5px"}, {"d", "right", "4px"}, {"d", "left", "-4px"},
		{"e", "grid-template-columns", "50px 50px"}, {"e", "column-gap", "4px"}, {"e", "justify-content", "center"},
		{"e", "box-shadow", "rgb(255, 0, 0) 1px 1px 1px 0px"}, {"f", "line-break", "auto"}, {"f", "tab-size", "8"},
		{"g", "transform", "none"}, {"g", "rotate", "45deg"}, {"g", "clip-path", "polygon(0px 0px, 100% 0px, 50% 16px)"},
		{"h", "right", "930px"}, {"h", "bottom", "550px"}, {"h", "color", "rgba(255, 0, 0, 0)"}, {"h", "row-gap", "normal"},
		{"i", "cursor", "pointer"}, {"i", "perspective-origin", "0px 0px"}, {"a", "nonsense", ""},
	} {
		ask("getComputedStyle(document.getElementById('"+c[0]+"')).getPropertyValue('"+c[1]+"')", c[2])
	}
	ask(`(()=>{const s=getComputedStyle(a),l=[...s];return [s.length,l.length,l.at(-2),l.at(-1),s[0],s.item(1),s[l.indexOf('zoom')],s[999],s instanceof CSSStyleDeclaration,'color' in s,s.cssText===''].join()})()`,
		"482,482,--c,--d,accent-color,align-content,zoom,,true,true,true")
	ask(`(()=>{try{getComputedStyle(a).color='red'}catch(e){return e.name}})()`, "NoModificationAllowedError")
	ask(`getComputedStyle(document.createElement('p')).length+getComputedStyle(document.createElement('p')).color`, "0")
}
