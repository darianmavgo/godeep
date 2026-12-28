package devtools

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Page.navigate is answered before anything is told of the page that comes, and one that
// window.stop ends has begun and stopped, as in Chromium's own debugger-navigate-while-paused.js
// and eval-cancel-navigation.js.
func TestNavigateArrives(t *testing.T) {
	addr := site(t, map[string]string{"/": "one", "/next": "next"})
	b := newTab(t, addr+"/")
	c := connect(t, b)
	b.shown = c.s.Shows
	c.ask("Page.enable", `{}`)
	c.ask("Page.setLifecycleEventsEnabled", `{"enabled":true}`)
	_, events := c.ask("Runtime.evaluate", `{"expression":"location.href = '/next'; window.stop()"}`)
	last := 0
	for _, name := range []string{"frameScheduledNavigation", "frameStartedLoading", "frameStoppedLoading"} {
		i := strings.Index(events, "Page."+name)
		if i < last {
			t.Errorf("%s isn't there or comes too early: %s", name, events)
		}
		last = i
	}
	if b.page.URL != addr+"/" {
		t.Errorf("it went to %s", b.page.URL)
	}
	// Gomium's tab has the tools leave the page shown before they go to the next one.
	answers, arrives := 0, c.s.arrives
	c.s.arrives = func() { answers++ }
	if c.s.Goes(nil); answers != 0 {
		t.Error("Page.navigate is answered while there is no page")
	}
	if c.s.Goes(b.page); answers != 1 {
		t.Errorf("%d answers once there is one", answers)
	}
	c.s.arrives = arrives
	c.ask("Runtime.evaluate", `{"expression":"1"}`) // what was told of the page meanwhile
	for _, to := range []string{"about:blank", "data:text/html,<html>hello</html>", addr + "/next"} {
		m, _ := json.Marshal(map[string]any{"id": 9000, "method": "Page.navigate", "params": map[string]any{"url": to}})
		c.s.Receive(m)
		answered, over := false, false
		for end := time.Now().Add(10 * time.Second); !over && time.Now().Before(end); time.Sleep(time.Millisecond) {
			b.tick()
			for len(c.got) > 0 {
				m := <-c.got
				answered = answered || strings.Contains(m, `"id":9000`)
				idle := strings.Contains(m, `"name":"network`) // half a second after the page before has loaded
				if !answered && !idle && (strings.Contains(m, "Page.frameNavigated") || strings.Contains(m, "Page.lifecycleEvent")) {
					t.Errorf("%s: before the answer: %s", to, m)
				}
				over = over || answered && strings.Contains(m, "Page.loadEventFired")
			}
		}
		if !over {
			t.Errorf("%s: answered %v, and no load event", to, answered)
		}
	}
}
