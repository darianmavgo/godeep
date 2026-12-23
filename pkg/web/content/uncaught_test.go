package content

import (
	"context"
	"testing"
)

// TestInlineErrorPlace checks that an error of an inline script is one of the
// document.
func TestInlineErrorPlace(t *testing.T) {
	p, err := LoadHTML(context.Background(), "https://a.example/p?q", `<!doctype html><script>onerror = (m, f) => { document.title = m + " @ " + f; }; onunhandledrejection = (e) => { document.body.id = e.reason; };</script><body><script>nothere()</script><script>Promise.reject("late")</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := p.EvalConsole(`document.title + " " + document.body.id`)
	if err != nil || s != `"Uncaught ReferenceError: nothere is not defined @ https://a.example/p?q late"` {
		t.Errorf("%q %v", s, err)
	}
}
