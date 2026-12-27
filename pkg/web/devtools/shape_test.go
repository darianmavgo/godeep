package devtools

import (
	"strings"
	"testing"
)

// The shapes that text goes around, as Chromium has them in the model of a box
// and in its highlight.
func TestShapesOfFloats(t *testing.T) {
	var ask []string
	for _, id := range []string{"circle", "ellipse", "inset", "round", "polygon", "margin", "plain", "content", "oval", "right", "tb", "none", "flow"} {
		ask = append(ask, `DOM.getBoxModel {"nodeId":"$#`+id+`"}`, `Overlay.getHighlightObjectForTest {"nodeId":"$#`+id+`"}`)
	}
	stylesLike(t, "shapes", map[string]string{"/": `<!doctype html><title>t</title><style>
body { margin: 0; width: 700px; font: 16px/20px Arial }
section { height: 160px; position: relative }
section > div { float: left; width: 100px; height: 80px }
#circle { shape-outside: circle(40px at 50px 40px); shape-margin: 7px; margin: 10px }
#ellipse { shape-outside: ellipse(closest-side farthest-side at 30% 40%); padding: 5px; border: 3px solid }
#inset { shape-outside: inset(10px 5px 20% 12px) }
#round { shape-outside: inset(5px round 10px 20px / 8px); shape-margin: 4px }
#polygon { shape-outside: polygon(0 0, 100% 10px, 60px 80px, 10.5px 70.25px); shape-margin: 5px }
#margin { shape-outside: margin-box; margin: 5px 15px 25px 35px; border-radius: 30px }
#plain { shape-outside: border-box; shape-margin: 6px; margin: 12px }
#content { shape-outside: content-box; padding: 10px; border: 2px solid; border-radius: 40px 0 20px 30px }
#oval { shape-outside: margin-box; margin: 4px; border-radius: 50% }
#right { float: right; shape-outside: circle(50%) }
#tb { shape-outside: circle(30px) padding-box; border: 4px solid; transform: scale(1.5) translate(20px, 10px) }
#none { shape-outside: none }
#flow { float: none; shape-outside: circle(50%) }
</style>
<section><div id=circle></div>x</section><section><div id=ellipse></div><div id=inset></div>x</section><section><div id=round></div><div id=polygon></div>x</section>
<section><div id=margin></div><div id=plain></div>x</section><section><div id=content></div><div id=oval></div><div id=right></div>x</section>
<section><div id=tb></div><div id=none></div>x</section><section><div id=flow></div></section>`}, append([]string{`DOM.enable`, `Overlay.enable`}, ask...)...)
}

// Where lines beside such shapes begin, in Chromium too.
func TestLinesBesideShapes(t *testing.T) {
	words := strings.Repeat("oo ", 300)
	page := `<!doctype html><title>t</title><style>body { margin: 0 } div { width: 400px; height: 130px; font: 10px/10px Arial; overflow: hidden } i { float: left; width: 100px; height: 100px }</style>`
	for _, st := range []string{
		"shape-outside: inset(10px round 10px / 50px)", "shape-outside: inset(0 round 60px 40px 20px 0 / 30px 20%)", "shape-outside: circle(farthest-side at 30% 40%)",
		"shape-outside: circle(closest-corner at 30% 40%)", "shape-outside: circle(farthest-corner at 20px 20px)", "shape-outside: circle(farthest-side at 80% 50%)", "shape-outside: ellipse(farthest-side closest-side at 30% 40%)",
		"shape-outside: ellipse(closest-corner at 30% 40%)", "shape-outside: content-box; border-radius: 50px; padding: 10px", "shape-outside: margin-box; border-radius: 40px; margin: 10px",
		"shape-outside: padding-box; border: 12px solid; border-radius: 0 50%", "shape-outside: border-box; border-radius: 0 40px; shape-margin: 8px; margin: 8px",
	} {
		page += `<div><i style="` + st + `"></i>` + words + `</div>`
	}
	stylesLike(t, "shapelines", map[string]string{"/": page + `<p id=d></p>`},
		`run document.title = ["circle(closest-corner)", "circle(farthest-corner)", "ellipse(closest-corner)", "ellipse(farthest-side closest-side)"].map((v) => CSS.supports("shape-outside", v) + " " + CSS.supports("clip-path", v)) + " " + [...document.querySelectorAll("div")].map((d) => { const r = document.createRange(); r.selectNodeContents(d.lastChild); return [...r.getClientRects()].slice(0, 11).map((q) => Math.round(q.left)).join() }).join(" | ")`,
		`DOM.enable`, `DOM.getOuterHTML {"nodeId":"$title"}`)
}
