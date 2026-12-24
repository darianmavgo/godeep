package content

import (
	"testing"

	"godeep/pkg/web/fetch"
)

// Markup that a script puts into the page brings no scripts that run, but for
// the ways that are meant for that.
func TestScriptsInMarkup(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://a.test/", `<body><template id=t><script>r.push("own template")</script></template><script>window.r = []</script>`, fetch.New())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, c := range []struct{ code, want string }{
		{`const d = document.createElement("div"); d.innerHTML = m; document.body.append(d)`, ""},
		{`document.body.insertAdjacentHTML("beforeend", m)`, ""},
		{`const d = document.createElement("div"); document.body.append(d); d.outerHTML = m`, ""},
		{`const d = document.createElement("div"); d.innerHTML = m; document.body.append(d.cloneNode(true))`, ""},
		{`const d = document.createElement("template"); d.innerHTML = m; document.body.append(d.content)`, ""},
		{`const d = document.createElement("template"); d.innerHTML = m; document.body.append(document.importNode(d.content, true))`, ""},
		{`document.body.append(new DOMParser().parseFromString(m, "text/html").querySelector("script"))`, ""},
		{`document.body.append(document.createRange().createContextualFragment(m))`, "ran"},
		{`document.body.append(document.getElementById("t").content.cloneNode(true))`, "own template"},
		{`const d = document.createElement("div"); d.innerHTML = m; const s = document.createElement("script"); s.text = d.firstChild.text; document.body.append(s)`, "ran"},
	} {
		got, err := p.EvalConsole(`(() => { r.length = 0; const m = "<script>r.push('ran')<\/script>"; ` + c.code + `; return r.join() })()`)
		if err != nil || got != `"`+c.want+`"` && got != c.want {
			t.Errorf("%s: %s, %v, want %q", c.code, got, err, c.want)
		}
	}
}

func TestNewNodes(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://a.test/", `<body><b>1</b><script>
		const f = new DocumentFragment(); f.append(new Text("two"), new Comment("three"), document.querySelector("b"));
		class Mine extends Text { twice() { return this.data + this.data; } }
		document.body.replaceChildren(f, new Mine("x"));
		document.title = document.body.innerHTML + (f instanceof DocumentFragment) + f.childNodes.length + document.body.lastChild.twice() + new Text().data;</script>`, fetch.New())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if got, _ := p.EvalConsole("document.title"); got != `"two<!--three--><b>1</b>xtrue0xx"` {
		t.Error(got, p.JSErrors)
	}
}
