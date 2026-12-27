package devtools

import "testing"

// What the console shows while something is typed may read elements by number and by name.
func TestEagerElements(t *testing.T) {
	p := newProbe(t, `<form id=b name=f><input name=q></form><a href="/x">l</a>`)
	p.call("Runtime.enable", "")
	for _, src := range []string{"b", "window.b", "document.f", "document.links[0]", "document.querySelectorAll('a')[0]", "b.q", "document.forms.f",
		"document.body.children.length", "b.children.q", "document.links.item(0)", "[...document.links][0]", "b.classList[0]", "document.styleSheets[0]", "b.attributes[0]", "b.attributes.name", "b.elements.q", "b.dataset.x", "b.style.color", "localStorage.x", "location.href"} {
		if v := p.eval(src, `,"throwOnSideEffect":true`); at(v, "exceptionDetails") != nil {
			t.Error(src, at(v, "result.description"))
		}
	}
	if v := p.eval("b.id = 'c'", `,"throwOnSideEffect":true`); at(v, "exceptionDetails") == nil {
		t.Error("a change went through")
	}
}
