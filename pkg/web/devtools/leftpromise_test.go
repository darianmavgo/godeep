package devtools

import (
	"strings"
	"testing"
)

// TestLeftPromise has a command that waits for a promise get an answer when its page is
// left, as in Chromium. Before, it waited for good.
func TestLeftPromise(t *testing.T) {
	at := site(t, map[string]string{"/": "<title>One</title>", "/two": "<title>Two</title>"})
	b := newTab(t, at+"/")
	c := newTalker(t, b)
	c.s.Receive([]byte(`{"id":900,"method":"Runtime.evaluate","params":{"expression":"new Promise(() => {})","awaitPromise":true}}`))
	c.s.Receive([]byte(`{"id":901,"method":"Runtime.evaluate","params":{"expression":"Promise.resolve(5)","awaitPromise":true}}`))
	b.tick()
	if c.answer == "" || !strings.Contains(c.answer, `"id":901`) {
		t.Fatalf("a promise that settles: %q", c.answer)
	}
	b.Navigate(at + "/two")
	b.tick()
	if !strings.Contains(c.answer, `"id":900`) || !strings.Contains(c.answer, "Inspected target navigated or closed") {
		t.Errorf("a promise of the page before: %q", c.answer)
	}
	if got := c.ask("Runtime.evaluate", `{"expression":"document.title"}`); !strings.Contains(got, `"Two"`) {
		t.Error(got)
	}
}
