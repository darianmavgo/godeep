package content

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"godeep/pkg/web/fetch"
)

// w is the width scripts read back; T makes the page's elements anew.
const sheetPage = `<!DOCTYPE html><style id=s>#a { width: 1px }</style><link id=l rel=stylesheet href=/l.css><body><div id=a class=k></div><div id=b class=k></div><script>
const $ = (id) => document.getElementById(id), w = (id) => getComputedStyle($(id)).width;
const style = (text) => { const e = document.createElement("style"); if (text) e.textContent = text; document.head.append(e); return e; };
const thrown = (f) => { try { f(); return "nothing" } catch (e) { return e.name } };
</script>`

var sheetCases = []scriptCase{
	{"rules", `async()=>[$("s").sheet.cssRules.length, $("s").sheet.cssRules[0].selectorText, $("s").sheet.cssRules[0].style.width, $("l").sheet.cssRules.length].join()`, `1,#a,1px,2`},
	{"insert", `async()=>{const e=style();const i=e.sheet.insertRule("#a { width: 2px }");const r=[i,w("a"),e.sheet.cssRules.length];e.sheet.deleteRule(0);return r.concat(w("a"),e.sheet.cssRules.length).join()}`, `0,2px,1,1px,0`},
	{"insert order", `async()=>{const s=style().sheet;s.insertRule("#a { width: 2px }",0);s.insertRule("#a { width: 3px }",0);const r=[w("a")];s.insertRule("#a { width: 4px }",2);r.push(w("a"),s.cssRules[1].cssText);s.ownerNode.remove();return r.concat(w("a")).join()}`, `2px,4px,#a { width: 2px; },1px`},
	{"errors", `async()=>{const s=style().sheet;return [thrown(()=>s.insertRule("a{}",1)),thrown(()=>s.insertRule("nonsense")),thrown(()=>s.insertRule("a{} b{}")),thrown(()=>s.deleteRule(0)),s.cssRules.length].join()}`, `IndexSizeError,SyntaxError,SyntaxError,IndexSizeError,0`},
	{"media rule", `async()=>{const e=style(),s=e.sheet;s.insertRule("@media (min-width: 1px) { #a { width: 5px } }");s.insertRule("@media (min-width: 99999px) { #a { width: 6px } }",1);const r=[w("a"),s.cssRules[0].conditionText,s.cssRules[0].cssRules[0].selectorText];s.cssRules[0].insertRule("#a { width: 7px }",1);r.push(w("a"));e.remove();return r.join()}`, `5px,(min-width: 1px),#a,7px`},
	{"edit a rule", `async()=>{const e=style("#a { width: 2px }"),r=e.sheet.cssRules[0];r.style.width="8px";const o=[w("a")];r.style.setProperty("height","9px");o.push(getComputedStyle($("a")).height);r.selectorText="#b";o.push(w("a"),w("b"));e.remove();return o.join()}`, `8px,9px,1px,8px`},
	{"text set later", `async()=>{const e=style();e.textContent="#a { width: 2px }";const o=[w("a"),e.sheet.cssRules.length];e.firstChild.data="#a { width: 3px } b {}";o.push(w("a"),e.sheet.cssRules.length);e.append("#a { width: 4px }");o.push(w("a"));e.remove();return o.concat(w("a")).join()}`, `2px,1,3px,2,4px,1px`},
	{"document order", `async()=>{const e=document.createElement("style");e.textContent="#a { width: 2px }";$("s").before(e);const o=[w("a")];$("s").after(e);o.push(w("a"));e.remove();return o.join()}`, `1px,2px`},
	{"disabled", `async()=>{const e=style("#a { width: 2px }");e.disabled=true;const o=[w("a"),e.disabled];e.sheet.disabled=false;o.push(w("a"));e.remove();return o.join()}`, `1px,true,2px`},
	{"media attribute", `async()=>{const e=style("#a { width: 2px }");e.media="print";const o=[w("a")];e.media="all";o.push(w("a"));e.remove();return o.join()}`, `1px,2px`},
	{"disabled link", `async()=>{const o=[w("b")];$("l").disabled=true;o.push(w("b")!=="11px");$("l").disabled=false;return o.concat(w("b")).join()}`, `11px,true,11px`},
	{"adopted", `async()=>{const s=new CSSStyleSheet();s.replaceSync("#a { width: 2px }");const o=[w("a")];document.adoptedStyleSheets=[s];o.push(w("a"));s.insertRule("#a { width: 3px }",1);o.push(w("a"));const t=new CSSStyleSheet();await t.replace("#a { width: 4px }");document.adoptedStyleSheets.push(t);o.push(w("a"),document.adoptedStyleSheets.length);document.adoptedStyleSheets=[];return o.concat(w("a")).join()}`, `1px,2px,3px,4px,2,1px`},
	{"adopted errors", `async()=>[thrown(()=>{document.adoptedStyleSheets=[$("s").sheet]}),thrown(()=>{document.adoptedStyleSheets=[1]}),thrown(()=>$("s").sheet.replaceSync(""))].join()`, `NotAllowedError,TypeError,NotAllowedError`},
	{"shadow tree", `async()=>{const h=document.createElement("div");document.body.append(h);const r=h.attachShadow({mode:"open"});r.innerHTML="<style>p { width: 2px }</style><p></p>";const p=r.querySelector("p"),g=()=>getComputedStyle(p).width,o=[g()];const s=new CSSStyleSheet();s.replaceSync("p { width: 3px } #a { width: 99px }");r.adoptedStyleSheets=[s];o.push(g(),w("a"));r.querySelector("style").sheet.insertRule("p { height: 4px }",1);o.push(getComputedStyle(p).height);s.replaceSync("p { width: 5px }");o.push(g());h.remove();return o.join()}`, `2px,3px,1px,4px,5px`},
	{"styleSheets", `async()=>{const n=document.styleSheets.length,e=style("b {}"),o=[document.styleSheets.length-n,document.styleSheets.item(n)===e.sheet,e.sheet===e.sheet,e.sheet.ownerNode===e];const s=e.sheet;e.remove();return o.concat(e.sheet,document.createElement("style").sheet,s instanceof CSSStyleSheet).join()}`, `1,true,true,true,,,true`},
	{"import and keyframes", `async()=>{const e=style("@import url(x.css); @keyframes k { from { left: 0 } to { left: 1px } } @font-face { font-family: F; src: url(f) }"),r=e.sheet.cssRules,o=[r[0].type,r[0].href,r[1].name,r[1].cssRules.length,r[2].style.fontFamily];e.remove();return o.join()}`, `3,x.css,k,2,F`},
	{"as styled-components does", `async()=>{const e=style(),s=e.sheet;e.append("");for(let i=0;i<300;i++)s.insertRule(".sc"+i+" { width: "+i+"px }",s.cssRules.length);$("a").id="";$("b").className="sc250";const x=getComputedStyle($("b")).width;document.querySelector(".k").id="a";e.remove();return x+","+s.cssRules.length}`, `11px,300`},
}

func TestStyleSheets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/l.css" {
			w.Header().Set("Content-Type", "text/css")
			io.WriteString(w, "#b { width: 11px } b { width: 1px }")
			return
		}
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, sheetPage)
	}))
	defer srv.Close()
	runCases(t, srv.URL, sheetCases)
}

// The rules of another site's stylesheet can't be read, and still apply.
func TestStyleSheetOfAnotherSite(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css")
		if r.URL.Path == "/open.css" {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		}
		io.WriteString(w, "#a { width: 11px }")
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, `<!DOCTYPE html><link rel=stylesheet href="`+other.URL+`/a.css"><link rel=stylesheet crossorigin href="`+other.URL+`/open.css"><div id=a></div><script></script>`)
	}))
	defer srv.Close()
	runCases(t, srv.URL, []scriptCase{
		{"read", `async()=>{const [a,b]=document.styleSheets;let r;try{r=a.cssRules.length}catch(e){r=e.name}let i;try{i=a.insertRule("#a{width:1px}")}catch(e){i=e.name}return [r,i,b.cssRules.length,getComputedStyle(document.getElementById("a")).width].join()}`, `SecurityError,SecurityError,1,11px`},
	})
}

// While nothing says that the document may have changed, its sheets are as they were:
// a script that asks where a box is scrolled to relies on it.
func TestSheetsChecked(t *testing.T) {
	for _, stale := range []bool{false, true} { // whether the page waits for a layout
		t.Run(fmt.Sprint(stale), func(t *testing.T) { sheetsChecked(t, stale) })
	}
}

func sheetsChecked(t *testing.T, stale bool) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/l.css" {
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, sheetPage)
		}
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL, Options{Fetcher: fetch.New()})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	told := 0
	for _, js := range []string{
		`$("a").scrollTop`,
		`$("a").textContent = "x"`,
		`globalThis.e = style("#a { width: 2px }")`,
		`e.firstChild.data = "#a { width: 3px }"`,
		`e.firstChild.appendData(" b {}")`,
		`e.append("i {}")`,
		`e.normalize()`,
		`e.innerHTML = "u {}"`,
		`e.media = "print"`,
		`e.setAttribute("media", "all")`,
		`e.removeAttribute("media")`,
		`e.sheet.insertRule("q {}")`,
		`$("l").disabled = true`,
		`$("l").removeAttribute("disabled")`,
		`document.body.append(e)`,
		`globalThis.box = document.createElement("div"); box.append(e)`,
		`e.textContent = "s {}"`,
		`document.body.append(box)`,
		`box.innerHTML = ""`,
		`globalThis.root = box.attachShadow({mode: "open"}); root.innerHTML = "<style>p { width: 2px }</style><p>"; 0`,
		`root.firstChild.firstChild.data = "p { width: 3px }"`,
		`root.firstChild.media = "print"`,
		`root.firstChild.remove()`,
		`box.remove()`,
		`document.body.append(box)`,
		`box.className = "some"`,
		`$("a").append(box)`,
		`globalThis.f = new DocumentFragment(); f.append(document.createElement("p"), style("#a { width: 6px }")); $("a").append(f)`,
		`$("a").lastChild.className = "other"`,
		`$("a").replaceChildren()`,
		`$("s").replaceChildren("#a { width: 5px }")`,
		`$("s").remove()`,
		`$("a").hidden = true`,
		`$("a").append(document.createElement("p"))`,
	} {
		p.RefreshStyles()
		p.ensureBox()
		p.checkSheets()
		p.sheets.dirty, p.sheets.stirred = false, false
		p.boxDirty = stale
		if _, err := p.EvalConsole(js); err != nil {
			t.Fatal(js, err)
		}
		if !p.sheets.checked {
			told++
			continue
		}
		p.sheets.dirty, p.sheets.stirred = false, false
		if p.checkSheets(); p.sheets.dirty || p.sheets.stirred {
			t.Errorf("%s changes a sheet and nothing says so", js)
		}
	}
	if told != 12 { // coming and going is seen to at once
		t.Errorf("%d changes in place were noticed", told)
	}
	if p.checkSheets(); !p.sheets.checked {
		t.Error("the sheets are checked again and again")
	}
}
