package devtools

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestSheetsAfterScripts: the scripts of a page that is loaded again are told of before its
// sheets, as in Chromium: news of sheets waits until the page is done with what it does.
func TestSheetsAfterScripts(t *testing.T) {
	at := site(t, map[string]string{
		"/style": `<!doctype html><style>p{color:red}</style><p>x<script>var a=1</script><script>var b=2</script>`,
		"/files": `<!doctype html><script src=/a.js></script><script src=/b.js></script><style>p{color:red}</style><p>x`,
		"/link":  `<!doctype html><script src=/a.js></script><link rel=stylesheet href=/s.css><p>x<script>var c=1</script>`,
		"/s.css": `p{color:blue}`, "/a.js": `var A=1`, "/b.js": `var B=1`,
	})
	for path, n := range map[string]int{"/style": 2, "/files": 2, "/link": 2} {
		c := newTalker(t, newTab(t, at+path))
		for _, d := range []string{"Page", "DOM", "CSS", "Debugger"} {
			c.ask(d+".enable", "{}")
		}
		before := len(c.said())
		c.must("Page.reload", "{}")
		var got []string
		for range 400 {
			c.b.tick()
			got = nil
			for _, e := range c.said()[before:] {
				var m struct {
					Method string
					Params struct{ URL string }
				}
				_ = json.Unmarshal([]byte(e), &m)
				switch {
				case m.Method == "Debugger.scriptParsed" && strings.HasPrefix(m.Params.URL, at):
					got = append(got, "script")
				case m.Method == "CSS.styleSheetAdded":
					got = append(got, "sheet")
				}
			}
			if slices.Contains(got, "sheet") && len(got) == n+1 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if want := append(slices.Repeat([]string{"script"}, n), "sheet"); !slices.Equal(got, want) {
			t.Errorf("%s: %q, not %q", path, got, want)
		}
	}
}

// A style sheet that a script imports says where it is from, and one that it makes doesn't.
func TestImportedSheet(t *testing.T) {
	like(t, "importedsheet", map[string]string{
		"/": `<!DOCTYPE html><div id=a>text</div><script type=module>import s from "./s.css" with { type: "css" };
const made = new CSSStyleSheet(); made.replaceSync("div { color: red }");
document.adoptedStyleSheets = [s, made]; document.title = "ready"</script>`,
		"/s.css": "div { background: url(pic.png) }\n",
	}, `DOM.enable {}`, `CSS.enable {}`)
}
