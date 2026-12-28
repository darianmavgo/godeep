package content

import (
	"context"
	"testing"

	"github.com/darianmavgo/gomium/web/dom"
)

// The wanted values are what Chrome says for the same page.
func TestShadowTreeStyles(t *testing.T) {
	p, err := LoadHTMLWithOptions(context.Background(), "https://example.test/", `<!doctype html>
<style>.own b{color:green} x-p::part(lab){color:red} x-p.big::part(lab){color:blue} x-d:not(:defined){color:pink} #two{border-top-width:3px}</style>
<x-a id=one><b>x</b><i slot=s>y</i></x-a><x-a id=two class=own open><b>x</b></x-a><x-p id=p></x-p><x-d id=d>z</x-d>
<x-t id=t><template shadowrootmode=open><style>:host{display:block} h3{color:teal}</style><h3><slot name=t>none</slot></h3></template><i slot=t>w</i></x-t>
<x-m id=m><button slot=button>b</button><div slot=drop>menu</div></x-m>
<script>
const mk = (e, html) => { e.attachShadow({mode: "open"}).innerHTML = html; };
for (const e of [one, two]) mk(e, "<style>:host{border-top:1px solid;display:block} :host([open]){margin-top:7px} :host(.own) p{color:navy} ::slotted(b){color:red;font-weight:900} slot[name=s]{color:crimson}</style><p><slot></slot></p><slot name=s></slot>");
mk(p, "<style>span{color:black}</style><span part='lab other'>l</span>");
mk(m, "<slot name=button></slot><slot name=drop hidden></slot>");
customElements.define("x-d", class extends HTMLElement {});
var told = [];
one.shadowRoot.addEventListener("slotchange", (e) => told.push(e.target.name + e.target.assignedElements().length));
</script>`, Options{ViewportWidth: 800})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const css = `const c = (e, k) => getComputedStyle(e)[k]; `
	for _, q := range [][2]string{
		{`c(two, "borderTopWidth") + c(two, "marginTop") + c(one, "marginTop") + c(one, "borderTopWidth")`, `3px7px0px1px`},
		{`c(one.querySelector("b"), "color") + c(two.querySelector("b"), "color") + c(two.querySelector("b"), "fontWeight")`, `rgb(255, 0, 0)rgb(0, 128, 0)900`},
		{`c(two.shadowRoot.querySelector("p"), "color") + c(one.querySelector("i"), "color")`, `rgb(0, 0, 128)rgb(220, 20, 60)`},
		{`c(p.shadowRoot.querySelector("span"), "color") + c(d, "color")`, `rgb(255, 0, 0)rgb(0, 0, 0)`},
		{`t.shadowRoot.mode + t.childNodes.length + c(t.querySelector("i"), "color") + t.querySelector("i").assignedSlot.name`, `open1rgb(0, 128, 128)t`},
		{`m.querySelector("div").getBoundingClientRect().height + "," + told`, `0,1,s1`},
		{`(two.removeAttribute("open"), two.className = "", p.className = "big", m.shadowRoot.querySelector("[hidden]").hidden = false,
			c(two, "marginTop") + c(two.shadowRoot.querySelector("p"), "color") + c(two.querySelector("b"), "color") + c(p.shadowRoot.querySelector("span"), "color") + (m.querySelector("div").getBoundingClientRect().height > 0))`,
			`0pxrgb(0, 0, 0)rgb(255, 0, 0)rgb(0, 0, 255)true`},
		{`(one.querySelector("b").slot = "s", c(one.querySelector("b"), "fontStyle") + one.shadowRoot.querySelectorAll("slot")[1].assignedNodes().length)`, `normal2`},
	} {
		got, err := p.EvalConsole(`(() => { ` + css + `return String(` + q[0] + `) })()`)
		if err != nil || got != `"`+q[1]+`"` {
			t.Errorf("%s = %v, %v; want %s", q[0], got, err, q[1])
		}
	}
}

// Pictures in a shadow tree that comes with the page are fetched.
func TestShadowTreePictures(t *testing.T) {
	const pic = `data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='20' height='10'%3E%3Crect width='20' height='10' fill='red'/%3E%3C/svg%3E`
	page, err := LoadHTMLWithOptions(context.Background(), "https://example.org/", `<div><template shadowrootmode=open><style>i{display:block;width:9px;height:9px;background:navy;mask-image:url("`+pic+`")}</style><img src="`+pic+`"><i></i></template></div>`, Options{ViewportWidth: 800})
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close()
	root := page.Doc.Children[0]
	page.Doc.Walk(func(n *dom.Node) {
		if n.ShadowRoot != nil {
			root = n.ShadowRoot
		}
	})
	root.Walk(func(n *dom.Node) {
		if n.Tag == "img" && page.Replaced[n] == nil {
			t.Error("no picture in the img")
		}
		if n.Tag == "i" && page.Styles[n].Masks[0].Img == nil {
			t.Error("no mask")
		}
	})
}

// A component's rules reach parts of itself through its host. The wanted values
// are what Chrome says.
func TestPartOfOwnHost(t *testing.T) {
	p, err := LoadHTMLWithOptions(context.Background(), "https://example.test/", `<!doctype html>
<style>x-p.far::part(a){left:5px}</style><x-p id=o class=far on></x-p>
<script>
o.attachShadow({mode: "open"}).innerHTML = "<style>:host::part(a){top:1px;margin-bottom:48px} x-p::part(a){right:9px} :host([on])::part(a){bottom:4px} :host::part(b){top:7px} p:host::part(a){top:3px} :host::part(a){color:red} #q{color:blue} :host([far]) i{color:green}</style><p id=q part='a c'>x</p><i>y</i>";
const q = o.shadowRoot.querySelector("p");
</script>`, Options{ViewportWidth: 800})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const css = `const c = (e) => ["top", "bottom", "left", "right", "marginBottom"].map((k) => getComputedStyle(e)[k]).join(" "); `
	for _, q := range [][2]string{
		{`getComputedStyle(q).color`, `rgb(0, 0, 255)`}, // its own rule is more specific
		{`c(q)`, `1px 4px 5px auto 48px`},
		{`c(o.shadowRoot.querySelector("i"))`, `auto auto auto auto 0px`},
		{`(o.removeAttribute("on"), c(q))`, `1px auto 5px auto 48px`},
		{`(o.setAttribute("far", ""), getComputedStyle(o.shadowRoot.querySelector("i")).color)`, `rgb(0, 128, 0)`},
		{`(q.setAttribute("part", "b"), c(q))`, `7px auto auto auto 16px`},
	} {
		got, err := p.EvalConsole(`(() => { ` + css + `return String(` + q[0] + `) })()`)
		if err != nil || got != `"`+q[1]+`"` {
			t.Errorf("%s = %v, %v; want %s", q[0], got, err, q[1])
		}
	}
}

// ::slotted() is also about what comes to a slot through the slot of another
// tree around it. The wanted values are what Chrome says.
func TestSlotInSlot(t *testing.T) {
	p, err := LoadHTMLWithOptions(context.Background(), "https://example.test/", `<!doctype html>
<x-o id=o><b id=b slot=s>x</b><i id=i>y</i></x-o>
<script>
o.attachShadow({mode: "open"}).innerHTML = "<style>slot::slotted(b){top:1px} .in::slotted(b){left:9px}</style><x-n><slot name=s></slot></x-n><slot></slot>";
const n = o.shadowRoot.querySelector("x-n");
const before = getComputedStyle(b).fontWeight + getComputedStyle(b).top;
n.attachShadow({mode: "open"}).innerHTML = "<style>:host{display:flex} ::slotted(*){flex:1 1 50%;color:red} .in::slotted(b){right:3px} ::slotted([name]){bottom:4px}</style><slot class=in></slot>";
</script>`, Options{ViewportWidth: 800})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const css = `const c = (e, ...k) => k.map((k) => getComputedStyle(e)[k]).join(" "); `
	for _, q := range [][2]string{
		{`before`, `7001px`},
		{`c(b, "color", "flexBasis", "top", "left", "right", "bottom") + "," + c(i, "color", "flexBasis")`, `rgb(255, 0, 0) 50% 1px auto 3px auto,rgb(0, 0, 0) auto`},
		{`(n.shadowRoot.querySelector("slot").className = "", c(b, "right", "flexBasis"))`, `auto 50%`},
		{`(b.slot = "", c(b, "color", "top"))`, `rgb(0, 0, 0) 1px`},
	} {
		got, err := p.EvalConsole(`(() => { ` + css + `return String(` + q[0] + `) })()`)
		if err != nil || got != `"`+q[1]+`"` {
			t.Errorf("%s = %v, %v; want %s", q[0], got, err, q[1])
		}
	}
}
