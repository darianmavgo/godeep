package devtools

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// TestFramesOfWorlds compares which window an isolated world of a client finds above the
// frames of the page with testdata/framesofworlds.txt, what Chromium 162 said. Lighthouse asks.
func TestFramesOfWorlds(t *testing.T) {
	at := site(t, map[string]string{"/": `<!DOCTYPE html><title>x</title><iframe id=a src="/in"></iframe><iframe id=b sandbox="allow-scripts" src="/in"></iframe><iframe id=c srcdoc="<b>d</b><iframe></iframe>"></iframe><iframe id=d></iframe>`, "/in": "<!DOCTYPE html><p>in</p>"})
	worldID := regexp.MustCompile(`"executionContextId":\s*(\d+)`)
	compareWith(t, "testdata/framesofworlds.txt", at, func(b interface{ do(m, p string) []string }) string {
		var tree struct {
			Result struct {
				FrameTree struct{ Frame struct{ ID string } }
			}
		}
		l := b.do("Page.getFrameTree", "{}")
		if err := json.Unmarshal([]byte(l[len(l)-1]), &tree); err != nil {
			t.Fatal(err)
		}
		world := worldID.FindStringSubmatch(strings.Join(b.do("Page.createIsolatedWorld", fmt.Sprintf(`{"frameId":%q,"worldName":"apart"}`, tree.Result.FrameTree.Frame.ID)), ""))
		js, _ := json.Marshal(`[...document.querySelectorAll("iframe")].map((f, i) => { const w = f.contentWindow, tr = (g) => { try { return g(); } catch (e) { return e.name; } }; return f.id + ": " + [w.parent === window, w.top === window, w !== window, window[i] === frames[i], w === window[i], w === f.contentWindow, tr(() => w.frameElement === f), tr(() => w.document === f.contentDocument), tr(() => w.document.defaultView === w), tr(() => w.length ? w[0].parent === w : "-"), tr(() => w.length ? w[0].top === window : "-")].join(" "); }).concat([parent === window, top === window, self === window, frames === window]).join("; ")`)
		out := ""
		for _, in := range []string{`"contextId":` + world[1], `"returnByValue":true`} { // there, and as the page's own scripts
			m := strings.Join(b.do("Runtime.evaluate", fmt.Sprintf(`{%s,"expression":%s}`, in, js)), "")
			out += regexp.MustCompile(`"value":\s*("[^"]*")`).FindString(m) + "\n"
		}
		return out
	})
}
