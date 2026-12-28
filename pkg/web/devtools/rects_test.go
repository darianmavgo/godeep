package devtools

import (
	"fmt"
	"testing"
)

// An inline element that draws nothing itself has a rect for each part in it.
func TestRectsOfInline(t *testing.T) {
	like(t, "inlinerects", map[string]string{"/": `<!DOCTYPE html><style>body{margin:0;font:20px/20px monospace;width:400px}</style>
<div><span id=a>one</span></div>
<div><span id=b>one<b>two</b>three</span></div>
<div><span id=c>one<b><i>two</i>x</b>three</span></div>
<div><span id=d style="background:red">one<b>two</b>three</span></div>
<div><span id=e style="padding:1px">one<b>two</b>three</span></div>
<div><span id=f style="position:relative">one<b>two</b>three</span></div>
<div><span id=g style="outline:1px solid">one<b>two</b>three</span></div>
<div><span id=h>one<b style="background:red">two</b>three</span></div>
<div><span id=i>one<b style="display:inline-block">two</b>three</span></div>
<div style="width:60px"><span id=j>one two <b>three four</b> five</span></div>
<div><span id=k>one<img width=10 height=10>two</span></div>
<div><span id=l>one<br>two</span></div>
<div><span id=m></span><span id=n> </span><a id=o href=x>one<b>two</b></a></div>
<div><span id=p style="color:red;border:0 solid">one<b>two</b></span></div>
<div><span id=q style="margin:0 2px">one<b>two</b></span></div>
<div><span id=r style="opacity:.5">one<b>two</b></span></div>
<div><span id=s>one <b>two</b> three</span></div>
<div><span id=t><b>one</b> <b>two</b></span></div>
<div><span id=u>one<b> two </b>three </span>x</div>
<div><span id=v>one<b style="font-size:30px">two</b></span></div>
<div><span id=w>one<b style="margin-left:3px">two</b></span></div>
<div><span id=x>one<b style="vertical-align:2px">two</b></span></div>
<div><span id=y><i>one<b style="background:red">two</b></i>three</span></div>
<div style="width:80px"><span id=z>one <b>two three</b> <i>four</i> five six</span></div>
<div><span id=A>one=&#8203;"<b>two</b>"</span></div>`},
		`Runtime.evaluate {"expression": "[...document.querySelectorAll('span,a')].map((e) => e.id + JSON.stringify([...e.getClientRects()].map((r) => [Math.round(r.x), Math.round(r.y), Math.round(r.width)]))).join(' ')"}`,
	)
}

// The tools have the same parts of it, and its box model and highlight are of all of it.
func TestQuadsOfInline(t *testing.T) {
	script := []string{`DOM.enable {}`, `Overlay.enable {}`, `DOM.getDocument {"depth": -1}`}
	for _, sel := range []string{"a", "b", "c", "d", "e", "f"} {
		script = append(script, fmt.Sprintf(`Runtime.evaluate {"expression": "document.getElementById('%s').getBoundingClientRect().toJSON()", "returnByValue": true}`, sel))
	}
	for id := 7; id < 30; id++ {
		script = append(script, fmt.Sprintf(`DOM.getContentQuads {"nodeId": %d}`, id))
	}
	for _, id := range []int{15, 22, 24, 25, 28} {
		script = append(script, fmt.Sprintf(`DOM.getBoxModel {"nodeId": %d}`, id), fmt.Sprintf(`Overlay.getHighlightObjectForTest {"nodeId": %d}`, id))
	}
	like(t, "inlinequads", map[string]string{"/": `<!DOCTYPE html><style>body{margin:0;font:64px/64px monospace;width:1100px}</style><div><span id=a>one<b>two</b>three</span></div><div><span id=b>one<b style="background:red">two</b><br>three</span></div><div style="width:180px"><span id=c>one two <b>three four</b> five</span></div><div><span id=d style="padding:1px">one<b>two</b></span></div><div style="transform:translate(9px,3px)"><span id=e>one<b>two</b></span></div><div><span id=f>one <i>two</i></span></div>`}, script...)
}
