package devtools

import (
	"fmt"
	"testing"
)

// TestSelectOverText: what a drag selects that begins or ends in a box without text that lies
// over other text (but for the empty line that Chromium has after a last paragraph), and where a fixed box in a fixed box is.
func TestSelectOverText(t *testing.T) {
	const page = `<!doctype html><title>t</title><style>
body { margin: 0; font: 16px/20px Arial }
p { margin: 0 }
#over { position: absolute; left: 20px; top: 25px; width: 60px; height: 60px; background: teal }
#hand { position: absolute; left: 25px; top: 5px; width: 10px; height: 25px }
#note { position: absolute; left: 200px; top: 25px; width: 80px; height: 60px }
#mid { position: absolute; left: 0; top: 150px; width: 200px; height: 100px; contain: layout }
#wrap { position: fixed; padding-left: 10px; left: -10px; height: 90px }
#fix { position: fixed; top: 50px; left: 10px; width: 9px; height: 9px }
</style><p>First line of the text here, long enough<p>Second line of the text here, long enough<p>Third line of the text here, long enough<p>Fourth line of the text here, long enough
<div id=over><div id=hand></div></div><div id=note>Words</div>
<div id=mid><div id=wrap><div id=fix></div></div></div>`
	steps := []string{"run document.title = [...document.querySelectorAll('#wrap, #fix')].map((e) => { const r = e.getBoundingClientRect(); return [r.x, r.y] }).join(' ')", `DOM.getOuterHTML {"nodeId":"$title"}`}
	for _, d := range [][4]int{{50, 40, 65, 55}, {50, 70, 70, 80}, {50, 40, 150, 50}, {150, 30, 50, 60}, {170, 30, 50, 100}, {50, 70, 5, 70}, {210, 60, 50, 60}, {210, 70, 270, 80}} {
		for i, kind := range []string{"Pressed", "Moved", "Moved", "Released"} {
			at := d[:2]
			if i > 0 {
				at = d[2:]
			}
			held := 1
			if kind == "Released" {
				held = 0
			}
			steps = append(steps, fmt.Sprintf(`Input.dispatchMouseEvent {"type":"mouse%s","x":%d,"y":%d,"button":"left","buttons":%d,"clickCount":1}`, kind, at[0], at[1], held))
		}
		steps = append(steps, fmt.Sprintf("run document.title = '%v ' + JSON.stringify(getSelection().toString().trimEnd())", d), `DOM.getOuterHTML {"nodeId":"$title"}`, "run getSelection().empty()")
	}
	stylesLike(t, "overtext", map[string]string{"/": page}, steps...)
}
