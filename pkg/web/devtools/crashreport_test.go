package devtools

import (
	"strings"
	"testing"
)

// As in Chromium's inspector-protocol/crash-report/get-entries.js.
func TestCrashReportContext(t *testing.T) {
	at := site(t, map[string]string{"/": `<!doctype html><title>One</title><iframe srcdoc="<p>in"></iframe>`})
	b := newTab(t, at+"/")
	c := connect(t, b)
	b.tick()
	c.want("CrashReportContext.getEntries", `{}`, `{"entries":[]}`)
	c.run(`crashReport.set("early", "1"); crashReport.initialize(64); crashReport.set("test-key", "value"); crashReport.set("n", 5); crashReport.set("gone", ""); crashReport.delete("gone"); crashReport.set("long", "x".repeat(50));
		const r = frames[0].crashReport; r.initialize(1e6); r.set("too much", ""); r.initialize(1024); r.set("in", "side"); "done"`)
	got, _ := c.ask("CrashReportContext.getEntries", `{}`)
	inner := ""
	if i := strings.LastIndex(got, `"frameId":"`); i >= 0 {
		inner, _, _ = strings.Cut(got[i+len(`"frameId":"`):], `"`)
	}
	id := c.s.FrameID()
	if want := `{"entries":[{"frameId":"` + id + `","key":"test-key","value":"value"},{"frameId":"` + id + `","key":"n","value":"5"},{"frameId":"` + inner + `","key":"in","value":"side"}]}`; got != want || inner == id {
		t.Errorf("%s\nwant\n%s", got, want)
	}
}
