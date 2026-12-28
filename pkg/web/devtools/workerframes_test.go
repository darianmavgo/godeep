package devtools

import (
	"encoding/json"
	"testing"
)

// TestWorkersOfFrames: a worker names the frame whose window made it, also of an empty one.
func TestWorkersOfFrames(t *testing.T) {
	at := site(t, map[string]string{"/": `<!doctype html><title>One</title><body><script>
		const one = document.body.appendChild(document.createElement("iframe"));
		const two = one.contentDocument.body.appendChild(one.contentDocument.createElement("iframe"));
	</script>`, "/w.js": `onmessage = () => {}`})
	c := connectTargets(t, newTab(t, at+"/"))
	var tree struct {
		FrameTree struct {
			Frame       struct{ ID string }
			ChildFrames []struct {
				Frame       struct{ ID string }
				ChildFrames []struct{ Frame struct{ ID string } }
			}
		}
	}
	if err := json.Unmarshal(c.call("", "Page.getFrameTree", "").Result, &tree); err != nil {
		t.Fatal(err)
	}
	top := tree.FrameTree
	c.call("", "Target.setAutoAttach", attachAll)
	for _, k := range []struct{ window, frame string }{
		{"window", top.Frame.ID},
		{"one.contentWindow", top.ChildFrames[0].Frame.ID},
		{"two.contentWindow", top.ChildFrames[0].ChildFrames[0].Frame.ID},
	} {
		c.eval(k.window + `.w = new ` + k.window + `.Worker("` + at + `/w.js"); 0`)
		if w := c.attached("", "worker"); w.Info.FrameID != k.frame || w.Info.ParentID != top.Frame.ID {
			t.Errorf("of %s: %+v, want the frame %s in %s", k.window, w.Info, k.frame, top.Frame.ID)
		}
	}
}
