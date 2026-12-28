package devtools

import (
	"image"
	"os"
	"path/filepath"
	"testing"
)

// The Performance panel can't show a recording in which a page has painted without a
// navigation ID: also one from a local file has it, that of its request, and about:blank.
func TestNavigationIDs(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a.html")
	if err := os.WriteFile(file, []byte("<!doctype html><title>t</title><p>text of a file"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := newTab(t, "about:blank")
	c := newTalker(t, b)
	img := image.NewNRGBA(image.Rect(0, 0, 800, 600))
	seen := map[string]bool{}
	for _, to := range []string{"file:///" + filepath.ToSlash(file), "data:text/html,<p>text", "about:blank"} {
		c.must("Network.enable", "{}")
		c.must("Tracing.start", recordAll)
		b.Navigate(to)
		for range 3 {
			b.page.RenderViewport(img, 1, nil)
			b.tick()
		}
		all := c.recording()
		if len(all["navigationStart"]) != 1 {
			t.Fatalf("%s: %d times navigationStart", to, len(all["navigationStart"]))
		}
		id := func(e traced) string {
			data, _ := e.Args["data"].(map[string]any)
			s, _ := data["navigationId"].(string)
			return s
		}
		is := id(all["navigationStart"][0])
		if is == "" || seen[is] {
			t.Errorf("%s: its navigation ID is %q", to, is)
		}
		seen[is] = true
		if to == "about:blank" {
			continue
		}
		for _, name := range []string{"firstPaint", "firstContentfulPaint", "largestContentfulPaint::Candidate"} {
			if len(all[name]) == 0 {
				t.Errorf("%s: no %s", to, name)
			}
			for _, e := range all[name] {
				if id(e) != is {
					t.Errorf("%s: %s has the navigation ID %q, not %q", to, name, id(e), is)
				}
			}
		}
		if sent := all["ResourceSendRequest"]; len(sent) != 1 || sent[0].Args["data"].(map[string]any)["requestId"] != is {
			t.Errorf("%s: requests %v, want one with the ID %s", to, sent, is)
		}
	}
}
