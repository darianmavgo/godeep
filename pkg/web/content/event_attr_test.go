package content

import (
	"testing"

	"github.com/darianmavgo/gomium/web/layout"
)

func clickID(t *testing.T, p *Page, id string) {
	t.Helper()
	x, y, w, h, ok := layout.NodeRect(p.LayoutBox(800, nil), p.Doc.ByID(id))
	if !ok {
		t.Fatalf("#%s has no box", id)
	}
	p.Click(x+w/2, y+h/2, nil)
}

// Event attributes run, on a page with a script tag and on one without.
func TestEventAttributes(t *testing.T) {
	for _, script := range []string{"", "<script>var x = 1</script>"} {
		p, err := LoadHTML(t.Context(), "https://example.test/", `<!doctype html>`+script+`<p id="log"></p>
			<div onclick="document.getElementById('log').textContent += 'parent '">
			<button id="b" onclick="document.getElementById('log').textContent += this.id + ' ' + event.type + ' '">x</button></div>
			<a id="stay" href="/away" onclick="return false">stay</a>`, nil)
		if err != nil {
			t.Fatal(err)
		}
		log := p.Doc.ByID("log")
		clickID(t, p, "b")
		if got := log.TextContent(); got != "b click parent " {
			t.Errorf("script %q: log %q, errors %v", script, got, p.JSErrors)
		}
		x, y, w, h, _ := layout.NodeRect(p.LayoutBox(800, nil), p.Doc.ByID("stay"))
		if res := p.Click(x+w/2, y+h/2, nil); res.Navigate != "" {
			t.Errorf("return false went to %q", res.Navigate)
		}
		p.Close()
	}
}

// The attribute and the property are one handler, in the attribute's place.
func TestEventAttributeAndProperty(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://example.test/", `<!doctype html><button id="b" onclick="log.push('attr')">x</button><script>
		var log = [], b = document.getElementById("b"), out = [];
		b.addEventListener("click", function () { log.push("listener"); });
		function hit() { log = []; b.click(); out.push(log.join()); }
		hit(); hit();
		out.push(typeof b.onclick);
		b.setAttribute("onclick", "log.push('changed')"); hit();
		b.onclick = function () { log.push("prop"); }; hit();
		b.onclick = null; hit();
		b.setAttribute("onclick", "log.push('again')"); hit();
		b.removeAttribute("onclick"); hit();
		b.setAttribute("onclick", "((("); hit();
		var d = document.createElement("div"); d.innerHTML = '<i onclick="log.push(1)"></i>'; log = []; d.firstChild.click(); out.push(log.join());
		var e = document.createElement("i"); e.setAttribute("onclick", "log.push(2)"); e.onclick = function () { log.push(3); }; log = []; e.click(); out.push(log.join());
		</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got, err := p.Runtime.EvalAny(`out.join(" | ")`)
	want := "attr,listener | attr,listener | function | changed,listener | prop,listener | listener | listener,again | listener | listener | 1 | 3"
	if err != nil || got != want {
		t.Errorf("got  %v %v\nwant %s", got, err, want)
	}
	// As in Chromium: what a script changes keeps or loses its place, and only the
	// window's handler of an ErrorEvent cancels with true.
	evals(t, p, [][2]string{
		{`(()=>{var l=[],q=document.createElement("b"),add=n=>q.addEventListener("click",()=>l.push(n));add(1);q.setAttribute("onclick","zz()");add(2);q.onclick=null;add(3);q.onclick=()=>l.push("h");add(4);q.click();return l.join()})()`, "1,2,3,h,4"},
		{`(()=>{var q=new DOMParser().parseFromString("<b onclick='1'>","text/html").querySelector("b");return q.onclick+typeof document.adoptNode(q).onclick})()`, "nullfunction"},
		{`(()=>{var q=document.createElement("b");q.onerror=()=>true;var a=q.dispatchEvent(new ErrorEvent("error",{cancelable:true}));onerror=()=>true;var c=dispatchEvent(new ErrorEvent("error",{cancelable:true})),d=dispatchEvent(new Event("error",{cancelable:true}));onerror=null;return [a,c,d].join()})()`, "true,false,true"},
	})
}

// A page with neither scripts nor event attributes has no engine.
func TestNoEngineWithoutHandlers(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://example.test/", `<!doctype html><p onclick=" " data-on="x">text <a href="/x">link</a>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.Runtime != nil {
		t.Error("a page without JavaScript started an engine")
	}
}
