package devtools

import "testing"

// getEventListeners() in the console gives those of a node, by type.
func TestListenersOf(t *testing.T) {
	p := newProbe(t, `<button id=b onclick="1">x</button><i></i>`)
	p.call("Runtime.enable", "")
	p.eval(`h = { handleEvent() {} }; f = () => 1; b.addEventListener("keydown", f, { capture: true, once: true, passive: true });
		b.addEventListener("click", h); addEventListener("message", f); 1`, "")
	ask := func(src, want string) {
		t.Helper()
		if v := at(p.eval(src, `,"includeCommandLineAPI":true,"throwOnSideEffect":true`), "result"); at(v, "value") != want {
			t.Errorf("%s: %v, want %s", src, v, want)
		}
	}
	ask(`JSON.stringify(getEventListeners(b))`, `{"click":[{"useCapture":false,"passive":false,"once":false,"type":"click"},{"listener":{},"useCapture":false,"passive":false,"once":false,"type":"click"}],"keydown":[{"useCapture":true,"passive":true,"once":true,"type":"keydown"}]}`)
	ask(`(l => String([l.click[0].listener === b.onclick, l.click[1].listener === h, l.keydown[0].listener === f]))(getEventListeners(b))`, "true,true,true")
	ask(`JSON.stringify([getEventListeners(document.querySelector("i")), getEventListeners({}), Object.keys(getEventListeners(window))]) + getEventListeners()`, `[{},{},["message"]]undefined`)
	ask(`getEventListeners.toString()`, "function getEventListeners(node) { [Command Line API] }")
}
