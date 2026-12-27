package devtools

import "testing"

// TestSweptStyles: what the sweeps over saved pages found in Styles and Computed.
func TestSweptStyles(t *testing.T) {
	const page = `<!doctype html><title>t</title><style>
#a:before, #a::after, #a::before { content: "x" }
.button { font-size: 13px }
</style><p id=a>Text<p><input id=s type=submit class=button value=Go><input id=i><button id=b>B</button><textarea id=x></textarea><select id=l><option>1</select><video id=v width=320 height=240></video><img id=m width=30 height=20><canvas id=k width=8 height=4></canvas><div id=r style="aspect-ratio:16/9"></div>
<div id=made>Made</div><script>
const s = new CSSStyleSheet();
s.replaceSync('#made { color: #fff; margin: 0; opacity: .2; background: url(x.png) #FFF; padding: 0 1em; transition: opacity .3s; font-family: Arial, "My Font" }');
const st = document.createElement("style"); st.textContent = "#made { color: #ABC }\\n.x { top: 0 }"; document.head.append(st);
st.sheet.insertRule("#made { border: 1px solid #FFF; top: .5px }", 1); st.sheet.insertRule("@media (min-width:1px) { #made:after { left: 0 } }", 0); st.sheet.deleteRule(3);
st.sheet.cssRules[1].style.left = "0"
</script>`
	stylesLike(t, "sweep", map[string]string{"/": page},
		`CSS.enable`,
		`run document.adoptedStyleSheets = [s]`,
		`CSS.getMatchedStylesForNode {"nodeId":"$#a"}`,
		`CSS.getMatchedStylesForNode {"nodeId":"$#s"}`,
		`CSS.getMatchedStylesForNode {"nodeId":"$#i"}`,
		`CSS.getMatchedStylesForNode {"nodeId":"$#b"}`,
		`CSS.getMatchedStylesForNode {"nodeId":"$#v"}`,
		`CSS.getMatchedStylesForNode {"nodeId":"$#m"}`,
		`CSS.getMatchedStylesForNode {"nodeId":"$#made"}`,
		`CSS.getComputedStyleForNode {"nodeId":"$#s"}`,
		`CSS.getComputedStyleForNode {"nodeId":"$#i"}`,
		`CSS.getComputedStyleForNode {"nodeId":"$#v"}`,
		`CSS.getMatchedStylesForNode {"nodeId":"$#k"}`,
		`CSS.getComputedStyleForNode {"nodeId":"$#k"}`,
		`CSS.getComputedStyleForNode {"nodeId":"$#r"}`,
		`CSS.getStyleSheetText {"styleSheetId":"S."}`,
		`CSS.setStyleTexts {"edits":[{"styleSheetId":"S.","range":{"startLine":2,"startColumn":55,"endLine":2,"endColumn":106},"text":" color: red; top: .5px "}]}`,
		`CSS.getMatchedStylesForNode {"nodeId":"$#made"}`,
		`CSS.setStyleTexts {"edits":[{"styleSheetId":"S.+","range":{"startLine":0,"startColumn":7,"endLine":0,"endColumn":182},"text":" color: #fff; "}]}`,
		`CSS.getStyleSheetText {"styleSheetId":"S.+"}`,
		`run document.title = JSON.stringify([...st.sheet.cssRules, ...s.cssRules].map((r) => r.cssText))`,
		`DOM.getOuterHTML {"nodeId":"$title"}`,
		`run s.replaceSync("#made { top: 0 }")`,
		`CSS.getStyleSheetText {"styleSheetId":"S.+"}`,
	)
}
