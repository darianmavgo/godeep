package devtools

import "testing"

// The person works in the developer tools: nothing in the page has the focus, and its
// active element stays. "Emulate a focused page" gives it back. The answers are those of
// Chromium 162, by clicks in its tools.
func TestPageFocus(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<!doctype html><input id=i autofocus value=a><input id=k><iframe id=f src="/in"></iframe><script>
log = []; for (const t of ["focus", "blur", "focusin", "focusout", "change"]) addEventListener(t, e => log.push(t + "@" + (e.target === window ? "window" : e.target.id)), true);
said = () => { const l = log.join(" "), d = f.contentDocument; log.length = 0; return [document.hasFocus(), document.activeElement.id, document.querySelectorAll(":focus").length, document.querySelectorAll(":focus-visible").length, d.hasFocus(), d.querySelectorAll(":focus").length, l].join() }</script>`,
		"/in": `<input id=n><script>for (const t of ["focus", "blur", "focusin", "focusout"]) addEventListener(t, e => parent.log.push("in " + t + "@" + (e.target === window ? "window" : e.target.id)), true)</script>`})+"/")
	c := newTalker(t, b)
	c.evals("said()", "true,i,1,1,false,0,focus@i focusin@i")
	b.page.SetFocused(false)
	c.evals("said()", "false,i,0,0,false,0,blur@i focusout@i blur@window")
	c.evals("(k.focus(), said())", "false,k,0,0,false,0,")
	c.evals("(k.blur(), said())", "false,,0,0,false,0,")
	c.evals("(i.focus(), said())", "false,i,0,0,false,0,")

	emulate := func(on string) { c.must("Emulation.setFocusEmulationEnabled", `{"enabled":`+on+`}`) }
	emulate("true")
	c.evals("said()", "true,i,1,1,false,0,focus@window focus@i focusin@i")
	c.evals("(k.focus(), said())", "true,k,1,1,false,0,blur@i focusout@i focus@k focusin@k")
	c.evals(`(f.contentDocument.getElementById("n").focus(), said())`, "true,f,0,0,true,1,blur@k focusout@k blur@window in focus@window in focus@n in focusin@n")
	emulate("false")
	c.evals("said()", "false,f,0,0,false,0,in blur@n in focusout@n in blur@window")
	b.page.SetFocused(true)
	c.evals("said()", "true,f,0,0,true,1,in focus@window in focus@n in focusin@n")
	c.evals("(i.focus(), 1)", "1")
	c.evals(`(said(), i.value = "", document.execCommand("insertText", false, "xy"))`, "true")
	b.page.Tick() // the frame hears of it
	c.evals("(said(), 1)", "1")
	b.page.SetFocused(false)
	c.evals("said()", "false,i,0,0,false,0,change@i blur@i focusout@i blur@window")
	b.page.SetFocused(false)
	c.evals("said()", "false,i,0,0,false,0,")
}
