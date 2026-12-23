package content

import (
	"context"
	"testing"
)

func TestTagNamesInPictures(t *testing.T) {
	p, err := LoadHTMLWithOptions(context.Background(), "https://spa.test/", `<!doctype html><body><svg id="s"><linearGradient id="g"/><path id="p"/><a id="a"><title>T</title></a></svg><a>x</a>`, Options{ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	eval := func(src, want string) {
		t.Helper()
		if got, err := p.EvalV8(context.Background(), src); err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", src, got, err, want)
		}
	}
	eval(`String(document.getElementsByTagName("path")[0] instanceof SVGElement)`, "true")
	eval(`[...document.getElementsByTagName("a")].map((e) => e.constructor.name + e.namespaceURI.slice(-4) + e.tagName).join()`, "SVGAElement/svga,HTMLAnchorElementhtmlA")
	eval(`String(document.getElementsByTagName("linearGradient").length)`, "1")
	eval(`String(document.getElementsByTagName("A").length + "," + document.getElementsByTagNameNS("http://www.w3.org/2000/svg", "a").length)`, "1,1")
	eval(`document.querySelector("linearGradient").id`, "g")
	eval(`new XMLSerializer().serializeToString(s)`, `<svg xmlns="http://www.w3.org/2000/svg" id="s"><linearGradient id="g"/><path id="p"/><a id="a"><title>T</title></a></svg>`)
	eval(`{ const d = document.createElement("div"); d.innerHTML = "<br><p></p>a<b>"; new XMLSerializer().serializeToString(d) }`, `<div xmlns="http://www.w3.org/1999/xhtml"><br /><p></p>a<b></b></div>`)

	// Expected values are what Chrome gives.
	eval(`parse = (s, t = "text/xml") => new DOMParser().parseFromString(s, t); text = (n) => new XMLSerializer().serializeToString(n);
		src = '<?xml version="1.0"?><rss xmlns:dc="http://dc/" version="2"><channel><Item id="I" Foo="1" dc:q="z"/><title>a &amp; b</title><dc:creator>me</dc:creator><!--c--><?pi some?></channel></rss>';
		x = parse(src); root = x.documentElement; c = x.getElementsByTagName("dc:creator")[0]; it = x.querySelector("Item");
		[x.constructor.name, x.contentType, root.nodeName, root.namespaceURI, root.constructor.name, x.title, x.body, x.head].join()`, "XMLDocument,text/xml,rss,,Element,,,")
	eval(`[c.nodeName, c.localName, c.prefix, c.namespaceURI, c.tagName].join()`, "dc:creator,creator,dc,http://dc/,dc:creator")
	eval(`[it.getAttribute("foo"), it.getAttribute("Foo"), it.getAttribute("dc:q"), it.getAttributeNS("http://dc/", "q")].join()`, ",1,z,z")
	eval(`[...it.attributes].map((a) => [a.name, a.localName, a.prefix, a.namespaceURI]).join(";")`, "id,id,,;Foo,Foo,,;dc:q,q,dc,http://dc/")
	eval(`[x.getElementsByTagName("item"), x.getElementsByTagName("Item"), x.getElementsByTagNameNS("*", "creator"), x.querySelectorAll("creator")].map((l) => l.length).join()`, "0,1,1,1")
	eval(`x.querySelector("title").textContent + "|" + x.querySelector("title").innerHTML + "|" + x.querySelector("channel").children.length`, "a & b|a &amp; b|3")
	eval(`String(text(x) === src)`, "true")
	eval(`{ const b = parse("<a><b></a>"); [b.documentElement.nodeName, b.querySelector("parsererror").namespaceURI, b.querySelector("parsererror div").textContent.slice(0, 13), b.documentElement.lastChild.nodeName].join() }`, "a,http://www.w3.org/1999/xhtml,error on line,b")
	eval(`{ const b = parse("hello"); [b.documentElement.nodeName, b.getElementsByTagName("parsererror").length].join() }`, "html,1")
	eval(`{ const b = parse('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><g><title>part</title></g><title>All</title></svg>', "image/svg+xml"); b.title + text(b) + (b.documentElement instanceof SVGSVGElement) }`, `All<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><g><title>part</title></g><title>All</title></svg>true`)
	eval(`parse('<html xmlns="http://www.w3.org/1999/xhtml"><head><title>q</title></head><body><P/><p/></body></html>', "application/xhtml+xml").querySelector("p").tagName`, "p")
	eval(`{ const d = document.implementation.createDocument("", "list", null); const e = d.createElement("Entry"); e.setAttribute("Key", "a<b"); d.documentElement.append(e, "x"); text(d) }`, `<list><Entry Key="a&lt;b"/>x</list>`)
	eval(`{ let m; try { parse("", "text/plain") } catch (e) { m = e.name } m }`, "TypeError")
	// An icon that was loaded as XML and put into the page.
	eval(`{ const b = parse('<svg xmlns="http://www.w3.org/2000/svg"><path d="M0 0"/></svg>', "image/svg+xml"); document.body.append(document.importNode(b.documentElement, true)); document.body.lastChild.outerHTML }`, `<svg xmlns="http://www.w3.org/2000/svg"><path d="M0 0"></path></svg>`)
}
