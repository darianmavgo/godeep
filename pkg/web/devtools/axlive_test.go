package devtools

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestAccessibilityLive: the tree in Elements goes along with the page: what the client
// has asked for is told again when it changes, and a page that has loaded tells its root.
// Frames have trees of their own. As Chromium 162 does (testdata/accessibility/live.txt).
func TestAccessibilityLive(t *testing.T) {
	at := site(t, map[string]string{
		"/":      `<!doctype html><title>Live</title><main id=main><h1 id=h>Head</h1><button id=b>Save</button><input id=i aria-label=Name><p id=p>words</p><details id=d><summary>More</summary><p>inner</p></details><iframe id=f src="/in" title=Frame></iframe></main>`,
		"/in":    `<!doctype html><title>Inner</title><h2>In the frame</h2><a href="/x">link</a>`,
		"/other": `<!doctype html><title>Other</title><h1>Another page</h1>`,
	})
	ask := func(c asker) string {
		var b strings.Builder
		names, last := map[string]string{"": "-"}, map[string]string{}
		short := func(id string) string {
			if names[id] == "" {
				names[id] = fmt.Sprint("n", len(names))
			}
			return names[id]
		}
		type message struct {
			Method string
			Error  *struct{ Message string }
			Params struct {
				Root  *axSaid
				Nodes []axSaid
			}
			Result struct {
				Node  *axSaid
				Nodes []axSaid
			}
		}
		say := func(n axSaid, updated bool) string {
			var kids []string
			for _, id := range n.ChildIDs {
				if n.Role.Value == "StaticText" { // Chromium makes new lines, with new names, when it lays out
					break
				}
				kids = append(kids, short(id))
			}
			s := fmt.Sprintf("%v %v ignored %v in %s %v", n.Role.Value, n.Name, n.Ignored, short(n.ParentID), kids)
			for _, p := range n.Properties {
				if n.Role.Value == "RootWebArea" && p.Name == "focused" && updated { // Chromium doesn't tell when it isn't any more
					continue
				}
				if p.Name == "focused" || p.Name == "expanded" || p.Name == "disabled" || p.Name == "checked" {
					s += fmt.Sprintf(" %s=%v", p.Name, p.Value.Value)
				}
			}
			return s
		}
		read := func(l []string) {
			for _, s := range l {
				var m message
				if err := json.Unmarshal([]byte(s), &m); err != nil {
					t.Fatal(err)
				}
				if m.Error != nil {
					fmt.Fprintf(&b, "error %s\n", m.Error.Message)
				}
				if m.Result.Node != nil {
					m.Result.Nodes = append(m.Result.Nodes, *m.Result.Node)
				}
				for _, n := range m.Result.Nodes {
					last[n.NodeID] = say(n, true)
					fmt.Fprintf(&b, "%s %s\n", short(n.NodeID), say(n, false))
				}
				if m.Params.Root != nil && m.Method == "Accessibility.loadComplete" {
					fmt.Fprintf(&b, "loadComplete %s %s\n", short(m.Params.Root.NodeID), say(*m.Params.Root, false))
				}
				if m.Method == "Accessibility.nodesUpdated" {
					// Chromium tells of some that are as they were.
					slices.SortFunc(m.Params.Nodes, func(a, b axSaid) int { return strings.Compare(short(a.NodeID), short(b.NodeID)) })
					for _, n := range m.Params.Nodes {
						if n.Ignored { // its markers are new after a layout too
							continue
						}
						if now := say(n, true); now != last[n.NodeID] {
							last[n.NodeID] = now
							fmt.Fprintf(&b, "updated %s %s\n", short(n.NodeID), now)
						}
					}
				}
			}
		}
		wait := func() {
			if o, ok := c.(*own); ok {
				o.calm(700 * time.Millisecond)
				read(o.take())
			} else {
				time.Sleep(700 * time.Millisecond)
				read(c.run("0"))
			}
		}
		step := func(name string, l []string) {
			fmt.Fprintf(&b, "=== %s\n", name)
			read(l)
			wait()
		}
		// open asks for what is in each node, as the tree in Elements does when it is opened.
		open := func(root, more string) (l []string) {
			for queue := []string{root}; len(queue) > 0; queue = queue[1:] {
				got := c.do("Accessibility.getChildAXNodes", `{"id":"`+queue[0]+`"`+more+`}`)
				l = append(l, got...)
				for _, s := range got {
					var m message
					_ = json.Unmarshal([]byte(s), &m)
					for _, n := range m.Result.Nodes {
						if !n.Ignored && len(n.ChildIDs) > 0 {
							queue = append(queue, n.NodeID)
						}
					}
				}
			}
			return l
		}
		idOf := func(l []string) string {
			var m message
			_ = json.Unmarshal([]byte(l[len(l)-1]), &m)
			if m.Result.Node == nil {
				t.Fatalf("no root: %s", l)
			}
			return m.Result.Node.NodeID
		}
		if _, ok := c.(*own); !ok {
			time.Sleep(time.Second) // for the page to be there
		}
		c.do("DOM.enable", "")
		step("on", c.do("Accessibility.enable", ""))
		step("changed, not asked for", c.run(`h.textContent = "Changed"; 0`))
		step("full", c.do("Accessibility.getFullAXTree", ""))
		step("changed, still not asked for", c.run(`h.textContent = "Head"; 0`))
		step("opened", open(idOf(c.do("Accessibility.getRootAXNode", "")), ""))
		for _, s := range []string{`h.textContent = "Again"`, `b.disabled = true`, `i.setAttribute("aria-label", "Other name")`, `p.append(document.createElement("button"))`, `p.remove()`, `d.open = true`, `i.focus()`, `b.setAttribute("aria-hidden", "true")`, `b.setAttribute("role", "checkbox")`, `h.style.display = "none"`} {
			step(s, c.run(s+"; 0"))
		}
		var tree struct {
			Result struct {
				FrameTree struct {
					ChildFrames []struct{ Frame struct{ ID string } }
				}
			}
		}
		c.do("Page.enable", "")
		l := c.do("Page.getFrameTree", "")
		_ = json.Unmarshal([]byte(l[len(l)-1]), &tree)
		if len(tree.Result.FrameTree.ChildFrames) != 1 {
			t.Fatalf("frames: %s", l)
		}
		frame := `{"frameId":"` + tree.Result.FrameTree.ChildFrames[0].Frame.ID + `"}`
		step("root of the frame", c.do("Accessibility.getRootAXNode", frame))
		step("full of the frame", c.do("Accessibility.getFullAXTree", frame))
		step("the frame opened", open(idOf(c.do("Accessibility.getRootAXNode", frame)), ","+frame[1:len(frame)-1]))
		step("change in the frame", c.run(`f.contentDocument.querySelector("h2").textContent = "New"; 0`))
		next := c.do("Page.navigate", `{"url":"`+at+`/other"}`)
		if o, ok := c.(*own); ok {
			o.calm(300 * time.Millisecond)
			o.s.Shows()
		}
		step("another page", next)
		step("change there", c.run(`document.querySelector("h1").textContent = "New"; 0`))
		step("change of its title", c.run(`document.title = "New title"; 0`))
		step("off", c.do("Accessibility.disable", ""))
		return b.String()
	}
	compare(t, "testdata/accessibility/live.txt", at+"/", ask)
}
