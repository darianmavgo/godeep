package content

import "testing"

// What the browser's own scripts keep on objects is not for pages to find: as
// in Chromium the objects have no such properties.
func TestNothingInternalShows(t *testing.T) {
	p := framed(t, map[string]string{"/": `<form id=f><input></form><script>
	const bad = [], look = (name, o) => {
		for (const k of Reflect.ownKeys(o)) bad.push(name + " " + String(k));
		for (let p = o; p; p = Object.getPrototypeOf(p)) for (const k of Reflect.ownKeys(p)) if (/^_[a-z]|^\0/i.test(String(k))) bad.push(name + " in " + String(k));
	};
	const d = document;
	look("input", d.querySelector("input")); look("text", d.createTextNode("")); look("headers", new Headers()); look("blob", new Blob([]));
	look("request", new Request("/x")); look("xhr", new XMLHttpRequest()); look("context", d.createElement("canvas").getContext("2d")); look("rect", d.body.getBoundingClientRect());
	look("shadow", d.createElement("div").attachShadow({ mode: "open" })); look("signal", new AbortController().signal); look("stream", new ReadableStream());
	look("observer", new MutationObserver(() => {})); look("registry", customElements); look("style", d.body.style); look("media", matchMedia("all")); look("list", d.body.classList);
	const h = Object.freeze(new Headers()); h.append("a", "b"); bad.push(h.get("a"));
	const r = d.createRange(); r._x = 1; bad.push(Object.keys(r));
</script>`}, nil)
	got, err := p.EvalV8(t.Context(), `bad.join("\n")`)
	if want := "b\n_x"; err != nil || got != want {
		t.Errorf("got %v\n%s", err, got)
	}
}
