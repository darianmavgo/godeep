package fetch

import (
	"net/url"
	"testing"
	"time"
)

// TestConditionsOfClients has that the conditions of the first client who sets some count
// until it clears them, as in Chromium's socket-layer-throttling/sessions.js, and that what
// one client blocks stays blocked when another blocks nothing.
func TestConditionsOfClients(t *testing.T) {
	w := &Watch{}
	u, _ := url.Parse("http://example.test/a")
	late := func(ms int) []Conditions { return []Conditions{{Latency: time.Duration(ms) * time.Millisecond}} }
	is := func(when string, ms int) {
		t.Helper()
		got := -1
		if p := w.paceFor(u); p != nil {
			got = int(p.Latency / time.Millisecond)
		}
		if got != ms {
			t.Errorf("%s: %d ms, want %d", when, got, ms)
		}
	}
	w.Emulate(1, late(10))
	w.Emulate(2, late(20))
	is("a second client doesn't replace the first's", 10)
	w.Emulate(2, nil)
	is("nor clear them", 10)
	w.Emulate(2, late(20))
	w.Emulate(1, nil)
	is("then the next one's count", 20)
	w.Emulate(1, late(0))
	is("who comes again is the last", 20)
	w.Emulate(2, nil)
	w.Emulate(2, late(20))
	is("no throttling keeps its place", 0)
	w.Emulate(1, nil)
	w.Emulate(2, nil)
	is("none", -1)

	all := func(*url.URL) bool { return true }
	w.Block(1, all)
	w.Block(2, all)
	w.Block(2, nil)
	if !w.refuses(u.String()) {
		t.Error("the second client has cleared what the first one blocks")
	}
	w.Block(1, nil)
	if w.refuses(u.String()) {
		t.Error("blocked by nobody")
	}
}
