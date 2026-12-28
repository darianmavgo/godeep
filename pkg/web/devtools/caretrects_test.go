package devtools

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestCaretRects compares where empty ranges are in a text, by which the Console's editor
// knows on what line its caret is, with testdata/caretrects.txt, what Chromium 162 measured.
func TestCaretRects(t *testing.T) {
	at := site(t, map[string]string{"/": `<!DOCTYPE html><meta charset=utf-8><style>body { margin: 10px; font: 20px/30px Arial } div { width: 200px } pre { margin: 0; font: 16px/20px "Courier New" }</style>
<div id=plain>ab</div><div id=spaces>  a   b  </div><div id=wraps style="width:60px">many words here</div><div id=long style="width:40px;overflow-wrap:anywhere">abcdefghij</div>
<pre id=pre>x
y </pre><pre id=ends>a
</pre><div id=parts>one <b>two</b> three</div><div id=right dir=rtl>abc</div><div id=hebrew dir=rtl>אבג</div>
<div id=blank> <b>x</b> </div><div id=none style="display:none">ab</div><div id=big style="text-transform:uppercase">ab</div><div id=pair>a😀b</div><div id=mid style="text-align:center">ab</div>
<div id=box style="width:80px;height:30px;overflow:auto">some words that scroll</div><div id=br>a<br>b</div><span id=in>in a line</span>`})
	compareWith(t, "testdata/caretrects.txt", at, func(b interface{ do(m, p string) []string }) string {
		script, _ := json.Marshal(`(() => { box.scrollTop = 30; const out = [], n = (v) => Math.round(v * 2) / 2;
for (const e of document.querySelectorAll("[id]")) for (const w = document.createTreeWalker(e, 4); w.nextNode();) {
  const t = w.currentNode, l = [];
  for (let i = 0; i <= t.length; i++) { if (t.data.charCodeAt(i) >> 10 === 0x37) continue; const r = document.createRange(); r.setStart(t, i); const b = r.getBoundingClientRect(); l.push(i + ":" + ([...r.getClientRects()].map((r) => [r.x, r.y, r.width, r.height].map(n).join(" ")).join(" + ") || "none") + (r.getClientRects().length ? "" : " " + b.x + " " + b.height)); }
  out.push(e.id + " " + JSON.stringify(t.data), ...l);
}
const r = document.createRange(); r.setStart(plain, 0); out.push("in an element " + r.getClientRects().length); r.setStart(plain, 1); out.push(r.getClientRects().length); return out.join("\n"); })()`)
		var v struct {
			Result struct{ Result struct{ Value string } }
		}
		for _, m := range b.do("Runtime.evaluate", `{"returnByValue":true,"expression":`+string(script)+`}`) {
			if strings.Contains(m, `"value"`) {
				_ = json.Unmarshal([]byte(m), &v)
				if v.Result.Result.Value == "" {
					_ = json.Unmarshal([]byte(m), &v.Result)
				}
				return v.Result.Result.Value + "\n"
			}
			t.Log(m)
		}
		return ""
	})
}
