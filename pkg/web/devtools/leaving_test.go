package devtools

import (
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/content"
)

// TestCommandWhileLeaving has a client ask for something when the tab has left the page and
// the next one isn't there yet. That one answers, though the client says nothing more.
func TestCommandWhileLeaving(t *testing.T) {
	at := site(t, map[string]string{"/": "<!doctype html><title>One</title>", "/two": "<!doctype html><title>Two</title>"})
	o := newOwn(t, at+"/")
	was := o.b.page
	o.do("Page.enable", "{}")
	o.s.Leaves(was)
	if l := o.do("Runtime.evaluate", `{"expression":"document.title"}`); len(l) != 0 {
		t.Fatalf("the page that is left says %s", l)
	}
	next, err := content.LoadWithOptions(t.Context(), at+"/two", content.Options{ViewportWidth: 800, ViewportHeight: 600, Fetcher: o.b.fetcher})
	if err != nil {
		t.Fatal(err)
	}
	o.b.page = next
	defer was.Close()
	o.s.Shows()
	o.settle(50 * time.Millisecond)
	if got := strings.Join(o.take(), "\n"); !strings.Contains(got, `"value":"Two"`) {
		t.Errorf("the next one says %q", got)
	}
}
