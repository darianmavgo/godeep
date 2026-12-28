package devtools

import "testing"

// What isn't shown puts no line breaks into the text that scripts read.
func TestInnerTextOfHidden(t *testing.T) {
	like(t, "innertext", map[string]string{"/": `<!DOCTYPE html>
<p id=a>one<span hidden><div></div></span>two</p>
<div id=b><span>one</span><span style="display:none"><b style="display:flex">x</b></span><span>two</span></div>
<div id=c>one<i style="display:none"><b style="display:table"><u style="display:table-row"><s style="display:table-cell">x</s></u></b></i>two</div>
<div id=d>one<span style="visibility:hidden"><b style="display:block">x</b></span>two</div>
<div id=e>one<span style="display:none"><br></span>two</div>
<div id=f>one<span style="display:contents"><b style="display:block">x</b></span>two</div>
<div id=g>one<b style="position:absolute">x</b>two<b style="float:left">y</b>three</div>
<div id=h>one<b style="display:none"><p>x</p></b> two</div>
<div id=i>one<x-a></x-a>two</div>
<div id=j>one<b popover><p>x</p></b>two</div>
<div id=k style="display:flex"><span>one</span><b>two</b></div>
<div id=l>a<span style="display:inline-flex"><span>one</span><b>two</b></span>c</div>
<div id=m style="display:grid"><span>one</span>two<b>three</b></div>
<div id=n>one<b style="display:inline-block">x</b>two<br style="visibility:hidden">three</div>
<div id=o>one<b style="visibility:hidden;position:absolute">x</b>two<b style="display:none;float:left">x</b>three</div>
<div id=q>one<div style="visibility:hidden">x<p style="visibility:visible">y</p>z</div>two</div>
<script>document.querySelector("x-a").attachShadow({mode: "open"}).innerHTML = "<div style='display:none'><div>x</div></div><slot></slot>"</script>`},
		`Runtime.evaluate {"expression": "[...document.querySelectorAll('[id]')].map((e) => e.id + JSON.stringify(e.innerText)).join(' ')"}`,
		`Runtime.evaluate {"expression": "[...document.querySelectorAll('[id]')].map((e) => { if (e.id === 'q') return ''; getSelection().selectAllChildren(e); return e.id + JSON.stringify(String(getSelection())); }).join(' ')"}`,
	)
}

// Scripts read the text of the document, not that of shadow trees.
func TestInnerTextOfShadows(t *testing.T) {
	like(t, "innertextshadow", map[string]string{"/": `<!DOCTYPE html>
<div id=a>one<x-a></x-a>two</div>
<div id=b>one<x-b></x-b>two</div>
<div id=c>one<x-c>in</x-c>two</div>
<div id=d>one<x-d><b>x</b></x-d>two</div>
<x-e id=e>text</x-e>
<details id=g><summary>sum</summary>more</details><details id=h open><summary>sum</summary>more</details>
<div id=f>one<x-f>in</x-f>two</div>
<script>for (const [n, h] of Object.entries({
  a: "text", b: "<div>block</div>", c: "before<slot></slot>after", d: "<slot name=no></slot>none", e: "<div>first</div><slot></slot>", f: "<div><slot></slot></div>",
})) document.querySelector("x-" + n).attachShadow({mode: "open"}).innerHTML = h</script>`},
		`Runtime.evaluate {"expression": "[...document.querySelectorAll('[id]')].map((e) => e.id + JSON.stringify(e.innerText)).join(' ')"}`,
	)
}
