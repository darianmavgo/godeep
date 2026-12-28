package gomiumgio

import (
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// An experiment that is switched on in the settings of the developer tools is on when they
// load again, by their own button and in another tab, and stays so.
func TestToolsFlags(t *testing.T) {
	st := settings.Open(memfs.New("GODEEPDATA"))
	r := openWith(t, st, "data:text/html,<title>One</title><h1>One</h1>")
	r.win.tab().openTools("elements", nil)
	r.toolsSay("Styles", "Computed")

	press := func(tag, text string) {
		r.toolsRun(`(() => { const find = (n) => { if (n.nodeType === 1 && n.localName === "` + tag + `" && n.textContent.includes("` + text + `")) return n;
			for (const c of [...(n.shadowRoot ? n.shadowRoot.childNodes : []), ...n.childNodes]) { const f = find(c); if (f) return f; } };
			find(document.documentElement).click() })(); ""`)
	}
	const view = `import('./ui/legacy/legacy.js').then((m) => m.ViewManager.ViewManager.instance().showView('`
	has := func() string {
		return r.toolsRun(`import('./ui/legacy/legacy.js').then((m) => { globalThis.known = String(m.ViewManager.ViewManager.instance().hasView('protocol-monitor')) }); ""`) +
			func() string {
				r.until("the views", func() bool { return r.toolsRun(`String(globalThis.known)`) != "undefined" })
				return r.toolsRun(`known`)
			}()
	}
	if got := has(); got != "false" {
		t.Fatalf("the Protocol monitor at first: %s", got)
	}
	r.toolsRun(view + `experiments')); ""`)
	r.toolsSay("Protocol Monitor", "Durable Messages")
	press("devtools-checkbox", "Protocol Monitor")
	r.toolsSay("Reload DevTools")
	r.toolsRun(`globalThis.old = true; ""`)
	press("devtools-button", "Reload DevTools")
	r.until("the tools again", func() bool {
		tools := r.win.tab().tools
		return tools != nil && tools.loaded && tools.tab.web.page != nil && r.toolsRun(`String(globalThis.old)`) == "undefined"
	})
	r.toolsSay("Styles", "Computed")
	if got := has(); got != "true" {
		t.Errorf("the Protocol monitor after the tools loaded again: %s", got)
	}
	r.toolsRun(view + `protocol-monitor')); ""`)
	if got := r.toolsSay("Protocol monitor", "Method"); !strings.Contains(got, "Response") {
		t.Errorf("the Protocol monitor shows %s", got)
	}
}
