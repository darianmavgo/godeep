package content

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

func TestStreamHTML(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/slow.js":
			time.Sleep(200 * time.Millisecond)
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = w.Write([]byte(`log.push("slow");`))
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><body><div id=box>old</div><script>
var log = [], box = document.getElementById("box");
customElements.define("x-e", class extends HTMLElement { constructor() { super(); log.push("made"); } connectedCallback() { log.push("in"); } });
const parts = async (stream, ...texts) => { const w = stream.getWriter(); for (const s of texts) await w.write(s); return w; };
</script>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{ViewportWidth: 800, ViewportHeight: 600, Fetcher: fetch.New(), WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.LayoutBox(800, nil)
	for _, c := range []struct{ name, script, want string }{
		{"parts", `const w = await parts(box.streamHTML(), "<p>on", "e &am"); const was = box.innerHTML; await w.write("p; two<b"); await w.write(">x</b>"); await w.close(); return was + "|" + box.innerHTML;`,
			"<p>one </p>|<p>one &amp; two<b>x</b></p>"},
		{"script", `const w = await parts(box.streamHTMLUnsafe({ runScripts: true }), "<x-e></x-e><script>log.push(box.childNodes.length)</scr" + "ipt><i></i>"); await w.close(); return log.join();`, "made,in,2"},
		{"no script", `const w = await parts(box.streamHTMLUnsafe(), "<script>log.push(1)</scr" + "ipt>"); await w.close(); box.append(box.firstChild); return log.join() + box.childNodes.length;`, "1"},
		{"waits", `const w = await parts(box.streamHTMLUnsafe({ runScripts: true }), "<script src=/slow.js></scr" + "ipt><i></i><script>log.push('next')</scr" + "ipt>", "<b></b>"); log.push(box.childNodes.length); await w.close(); return log.join() + box.childNodes.length;`, "1,slow,next4"},
		{"stopped", `const w = await parts(box.streamHTMLUnsafe({ runScripts: true }), "<script src=/slow.js></scr" + "ipt><i></i>"); await w.abort(); await new Promise((r) => setTimeout(r, 400)); return log.join() + box.childNodes.length;`, "1"},
		{"later", `const w = await parts(box.streamHTMLUnsafe({ runScripts: true }), "<script defer src=/slow.js></scr" + "ipt><i></i>"); await w.close(); log.push("closed"); await new Promise((r) => setTimeout(r, 500)); return log.join();`, "closed,slow"},
		{"clean", `const w = await parts(box.streamHTML({ sanitizer: { replaceWithChildrenElements: ["b"], removeElements: ["i"] } }), "a<b>b<u onclick=x() title=t>c</u></b><i>d</i>e<!--f-->g"); await w.close(); return box.innerHTML + box.childNodes.length;`, `ab<u title="t">c</u>eg3`},
		{"beside", `box.innerHTML = "one<u></u>two"; const u = box.childNodes[1]; for (const [m, s] of [["Before", "1"], ["After", "2"]]) await (await parts(u["stream" + m + "HTML"](), s, "<s>" + s)).close(); await (await parts(box.lastChild.streamReplaceWithHTML(), "<b>3", "4")).close(); return box.innerHTML;`,
			"one1<s>1</s><u></u>2<s>2</s><b>34</b>"},
		{"gone", `box.innerHTML = "<u></u>"; const u = box.firstChild, w = u.streamBeforeHTML().getWriter(); u.remove(); return w.write("x").then(() => "no", (e) => e.name);`, "HierarchyRequestError"},
		{"root", `const w = await parts(box.streamHTMLUnsafe(), "<p><template shadowrootmode=open><s>1</s>"); const s = box.firstChild.shadowRoot.innerHTML; await w.close(); return s;`, "<s>1</s>"},
		{"table", `const t = document.createElement("table"); await (await parts(t.streamAppendHTML(), "<tr><td>1", "<td>2")).close(); return t.outerHTML;`, "<table><tbody><tr><td>1</td><td>2</td></tr></tbody></table>"},
		{"split", `const u = document.createElement("div"); for (const s of ["<b><i><p>1</b>2</i>3</p><a>x<div>y<a>z</div>w<table><b>f<tr>g</table>", "<table> x<tr><p>y<td>1</table>&lt;<!--c--><svg><g/></svg><ul><li>1<li>2<template><td>a</template></ul>", "<style>b > i {}</style><textarea>\n&amp;</textarea><select><option>1<option>2</select>"]) {
			u.innerHTML = s;
			for (let n = 1; n < s.length; n += n < 9 ? 1 : 7) {
				const w = box.streamHTML({ sanitizer: { comments: true, removeElements: [] } }).getWriter(), v = box.streamHTMLUnsafe().getWriter();
				await w.abort(); box.replaceChildren();
				for (let i = 0; i < s.length; i += n) await v.write(s.slice(i, i + n));
				await v.close();
				if (box.innerHTML !== u.innerHTML) return n + ": " + box.innerHTML + " for " + u.innerHTML;
			} } return "same";`, "same"},
		{"errors", `const e = []; for (const f of [() => document.documentElement.streamAppendHTML(), () => document.createElement("p").streamBeforeHTML(), () => document.createElement("script").streamHTML(), () => box.streamHTML(3)]) try { f(); } catch (x) { e.push(x.name); } return e.join();`,
			"HierarchyRequestError,HierarchyRequestError,NotSupportedError,TypeError"},
	} {
		eval(t, p, `log = []; box.replaceChildren(); var done = ""; (async () => {`+c.script+`})().then((v) => { done = "=" + v; }, (e) => { done = "!" + e; });; ""`)
		if ticked(p, 5*time.Second, func() bool { return eval(t, p, `done`) != "" }); eval(t, p, `done`) != "="+c.want {
			t.Errorf("%s: %s, want %s", c.name, eval(t, p, `done`), c.want)
		}
	}
}
