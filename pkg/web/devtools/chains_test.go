package devtools

import (
	"fmt"
	"strings"
	"testing"
)

const chainedPage = `<script>
function said() { console.trace("trace"); console.log("log"); }
async function waits() { await null; said(); }
function begins() { waits(); }
function start() { setTimeout(function timer() { Promise.resolve().then(begins); }, 0); }
</script>`

// chainText has the functions of a stack, and those of what led to it.
func chainText(stack any) string {
	s := ""
	for ; stack != nil; stack = at(stack, "parent") {
		if name, _ := at(stack, "description").(string); name != "" {
			s += " <" + name + ">"
		}
		frames, _ := at(stack, "callFrames").([]any)
		for _, f := range frames {
			s += fmt.Sprintf(" %v", at(f, "functionName"))
		}
	}
	return strings.TrimSpace(s)
}

func TestChains(t *testing.T) {
	p := newProbe(t, chainedPage)
	p.call("Runtime.enable", "")
	p.call("Debugger.enable", "")
	run := func() []map[string]any {
		p.got = nil
		p.eval("start()", "")
		for range 20 {
			p.b.tick()
		}
		return p.events("Runtime.consoleAPICalled")
	}
	for _, e := range run() {
		if at(e, "stackTrace.parent") != nil || at(e, "stackTrace.parentId") != nil {
			t.Errorf("without asking for it: %v", e)
		}
	}
	p.call("Debugger.setAsyncCallStackDepth", `{"maxDepth":32}`)
	said := run()
	if len(said) != 2 {
		t.Fatalf("said %d times", len(said))
	}
	want := "said waits <await> begins <Promise.then> timer <setTimeout> start "
	if got := chainText(at(said[0], "stackTrace")); !strings.HasPrefix(got+" ", want) {
		t.Errorf("console.trace: %q, want %q", got, want)
	}
	// console.log has only the number of what led to it.
	log := at(said[1], "stackTrace")
	id, _ := at(log, "parentId.id").(string)
	if got := chainText(log); got != "said waits" || id == "" {
		t.Errorf("console.log: %q and %q", got, id)
	}
	got := p.call("Debugger.getStackTrace", fmt.Sprintf(`{"stackTraceId":{"id":%q}}`, id))
	if got := chainText(at(got, "stackTrace")); !strings.HasPrefix(got+" ", strings.TrimPrefix(want, "said waits ")) {
		t.Errorf("getStackTrace: %q", got)
	}
}

// Nothing of the chains is left once the tools are closed.
func TestChainsLeaveNothing(t *testing.T) {
	p := newProbe(t, chainedPage)
	p.call("Runtime.enable", "")
	p.call("Debugger.enable", "")
	p.call("Debugger.setAsyncCallStackDepth", `{"maxDepth":32}`)
	page := p.b.page
	p.eval("start()", "")
	for range 20 {
		p.b.tick()
	}
	led := func() (n int) {
		l, stop := page.Runtime.Watch(nil)
		for _, m := range l {
			if m.Led != nil {
				n++
			}
		}
		stop()
		return n
	}
	if led() == 0 {
		t.Error("no message knows what led to it")
	}
	p.s.Close()
	p.b.tick()
	if n, d := led(), page.Runtime.V8().ChainDepth(); n != 0 || d != 0 {
		t.Errorf("%d messages keep their chains, depth %d", n, d)
	}
}
