package content

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// What scripts call on something that isn't a node, on a node of a frame and
// on a document they have made does as in Chrome.
func TestNotNodes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/in" {
			_, _ = w.Write([]byte(`<body><i>x</i></body>`))
			return
		}
		_, _ = w.Write([]byte(`<iframe id=f src=/in></iframe><script>
			const N = Node.prototype, E = Element.prototype, P = (t = "p") => document.createElement(t);
			const get = (o, k) => Object.getOwnPropertyDescriptor(o, k).get;
			const why = (fn) => { try { return String(fn()); } catch (e) { return e.name; } };</script>`))
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{Fetcher: fetch.New()})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	f := p.Doc.ByID("f")
	for end := time.Now().Add(10 * time.Second); (p.frames[f] == nil || p.frames[f].page == nil) && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		p.Tick()
	}
	for _, c := range []struct{ what, do, want string }{
		{"not a node", `[{}, Object.create(HTMLElement.prototype)].flatMap((o) => [
			() => N.insertBefore.call(o, P(), null), () => N.appendChild.call(o, P()), () => N.replaceChild.call(o, P(), P()),
			() => N.removeChild.call(o, document.body), () => N.cloneNode.call(o), () => N.contains.call(o, null),
			() => N.compareDocumentPosition.call(o, P()), () => N.isEqualNode.call(o, P()), () => E.append.call(o, "x"),
			() => E.before.call(o, "x"), () => E.remove.call(o), () => E.setAttribute.call(o, "a", "b"), () => E.getAttributeNames.call(o),
			() => E.querySelector.call(o, "p"), () => E.querySelectorAll.call(o, "p"), () => E.matches.call(o, "p"), () => E.closest.call(o, "p"),
			() => E.getElementsByTagName.call(o, "p"), () => E.getElementsByClassName.call(o, "p"), () => E.getBoundingClientRect.call(o),
			() => get(E, "children").call(o), () => get(E, "firstElementChild").call(o)].map(why)).filter((x) => x !== "TypeError").join()`, ""},
		{"a node of a frame", `(() => { const b = f.contentDocument.body, a = P("a"), s = P("s");
			N.appendChild.call(b, a); N.insertBefore.call(b, s, b.firstChild); N.replaceChild.call(b, P("u"), b.querySelector("i"));
			b.insertBefore(P("b"), b.lastChild); // which came from this page
			const all = b.innerHTML; N.removeChild.call(b, b.firstChild);
			return [all, N.cloneNode.call(b, true).innerHTML].join() })()`, "<s></s><u></u><b></b><a></a>,<u></u><b></b><a></a>"},
		{"a new document", `(() => { const d = new Document(), a = d.createElement("a"); d.appendChild(a);
			return [d.nodeType, d.contentType, d.body, d.defaultView, d.documentElement === a, a.namespaceURI, a.ownerDocument === d,
				d instanceof Document, d instanceof XMLDocument, why(() => new XMLDocument())].join() })()`,
			"9,application/xml,,,true,,true,true,false,TypeError"},
		{"a frame's nodes put into the page", `(() => { const fd = f.contentDocument, L = [];
			fd.body.innerHTML = "<div id=q><b>x</b></div>";
			const q = fd.getElementById("q"), k = q.firstChild, m = new Map([[q, 1]]), w = new WeakMap([[k, 2]]);
			let n = 0; k.addEventListener("click", () => n++);
			const same = (doc) => [doc.body.lastChild === q, q.firstChild === k, k.parentNode === q, k.ownerDocument === doc, m.get(q), w.get(k), k.isConnected, (k.click(), n)].join(" ");
			document.body.appendChild(q); L.push(same(document), document.querySelector("#q b") === k, fd.body.innerHTML);
			fd.body.append(q); L.push(same(fd), document.getElementById("q"));
			document.body.append(q); L.push(same(document));
			const e = fd.createElement("i"), g = e.appendChild(fd.createElement("u"));
			q.replaceChild(e, k); L.push(g.parentNode === e, g.ownerDocument === document, q.innerHTML);
			L.push(document.importNode(fd.createElement("s"), true).ownerDocument === document, why(() => q.appendChild(fd)), why(() => q.appendChild(f.contentWindow.Object())));
			f.remove(); g.textContent = "alive"; L.push(q.innerHTML);
			return L.join() })()`, "true true true true 1 2 true 1,true,,true true true true 1 2 true 2,,true true true true 1 2 true 3,true,true,<i><u></u></i>,true,HierarchyRequestError,TypeError,<i><u>alive</u></i>"},
	} {
		got, err := p.EvalV8(t.Context(), c.do)
		if err != nil || got != c.want {
			t.Errorf("%s: %v\n got %v\nwant %s", c.what, err, got, c.want)
		}
	}
}
