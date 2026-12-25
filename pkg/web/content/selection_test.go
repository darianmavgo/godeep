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
