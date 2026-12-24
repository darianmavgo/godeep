package content

import (
	"context"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// When custom elements are made, and what they hear of. The results are the
// HTML standard's.
func TestCustomElementLife(t *testing.T) {
	const define = `const L=[];let reads=0;
class X extends HTMLElement{
 static get observedAttributes(){reads++;return["a"]}
 constructor(){super();L.push("new "+this.id)}
 connectedCallback(){L.push("in "+this.id)}
 disconnectedCallback(){L.push("out "+this.id)}
 attributeChangedCallback(n,o,v){L.push(n+" "+o+">"+v)}}
`
	for _, c := range []struct{ name, script, want string }{
		{"a template's content is inert until it is imported", `
customElements.define("x-x",X);
const t=document.createElement("template");t.innerHTML="<x-x id=1></x-x>";
L.push(t.content.ownerDocument===document,t.content.firstChild instanceof X);
const c=document.importNode(t.content,true);L.push(c.firstChild instanceof X);document.body.append(c);`,
			"false,false,new 1,true,in 1"},
		{"shadow trees", `
customElements.define("x-x",X);
const h=document.createElement("div"),s=h.attachShadow({mode:"open"});
s.innerHTML="<p><x-x id=1></x-x></p>";const x=s.querySelector("x-x");
L.push(x.isConnected);document.body.append(h);L.push(x.isConnected,x.getRootNode()===s,x.getRootNode({composed:true})===document);
h.remove();L.push(x.isConnected);`,
			"false,new 1,in 1,true,true,true,out 1,false"},
		{"observedAttributes is read once", `
customElements.define("x-x",X);const x=document.createElement("x-x");
x.setAttribute("a",1);x.setAttribute("b",1);x.setAttribute("a",2);x.removeAttribute("a");L.push(reads);`,
			"new ,a null>1,a 1>2,a 2>null,1"},
		{"elements that are there first", `
document.body.innerHTML="<x-x id=1 a=5></x-x>";customElements.define("x-x",X);
document.body.innerHTML="";`,
			"new 1,a null>5,in 1,out 1"},
	} {
		p := scripted(t, "<!doctype html><body><script>"+define+c.script+"</script>")
		if got, err := p.EvalConsole(`L.join()`); err != nil || strings.Trim(got, `"`) != c.want {
			t.Errorf("%s:\ngot  %v (%v)\nwant %s", c.name, got, err, c.want)
		}
	}
}

// An event attribute runs once per event, before the listeners, also when it
// is set while the event is on its way down.
func TestEventAttributeOrder(t *testing.T) {
	p := scripted(t, `<!doctype html><body><div id=a onclick="L.push('a attr')"><p id=b></p></div><script>
const L=[],a=document.getElementById("a"),b=document.getElementById("b");
a.addEventListener("click",()=>{L.push("a down");b.setAttribute("onclick","L.push('b attr')")},true);
a.addEventListener("click",()=>L.push("a up"));
b.click();
</script>`)
	const want = "a down,b attr,a attr,a up"
	if got, err := p.EvalConsole(`L.join()`); err != nil || strings.Trim(got, `"`) != want {
		t.Errorf("got %v (%v), want %s", got, err, want)
	}
}

// Elements that a script has dropped while they load still get their event:
// what is loading keeps them. Only an iframe has to
// be in the page, since it has no document otherwise.
func TestDroppedElementsHearOfLoad(t *testing.T) {
	reply := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-reply
		switch r.URL.Path {
		case "/a.js":
			w.Header().Set("Content-Type", "text/javascript")
			io.WriteString(w, `ran = true`)
		case "/a.png":
			w.Header().Set("Content-Type", "image/png")
			png.Encode(w, image.NewGray(image.Rect(0, 0, 1, 1)))
		case "/a.html":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<p>x`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	p, err := LoadHTMLWithOptions(context.Background(), srv.URL, `<!doctype html><body><script>1</script>`, Options{Fetcher: fetch.New(), ViewportWidth: 1280, ViewportHeight: 800})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	eval := func(src string) string {
		t.Helper()
		got, err := p.EvalConsole(src)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		return strings.Trim(got, `"`)
	}
	eval(`var L = [], ran = false;
addEventListener("error", (e) => L.push("uncaught " + e.message));
(() => {
  const add = (tag, src) => { for (let i = 0; i < 5; i++) {
    const e = document.createElement(tag);
    for (const t of ["load", "error"]) e.addEventListener(t, () => L.push(src + " " + t));
    e.src = "` + srv.URL + `/" + src;
    if (tag !== "img") { document.body.append(e); e.remove(); }
  } };
  add("img", "a.png"); add("img", "none.png"); add("script", "a.js"); add("script", "none.js"); add("iframe", "a.html");
  const f = document.createElement("iframe"); f.src = "` + srv.URL + `/a.html"; f.onload = () => L.push("frame load"); document.body.append(f);
})()`)
	for i := 0; i < 10; i++ { // ids are kept for two tasks
		eval(`for (let i = 0; i < 5; i++) document.body.append(document.createElement("b"))`)
		p.Tick()
		p.LayoutBox(800, nil)
		time.Sleep(3 * time.Millisecond)
		runtime.GC()
	}
	close(reply)
	if err := p.Runtime.Settle(context.Background(), time.Second, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	const want = "5 a.js load,5 a.png load,1 frame load,5 none.js error,5 none.png error"
	if got := eval(`[...new Set(L)].sort().map((x) => L.filter((y) => y === x).length + " " + x).join()`); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
