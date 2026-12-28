package parity

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// TestWarnings: who asks for them hears of slow handlers and of calls that are discouraged,
// also of those in a frame and in the page that comes next. Others hear nothing.
func TestWarnings(t *testing.T) {
	at := pages(t)
	a := newAsker(t)
	tab, one := a.open(at+"/one", "")
	two := a.field(a.ask("", "Target.attachToTarget", fmt.Sprintf(`{"targetId":%q,"flatten":true}`, tab)), "sessionId")
	if got := a.ask(one, "Log.startViolationsReport", `{"config":[]}`); got != "-32000 Log is not enabled" {
		t.Error(got)
	}
	a.ask(one, "Log.enable", `{}`)
	a.ask(two, "Log.enable", `{}`)
	a.ask(one, "Log.startViolationsReport", `{"config":[{"name":"handler","threshold":20},{"name":"recurringHandler","threshold":20},{"name":"discouragedAPIUse","threshold":-1}]}`)
	const busy = `const busy = () => { const t = performance.now(); while (performance.now() - t < 40); };`
	try := func(want, script string) {
		t.Helper()
		a.value(one, "{"+busy+script+"}; 0")
		var in struct {
			Entry struct {
				Source, Level, Text, URL string
				LineNumber               *int
			}
		}
		h := a.wait(want, func(h heard) bool {
			return h.Method == "Log.entryAdded" && strings.Contains(string(h.Params), want)
		})
		if h.To != one {
			t.Errorf("%s: another client heard of it", want)
		}
		if err := json.Unmarshal(h.Params, &in); err != nil || in.Entry.Source != "violation" || in.Entry.Level != "verbose" || in.Entry.LineNumber == nil {
			t.Errorf("%s: %s %v", want, h.Params, err)
		}
	}
	try("'ping' handler took", `document.body.addEventListener("ping", busy); document.body.dispatchEvent(new Event("ping"))`)
	try("'setTimeout' handler took", `setTimeout(busy)`)
	try("'requestAnimationFrame' handler took", `requestAnimationFrame(busy)`)
	try("'requestIdleCallback' handler took", `requestIdleCallback(busy)`)
	try("scroll-blocking 'touchstart' event", `document.body.append(document.createElement("p")); document.body.lastChild.addEventListener("touchstart", busy)`)
	try("scroll-blocking 'wheel' event", `const f = document.createElement("iframe"); document.body.append(f); f.contentWindow.eval("document.body.append(document.createElement('p')); document.body.lastChild.addEventListener('wheel', () => {})")`)
	try("Only request notification permission", `Notification.requestPermission()`)
	try("Only request geolocation information", `navigator.geolocation.getCurrentPosition(() => {}, () => {})`)
	a.ask(one, "Page.navigate", fmt.Sprintf(`{"url":%q}`, at+"/two"))
	a.until(one, `location.pathname == "/two" && document.readyState == "complete"`)
	try("Avoid using document.write()", `document.write("x")`)
	for _, h := range a.said {
		if h.To == two && strings.Contains(string(h.Params), `"violation"`) {
			t.Errorf("a client that didn't ask heard %s", h.Params)
		}
	}
	a.said = nil
	a.ask(one, "Log.stopViolationsReport", `{}`)
	a.value(one, `document.write("y"); 0`)
	a.none("Log.entryAdded", "violation")
}
