package devtools

import (
	"fmt"
	"strings"
	"testing"
)

// TestSheetsWhilePaused: the rules that a script has made are told while it is paused, and
// nothing of the page runs for that.
func TestSheetsWhilePaused(t *testing.T) {
	p := newProbe(t, `<p id=a>x</p><script>
function run() {
  const s = new CSSStyleSheet();
  s.replaceSync("#a { color: #fff; margin: 0 }");
  document.adoptedStyleSheets = [s];
  Promise.resolve().then(() => { window.early = window.going; });
  window.going = 1;
  debugger;
  window.going = 0;
}
</script>`)
	p.call("Debugger.enable", "")
	p.call("DOM.enable", "")
	p.call("CSS.enable", "")
	root := at(p.call("DOM.getDocument", ""), "root.nodeId")
	n := p.call("DOM.querySelector", fmt.Sprintf(`{"nodeId":%v,"selector":"#a"}`, root))["nodeId"]
	asked := false
	p.b.idle = func() {
		if len(p.events("Debugger.paused")) == 1 && !asked {
			asked = true
			p.s.Receive(fmt.Appendf(nil, `{"id":900,"method":"CSS.getMatchedStylesForNode","params":{"nodeId":%v}}`, n))
			p.s.Receive([]byte(`{"id":901,"method":"Debugger.resume"}`))
		}
	}
	p.eval("setTimeout(run, 0); 1", "")
	for range 2000 {
		if len(p.events("Debugger.resumed")) > 0 {
			break
		}
		p.b.tick()
	}
	for _, m := range p.got {
		if m["id"] == 900.0 {
			if got := fmt.Sprint(m); !strings.Contains(got, "color: rgb(255, 255, 255);") {
				t.Errorf("told %s", got)
			}
		}
	}
	if got := at(p.eval("String(window.early)", ""), "result.value"); !asked || got != "0" {
		t.Errorf("asked %v, and the page's promise saw %v", asked, got)
	}
}
