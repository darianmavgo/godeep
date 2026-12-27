package devtools

import (
	"strings"
	"testing"
)

// TestNavigateDots has Page.navigate go to an address without the dots in it, as in Chromium.
func TestNavigateDots(t *testing.T) {
	at := site(t, map[string]string{"/": "<title>One</title>", "/two": "<title>Two</title>"})
	b := newTab(t, at+"/")
	c := connect(t, b)
	b.shown = c.s.Shows
	c.want("Page.enable", `{}`, "{}")
	if got, _ := c.ask("Page.navigate", `{"url":"`+at+`/a/b/../.././two#part"}`); strings.Contains(got, "errorText") {
		t.Error(got)
	}
	if got, _ := c.ask("Runtime.evaluate", `{"expression":"location.href + document.title"}`); !strings.Contains(got, at+"/two#partTwo") {
		t.Error(got)
	}
}
