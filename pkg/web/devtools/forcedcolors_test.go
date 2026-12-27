package devtools

import "testing"

// The computed colors of lines and of -webkit-text-fill-color are left out: Chromium tells them as
// they were, and paints the forced ones.
// What the Rendering tool's "forced-colors: active" does to the colors of a page.
func TestForcedColors(t *testing.T) {
	var steps []string
	look := "run document.title = [...document.querySelectorAll(`[id]`)].map((e) => { const s = getComputedStyle(e), p = [`color`, `backgroundColor`, `borderTopColor`, `borderLeftColor`, `outlineColor`, " +
		"`caretColor`, `fill`, `stroke`, `boxShadow`, `textShadow`, `backgroundImage`, `accentColor`, `colorScheme`, `forcedColorAdjust`]; " +
		"return `|` + e.id + `: ` + p.map((n) => s[n]).join(`; `) }).join(``)"
	for _, media := range []string{
		`{"name":"forced-colors","value":"active"},{"name":"prefers-color-scheme","value":"light"}`,
		`{"name":"forced-colors","value":"active"},{"name":"prefers-color-scheme","value":"dark"}`,
		`{"name":"prefers-color-scheme","value":"light"}`,
	} {
		steps = append(steps, `Emulation.setEmulatedMedia {"features":[`+media+`]}`, look, `DOM.getOuterHTML {"nodeId":"$title"}`)
	}
	stylesLike(t, "forcedcolors", map[string]string{"/": `<!doctype html><html id=html><title></title><style>
body { background: #fff; color: #333 }
#look { color: red; background: rgba(0, 0, 255, .5); border: 1px solid green; outline: 2px solid pink; box-shadow: 0 0 2px red; text-shadow: 1px 1px red; accent-color: red }
#system { color: ButtonText; background: Highlight; border: 1px solid GrayText }
#paired { color: HighlightText; background: red }
#none { forced-color-adjust: none; color: red; background: linear-gradient(red, blue) yellow; border: 1px solid Highlight }
#keep { forced-color-adjust: preserve-parent-color; background: teal }
#gradient { background: linear-gradient(red, blue) }
#picture { background: url(x.png) red }
#clear { background: transparent; border-color: currentcolor }
#lines { text-decoration: underline red; caret-color: red; column-rule: 1px solid red; -webkit-text-fill-color: red }
#button2 { background: red; color: white; border: 1px solid blue }
</style><body id=body><p id=plain>plain <b id=inside>b</b></p><div id=look><i id=inherits>i</i></div><div id=system><i id=insystem>i</i></div><div id=paired>p</div>
<div id=none><i id=innone>i</i></div><div style="color: red"><div id=keep>k</div></div><div id=gradient>g</div><div id=picture>p</div><div id=clear>c</div><div id=lines>l</div>
<a id=link href=x>link <b id=inlink>b</b></a> <a id=nolink>none</a> <mark id=mark>m</mark><fieldset id=field>f</fieldset><details><summary id=summary>s</summary></details>
<input id=text><input id=off disabled><input id=box type=checkbox><input id=submit type=submit><button id=button>b</button><button id=button2>b</button><button id=buttonoff disabled>b</button>
<select id=select><option id=option>o</select><textarea id=area></textarea>
<svg id=svg width=9 height=9 fill=red><rect id=rect width=9 height=9 stroke=blue /><text id=svgtext>t</text></svg>`}, steps...)
}
