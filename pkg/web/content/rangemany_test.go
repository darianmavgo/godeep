package content

import "testing"

// Ranges follow changes of the nodes that their ends are in, however many
// others there are, and changes that are refused leave them alone.
func TestRangesFollow(t *testing.T) {
	p := loadHTML(t, `<!doctype html><div id=d><p id=a>abc</p><p id=b>def</p></div>`)
	evals(t, p, [][2]string{
		{`d = document.getElementById("d"), a = document.getElementById("a"), b = document.getElementById("b"); at = (r) => [r.startContainer.id || r.startContainer.nodeName, r.startOffset, r.endContainer.id || r.endContainer.nodeName, r.endOffset].join(); many = []; for (let i = 0; i < 3000; i++) { const r = new Range(); r.setStart(a.firstChild, i % 4); r.setEnd(b, 1); many.push(r); } ""`, ""},
		{`a.firstChild.deleteData(0, 2); at(many[3]) + " " + at(many[1])`, "#text,1,b,1 #text,0,b,1"},
		{`d.insertBefore(document.createElement("i"), a); r = new Range(); r.setStart(d, 1); r.setEnd(d, 3); d.firstChild.remove(); at(r)`, "d,0,d,2"},
		{`try { d.insertBefore(document.implementation.createHTMLDocument(""), d.firstChild) } catch (e) { e.name + " " + at(r) }`, "HierarchyRequestError d,0,d,2"},
		{`d.replaceChild(a, a); at(many[3])`, "d,0,b,1"},
		{`b.remove(); at(many[3]) + " " + at(r)`, "d,0,d,1 d,0,d,1"},
		{`d.textContent = ""; at(many[5]) + " " + at(r)`, "d,0,d,0 d,0,d,0"},
		{`d.append("a", "", "b", ""); d.normalize(); d.childNodes.length + d.textContent`, "1ab"},
	})
}
