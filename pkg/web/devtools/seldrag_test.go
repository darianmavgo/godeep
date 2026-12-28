package devtools

import (
	"fmt"
	"testing"
)

// Text in an editable element is selected with the mouse also where something around it
// can be dragged, and in a shadow tree. The space after a word is left out: Chromium takes it along on
// Windows only.
func TestSelectInEditable(t *testing.T) {
	page := func(tree string) string {
		return `<!DOCTYPE html><style>body{margin:0}</style><div id=h></div><script>
let r = document; const add = (s) => { if (!s.startsWith("#")) return document.body.insertAdjacentHTML("beforeend", s); (r = h.attachShadow({mode: "open"})).innerHTML = s.slice(1); };
const said = []; for (const e of ["dragstart", "selectstart"]) addEventListener(e, () => said.push(e));
add(` + "`" + tree + "`" + `); const e = r.querySelector("#e"); e.focus();
const tell = () => JSON.stringify([String(r.getSelection()).trim(), String(getSelection()).trim(), r.getSelection().type, said.join()]);</script>`
	}
	const style = `font:20px/20px monospace;white-space:pre;width:400px`
	mouse := func(typ string, x, n int) string {
		return fmt.Sprintf(`Input.dispatchMouseEvent {"type": %q, "x": %d, "y": 10, "button": "left", "buttons": 1, "clickCount": %d}`, typ, x, n)
	}
	for i, tree := range []string{
		`<div id=e contenteditable style="` + style + `">one second third</div>`,
		`#<div id=e contenteditable style="` + style + `">one second third</div>`,
		`<div draggable=true><div id=e contenteditable style="` + style + `">one second third</div></div>`,
		`#<div draggable=true><div id=e contenteditable style="` + style + `">one second third</div></div>`,
		`#<div draggable=true style="user-select:none"><span id=e contenteditable=plaintext-only style="` + style + `">one second third</span></div>`,
	} {
		like(t, fmt.Sprintf("selecteditable%d", i), map[string]string{"/": page(tree)},
			mouse("mousePressed", 60, 1), mouse("mouseReleased", 60, 1), mouse("mousePressed", 60, 2), mouse("mouseReleased", 60, 2),
			`Runtime.evaluate {"expression": "tell()"}`,
			mouse("mousePressed", 200, 1), mouse("mouseReleased", 200, 1),
			mouse("mousePressed", 45, 1), mouse("mouseMoved", 80, 1), mouse("mouseMoved", 109, 1), mouse("mouseReleased", 109, 1),
			`Runtime.evaluate {"expression": "tell()"}`)
	}
}
