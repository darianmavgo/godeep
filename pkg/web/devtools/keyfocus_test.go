package devtools

import "testing"

// A key types into what has the focus once scripts have heard of it.
func TestKeyMovesFocus(t *testing.T) {
	const down, up = `Input.dispatchKeyEvent {"type": "keyDown", "key": "c", "code": "KeyC", "text": "c", "windowsVirtualKeyCode": 67}`, `Input.dispatchKeyEvent {"type": "keyUp", "key": "c", "code": "KeyC", "windowsVirtualKeyCode": 67}`
	take := `Runtime.evaluate {"expression": "var s = said.join(' '); said = []; s"}`
	from := func(id, to string) string {
		return `Runtime.evaluate {"expression": "` + id + `.focus(); go = ` + to + `; said = []; 0"}`
	}
	like(t, "keyfocus", map[string]string{"/": `<!DOCTYPE html><div id=box tabindex=0>box</div><input id=a><input id=b><div id=e contenteditable></div><button id=k>k</button><script>
var said = [], go = null;
for (const type of ["keydown", "keypress", "keyup", "beforeinput", "input", "click"])
  document.addEventListener(type, (e) => {
    said.push(type + ":" + e.target.id + "=" + (e.target.value || e.target === e.currentTarget.body ? e.target.value : e.target.textContent));
    if (type === "keydown" && go) { const g = go; go = null; g(); }
  }, true);
</script>`},
		`Page.bringToFront {}`,
		from("box", "() => a.focus()"), down, up, take,
		from("a", "() => b.focus()"), down, up, take,
		from("b", "() => e.focus()"), down, up, take,
		from("e", "() => box.focus()"), down, up, take,
		from("a", "() => a.blur()"), down, up, take,
		from("box", "() => k.focus()"), `Input.dispatchKeyEvent {"type": "keyDown", "key": "Enter", "code": "Enter", "text": "\r", "windowsVirtualKeyCode": 13}`, take,
	)
}
