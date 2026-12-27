package devtools

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

const plainPage = `<!DOCTYPE html><html lang="en"><head><title>One</title><link rel="x" href="y"></head>
<body class="a b"> <!-- note --> <h1 id="top" CLASS="b c">Head <b>bold</b></h1>
<ul><li>1</li><li><a href="#x">2</a></li><li> </li></ul>
<svg viewBox="0 0 1 1"><a xlink:href="#q"></a><linearGradient></linearGradient></svg>
<template><p>in</p></template><p></p></body></html>`

func TestDocument(t *testing.T) {
	like(t, "document", map[string]string{"/": plainPage},
		`DOM.disable`,
		`DOM.requestChildNodes {"nodeId":1}`,
		`DOM.pushNodesByBackendIdsToFrontend {"backendNodeIds":[1]}`,
		`DOM.getFlattenedDocument`,
		`DOM.enable`,
		`DOM.getDocument`,
		`DOM.requestChildNodes {"nodeId":5}`,
		`DOM.requestChildNodes {"nodeId":5,"depth":2}`,
		`DOM.requestChildNodes {"nodeId":5,"depth":0}`,
		`DOM.requestChildNodes {"nodeId":999}`,
		`DOM.querySelector {"nodeId":1,"selector":"li a"}`,
		`DOM.querySelector {"nodeId":1,"selector":"none"}`,
		`DOM.querySelector {"nodeId":1,"selector":"a["}`,
		`DOM.querySelector {"nodeId":2,"selector":"a"}`,
		`DOM.querySelector {"nodeId":999,"selector":"a"}`,
		`DOM.querySelectorAll {"nodeId":1,"selector":"li, svg a"}`,
		`DOM.getAttributes {"nodeId":5}`,
		`DOM.getAttributes {"nodeId":1}`,
		`DOM.getOuterHTML {"nodeId":5}`,
		`DOM.getOuterHTML {"nodeId":1}`,
		`DOM.describeNode {"nodeId":5}`,
		`DOM.describeNode {"nodeId":5,"depth":-1}`,
		`DOM.describeNode {"backendNodeId":"B2"}`,
		`DOM.describeNode {"backendNodeId":99999}`,
		`DOM.describeNode`,
		`DOM.getDocument {"depth":-1}`,
		`DOM.getDocument {"depth":1}`,
		`DOM.pushNodeByPathToFrontend {"path":"1,HTML,1,BODY,1,H1,1,B"}`,
		`DOM.pushNodeByPathToFrontend {"path":"1,HTML,1,DIV"}`,
		`DOM.getFlattenedDocument {"depth":2}`,
		`DOM.disable`,
		`DOM.enable {"includeWhitespace":"all"}`,
		`DOM.getDocument {"depth":3}`,
	)
}

const treesPage = `<!DOCTYPE html><style>.q::before { content: "x" } .q::after { content: "" } i::after { content: none }</style>
<div id="host"><template shadowrootmode="open"><slot name="one">none</slot><p>shade</p><slot></slot></template><b slot="one">1</b>two<i>3</i></div>
<div id="shut"><template shadowrootmode="closed"><em>dark</em></template></div>
<p class="q">text</p><iframe src="/in"></iframe>`

func TestTrees(t *testing.T) {
	like(t, "trees", map[string]string{"/": treesPage, "/in": `<html><base href="/other/"><p class=x>inside<iframe srcdoc="<b>deep</b>"></iframe>`},
		`DOM.enable`,
		`DOM.getDocument`,
		`DOM.requestChildNodes {"nodeId":4,"depth":-1}`,
		`DOM.getDocument {"depth":-1,"pierce":true}`,
		`DOM.getDocument {"depth":-1}`,
		`DOM.getDocument`,
		`DOM.pushNodeByPathToFrontend {"path":"1,HTML,1,BODY,3,IFRAME,d,#document,0,HTML,1,BODY,0,P"}`,
		`DOM.pushNodeByPathToFrontend {"path":"1,HTML,1,BODY,0,DIV,a,#document-fragment,1,P"}`,
		`DOM.getFrameOwner {"frameId":"F2"}`,
		`DOM.getFrameOwner {"frameId":"F1"}`,
		`DOM.getFrameOwner {"frameId":"x"}`,
	)
}

const livePage = `<!DOCTYPE html><style>.q::before { content: "x" } .big { width: 50px; height: 50px; overflow: auto }</style>
<body><div id="a"><p>one</p><p>two</p><p>three</p></div><div id="b"><i>x</i></div><div id="c"></div><div id="d"><b></b><b></b></div>
<script>a = document.getElementById("a"); b = document.getElementById("b"); c = document.getElementById("c"); d = document.getElementById("d")</script>`

// Each step changes one thing: the client is told of it as Chromium does.
func TestLive(t *testing.T) {
	like(t, "live", map[string]string{"/": livePage, "/in": `<p>in</p>`, "/in2": `<p>in2</p>`},
		`run a.id = "early"; a.id = "a"`,
		`DOM.enable`,
		`DOM.getDocument`,
		`DOM.requestChildNodes {"nodeId":5}`,
		`run a.setAttribute("title", "t")`,
		`run a.setAttribute("title", "t")`,
		`run a.title = "u"`,
		`run a.removeAttribute("title")`,
		`run d.append(document.createElement("b"))`,
		`run d.firstChild.remove()`,
		`run c.textContent = "word"`,
		`run c.textContent = ""`,
		`DOM.requestChildNodes {"nodeId":6}`,
		`run a.prepend(a.lastChild)`,
		`run a.children[1].remove()`,
		`run a.insertBefore(document.createElement("em"), a.children[1])`,
		`run a.children[1].innerHTML = "<u>deep</u>"`,
		`run a.append("  ")`,
		`run a.lastChild.data = "now"`,
		`run a.lastChild.data = " "`,
		`run a.className = "q"`,
		`run a.className = ""`,
		`run c.attachShadow({mode: "open"})`,
		`run c.shadowRoot.innerHTML = "<slot></slot>"`,
		`DOM.getDocument {"depth":-1,"pierce":true}`,
		`run c.append(document.createElement("s"))`,
		`run b.className = "big"`,
		`run b.innerHTML = "<div style='height: 200px'></div>"`,
		`run document.body.append(document.createElement("template"))`,
		`run document.head.append(document.createElement("title"))`,
		`run document.title = "new"`,
		`run a.remove()`,
		`run c.append(a)`,
		`DOM.disable`,
		`run a.id = "z"`,
	)
}

func TestLiveFrames(t *testing.T) {
	like(t, "liveframes", map[string]string{"/": `<!DOCTYPE html><div id=b></div><script></script>`, "/in": `<p>in</p>`, "/in2": `<p>in2</p>`},
		`DOM.enable`,
		`DOM.getDocument {"depth":-1}`,
		`load b.innerHTML = "<iframe src=/in></iframe>"`,
		`DOM.getDocument {"depth":-1,"pierce":true}`,
		`run frames[0].document.body.append("!")`,
		`load b.firstChild.src = "/in2"`,
		`DOM.getDocument {"depth":-1,"pierce":true}`,
		`run frames[0].document.body.append("!")`,
		`run b.firstChild.remove()`,
	)
}

// A frame whose document comes after the client got the tree goes and comes anew with
// it, in that order. So does Chromium's, which tells of it before the document is parsed.
func TestLateFrame(t *testing.T) {
	o := newOwn(t, site(t, map[string]string{"/": `<!DOCTYPE html><div id=b></div><script></script>`, "/slow": `<p>in</p>`, "/slow2": `<p>in2</p>`})+"/")
	for i, script := range []string{`b.innerHTML = "<iframe src=/slow></iframe>"`, `b.firstChild.src = "/slow2"`, `b.firstChild.src = "/slow"`} {
		o.begin(script)
		o.do("DOM.getDocument", `{"depth":-1,"pierce":true}`)
		n := o.b.page.Doc.First("iframe")
		was, in := o.s.Nodes().Known(n), o.s.Nodes().Known(n.Parent)
		var got []string
		for _, m := range o.late() {
			var v struct {
				Method string
				Params struct {
					Parent int `json:"parentNodeId"`
					ID     int `json:"nodeId"`
					Node   struct {
						ID  int `json:"nodeId"`
						Doc struct {
							URL string `json:"documentURL"`
						} `json:"contentDocument"`
					}
				}
			}
			if err := json.Unmarshal([]byte(m), &v); err != nil {
				t.Fatal(err)
			}
			p := v.Params
			got = append(got, fmt.Sprint(v.Method, " ", p.Parent == in, p.ID == was, p.Node.ID == o.s.Nodes().Known(n), strings.TrimPrefix(p.Node.Doc.URL, strings.TrimSuffix(o.b.page.URL, "/"))))
		}
		want := []string{"DOM.childNodeRemoved true true false", "DOM.childNodeInserted true false true/slow" + []string{"", "2", ""}[i]}
		if !slices.Equal(got, want) {
			t.Errorf("%s:\n got %q\nwant %q", script, got, want)
		}
	}
}

// The tools ask a shadow root for the selection in it when something is unfolded.
func TestShadowSelection(t *testing.T) {
	is := func(root string) string {
		return `Runtime.evaluate {"returnByValue": true, "expression": "((s, n) => [s.type, s.rangeCount, s.isCollapsed, s.direction, n(s.anchorNode), s.anchorOffset, n(s.focusNode), s.focusOffset, s.containsNode(i), s.containsNode(j), String(s), s === ` + root + `.getSelection()].join())(` + root + `.getSelection(), (n) => n && (n.id || n.nodeName))"}`
	}
	all := []string{`DOM.getDocument`}
	for _, sel := range []string{
		`getSelection().removeAllRanges()`,
		`getSelection().setBaseAndExtent(i.firstChild, 1, i.firstChild, 3)`,
		`getSelection().setBaseAndExtent(i.firstChild, 3, i.firstChild, 1)`,
		`getSelection().collapse(i.firstChild, 2)`,
		`getSelection().setBaseAndExtent(j.firstChild, 0, j.firstChild, 2)`,
		`getSelection().setBaseAndExtent(p.firstChild, 0, p.firstChild, 2)`,
	} {
		all = append(all, `run `+sel, is(`outer`), is(`inner`))
	}
	like(t, "shadowselection", map[string]string{"/": `<!DOCTYPE html><p id=p>light</p><div id=h></div><script>
outer = h.attachShadow({ mode: "open" }); outer.innerHTML = "<i id=i>text</i><span id=b></span>"; i = outer.firstChild;
inner = outer.lastChild.attachShadow({ mode: "open" }); inner.innerHTML = "<u id=j>deep</u>"; j = inner.firstChild;
</script>`}, append(all, `Runtime.evaluate {"returnByValue": true, "expression": "[ShadowRoot.prototype.hasOwnProperty('getSelection'), ShadowRoot.prototype.getSelection.length].join()"}`)...)
}
