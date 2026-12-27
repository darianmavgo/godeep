package content

import "testing"

// What scripts are told of the selection, as Chromium 162 tells it.
func TestSelectionRules(t *testing.T) {
	p := loadHTML(t, `<!doctype html><p id=a>one <b style="user-select:none">two</b> three</p><p id=r dir=rtl>שלום</p>
<div id=h><template shadowrootmode=open><i id=in>inside</i></template></div><textarea id=t>text</textarea><script>
const s = getSelection(), fails = (f) => { try { f(); return "no" } catch (e) { return e.name } };</script>`)
	evalAll(t, p, [][2]string{
		{`s.selectAllChildren(a); s.toString()`, "one  three"},
		{`s.direction + fails(() => s.getRangeAt(1))`, "forwardIndexSizeError"},
		{`const r = document.createRange(); r.selectNodeContents(a); s.removeAllRanges(); s.addRange(r); s.direction`, "none"},
		{`s.removeAllRanges(); fails(() => s.extend(document.createElement("p"), 9)) + fails(() => s.extend(a, 0))`, "noInvalidStateError"},
		{`s.collapse(r.firstChild ?? document.getElementById("r").firstChild, 0); s.modify("move", "left", "character"); s.focusOffset + ""`, "1"},
		{`const i = h.shadowRoot.getElementById("in").firstChild; s.setBaseAndExtent(a, 0, i, 2); [s.isCollapsed, s.type, s.getComposedRanges()[0].endContainer.localName, s.getComposedRanges({ shadowRoots: [h.shadowRoot] })[0].endOffset].join()`, "true,Range,body,2"},
		{`r.setStart(a, 0); s.removeAllRanges(); s.addRange(r); r.selectNode(document.createElement("p").appendChild(document.createElement("b"))); s.rangeCount + ""`, "0"},
		{`t.textContent = "longer"; t.selectionStart + ""`, "0"},
		{`document.implementation.createHTMLDocument("").getSelection() + ""`, "null"},
	})
}

// A shadow tree tells of the selection what can be seen from that tree.
func TestSelectionOfShadowTree(t *testing.T) {
	p := loadHTML(t, `<!doctype html><p id=a>one</p><div id=h><template shadowrootmode=open><i id=in>inside</i><span id=k><template shadowrootmode=open><b id=deep>deepest</b></template></span></template></div>
<u id=n><template shadowrootmode=open>no host</template></u><script>
const s = getSelection(), S = h.shadowRoot, T = S.getElementById("k").shadowRoot, i = S.getElementById("in").firstChild, d = T.getElementById("deep").firstChild;
const nm = (n) => !n ? "null" : n === S ? "S" : n === T ? "T" : n === i ? "i" : n === d ? "d" : n.nodeName;
const say = (x) => [x.rangeCount, x.type, x.isCollapsed, nm(x.anchorNode), x.anchorOffset, nm(x.focusNode), x.focusOffset, x.direction].join();
const all = () => say(S.getSelection()) + " | " + say(T.getSelection());
const f = (g) => { try { return String(g()) } catch (e) { return e.name } };</script>`)
	const none = "0,None,true,null,0,null,0,"
	evalAll(t, p, [][2]string{
		{`n.shadowRoot + ""`, "null"},
		{`(S.getSelection() === S.getSelection()) + all()`, "true" + none + "none | " + none + "none"},
		{`s.setBaseAndExtent(i, 4, i, 1); all()`, "1,Range,false,i,4,i,1,backward | " + none + "backward"},
		{`s.setBaseAndExtent(d, 1, d, 4); all()`, "1,Range,true,S,1,S,1,forward | 1,Range,false,d,1,d,4,forward"},
		{`s.collapse(d, 2); all()`, "1,Caret,true,S,1,S,1,none | 1,Caret,true,d,2,d,2,none"},
		{`s.setBaseAndExtent(a, 0, i, 3); all()`, none + "forward | " + none + "forward"},
		{`s.setBaseAndExtent(i, 3, a, 0); S.getSelection().isCollapsed + nm(S.getSelection().anchorNode)`, "falsei"},
		{`S.getSelection().setBaseAndExtent(i, 1, i, 3); [S.getSelection().containsNode(i), T.getSelection().containsNode(d), f(() => S.getSelection().removeRange(S.getSelection().getRangeAt(0))), f(() => T.getSelection().getRangeAt(0))].join()`, "true,false,NotFoundError,IndexSizeError"},
		{`T.getSelection().removeAllRanges(); s.rangeCount + ""`, "0"},
	})
}
