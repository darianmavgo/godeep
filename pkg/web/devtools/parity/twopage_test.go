package parity

import (
	"fmt"
	"testing"
)

// TestFrameEventsOfTwo: each client of a page hears of the frames in it.
func TestFrameEventsOfTwo(t *testing.T) {
	at := pages(t)
	a := newAsker(t)
	tab, one := a.open("about:blank", "")
	two := a.field(a.ask("", "Target.attachToTarget", fmt.Sprintf(`{"targetId":%q,"flatten":true}`, tab)), "sessionId")
	for i, s := range []string{one, two} { // whoever comes first with a command is served first, and nobody waits for the answer
		a.g.send(fmt.Appendf(nil, `{"id":%d,"sessionId":%q,"method":"Page.enable"}`, 1000+i, s))
	}
	a.value(one, fmt.Sprintf(`self.f = document.createElement("iframe"); f.src = %q; document.body.append(f)`, at+"/two"))
	for _, m := range []string{"Page.frameAttached", "Page.frameStartedLoading", "Page.frameNavigated", "Page.frameStoppedLoading"} {
		for _, s := range []string{one, two} {
			a.wait(m, func(h heard) bool { return h.Method == m && h.To == s })
		}
	}
}
