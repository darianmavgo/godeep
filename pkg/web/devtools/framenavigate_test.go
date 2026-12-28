package devtools

import (
	"strings"
	"testing"
	"time"
)

// TestNavigateFrame sends a frame of the page somewhere, and the page stays.
func TestNavigateFrame(t *testing.T) {
	at := site(t, map[string]string{"/": "<title>One</title><iframe src=/in></iframe>", "/in": "<title>In</title>", "/other": "<title>Other</title>"})
	b := newTab(t, at+"/")
	c := connect(t, b)
	b.shown = c.s.Shows
	c.want("Page.enable", `{}`, "{}")
	title := func(want string) {
		t.Helper()
		got := ""
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
			if got, _ = c.ask("Runtime.evaluate", `{"expression":"document.title + frames[0].document.title"}`); strings.Contains(got, want) {
				return
			}
		}
		t.Fatalf("%s, want %s", got, want)
	}
	title("OneIn")
	tree, _ := c.ask("Page.getFrameTree", `{}`)
	_, rest, ok := strings.Cut(tree, `"childFrames"`)
	_, rest, _ = strings.Cut(rest, `"id":"`)
	id, _, _ := strings.Cut(rest, `"`)
	if !ok || id == "" {
		t.Fatal(tree)
	}
	got, _ := c.ask("Page.navigate", `{"frameId":"`+id+`","url":"`+at+`/a/../other"}`)
	if !strings.Contains(got, `"frameId":"`+id+`"`) || !strings.Contains(got, "loaderId") {
		t.Error(got)
	}
	title("OneOther")
	c.want("Page.navigate", `{"frameId":"none","url":"`+at+`/other"}`, "No frame with given id found")
}
