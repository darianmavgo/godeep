package devtools

import (
	"fmt"
	"testing"
)

// TestKeysOnChoices has a client's keys choose in drop-downs, lists and sliders, also in a
// frame, as the person's own do.
func TestKeysOnChoices(t *testing.T) {
	const heard = `<script>top.log ??= []; for (const t of ["keydown", "keypress", "input", "change", "keyup"]) addEventListener(t, (e) => top.log.push(t + " " + (e.key ?? e.target.value)), true);</script>`
	key := func(name, text string, code int) []string {
		down := "rawKeyDown"
		if text != "" {
			down = "keyDown"
		}
		return []string{
			fmt.Sprintf(`Input.dispatchKeyEvent {"type":%q,"key":%q,"code":%q,"windowsVirtualKeyCode":%d,"text":%q}`, down, name, name, code, text),
			fmt.Sprintf(`Input.dispatchKeyEvent {"type":"keyUp","key":%q,"code":%q,"windowsVirtualKeyCode":%d}`, name, name, code),
		}
	}
	const said = `Runtime.evaluate {"expression":"log.splice(0).join(', ')"}`
	var steps []string
	for _, on := range []string{"document.querySelector('#menu')", "document.querySelector('#list')", "document.querySelector('#slide')", "document.querySelector('#off')"} {
		steps = append(steps, `Runtime.evaluate {"expression":"document.activeElement.blur(); `+on+`.focus(); log.length = 0"}`)
		for _, k := range [][]string{key("ArrowDown", "", 40), key("End", "", 35), key("ArrowUp", "", 38), key("Home", "", 36), key("Backspace", "", 8)} {
			steps = append(append(steps, k...), said)
		}
	}
	steps = append(steps, `Input.dispatchMouseEvent {"type":"mousePressed","x":60,"y":215,"button":"left","buttons":1,"clickCount":1}`, `Input.dispatchMouseEvent {"type":"mouseReleased","x":60,"y":215,"button":"left","clickCount":1}`, `Runtime.evaluate {"expression":"log.length = 0"}`)
	for _, k := range [][]string{key("Home", "", 36), key("ArrowRight", "", 39), key("t", "t", 84), key("PageUp", "", 33)} { // on the slider in the frame
		steps = append(append(steps, k...), said)
	}
	like(t, "keysonchoices", map[string]string{
		"/":   `<!doctype html><title>x</title>` + heard + `<select id=menu><option>One<option>Two<option disabled>Off<option>Three</select><select id=list size=3><option>One<option>Two<option>Three</select><input id=slide type=range min=0 max=10 value=5 step=2><select id=off><option>One</select><iframe src=/in style="position:absolute;left:0;top:200px;border:0;width:300px"></iframe>`,
		"/in": `<!doctype html>` + heard + `<input type=range min=0 max=10 style="position:absolute;left:0;top:0;width:200px;height:30px;margin:0">`,
	}, steps...)
}
