package content

import "testing"

// Assigning an address to a window's location goes there, by whatever name
// the script knows the window.
// Assigned while the page loads, it takes the place of the page in the history,
// as in the HTML standard and in Chromium.
func TestAssignToLocation(t *testing.T) {
	for _, s := range []string{
		`window.location = "/a"`,
		`location = "/a"`,
		`self.location = "/a"`,
		`top.location = "/a"`,
		`document.location = "/a"`,
		`location.href = "/a"`,
		`(function() { "use strict"; var w = window; w.location = new URL("/a", location) })()`,
	} {
		p, err := LoadHTML(t.Context(), "https://example.test/x", "<!doctype html><script>"+s+";document.title = location.pathname</script>", nil)
		if err != nil {
			t.Fatal(err)
		}
		if p.PendingNav != "https://example.test/a" || !p.PendingNavReplace {
			t.Errorf("%s: goes to %q (replace %v)", s, p.PendingNav, p.PendingNavReplace)
		}
		if p.Title != "/x" {
			t.Errorf("%s: location is not the page it is still on: path %q", s, p.Title)
		}
		p.Close()
	}
	p, err := LoadHTML(t.Context(), "https://example.test/x", `<!doctype html><script>location = "#part"; document.title = location.href</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.PendingNav != "" || p.Title != "https://example.test/x#part" {
		t.Errorf("a fragment: goes to %q, at %q", p.PendingNav, p.Title)
	}
}
