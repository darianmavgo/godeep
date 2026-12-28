package devtools

import (
	"strings"
	"testing"
	"time"
)

func TestCrashReport(t *testing.T) {
	at := site(t, map[string]string{"/": `<!doctype html><iframe src="/in"></iframe><script>
let said = [];
const tried = async (fn) => { try { await fn(); said.push("ok"); } catch (e) { said.push(e.name); } };
(async () => {
  await tried(() => crashReport.set("early", "1"));
  await tried(() => crashReport.initialize(64));
  await tried(() => crashReport.initialize(64));
  await tried(() => crashReport.set("a", "1"));
  await tried(() => crashReport.set("gone", "2"));
  await tried(() => crashReport.set("long", "x".repeat(64)));
  await tried(() => crashReport.delete("gone"));
})();</script>`, "/in": `<script>crashReport.initialize(70000).catch((e) => { window.why = e.name; });</script>`})
	o := newOwn(t, at+"/")
	o.settle(100 * time.Millisecond)
	if got, want := o.value("said.join()"), "InvalidStateError,ok,InvalidStateError,ok,ok,NotAllowedError,ok"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if got := o.value("frames[0].why"); got != "NotAllowedError" {
		t.Errorf("too much room: %s", got)
	}
	got := strings.Join(o.do("CrashReportContext.getEntries", ""), "\n")
	if !strings.Contains(got, `"entries":[{"key":"a","value":"1","frameId":"`) || strings.Count(got, `"key"`) != 1 {
		t.Errorf("entries: %s", got)
	}
}
