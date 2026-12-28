package devtools

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// axSaid is an AXNode as it came.
type axSaid struct {
	NodeID           string
	Ignored          bool
	Role, ChromeRole struct {
		Type  string
		Value any
	}
	Name, Description, Value *axValue
	Properties               []axProperty
	IgnoredReasons           []axProperty
	ParentID                 string
	ChildIDs                 []string
	BackendDOMNodeID         int
	FrameID                  string
}

type axProperty struct {
	Name  string
	Value axValue
}

type axValue struct {
	Type         string
	Value        any
	RelatedNodes []struct {
		Idref, Text string
	}
	Sources []struct {
		Type, Attribute, NativeSource string
		Value                         *axValue
		AttributeValue                *axValue
		NativeSourceValue             *axValue
		Superseded, Invalid           bool
		InvalidReason                 string
	}
}

func (v *axValue) String() string {
	if v == nil {
		return "-"
	}
	s := v.Type
	if v.Value != nil {
		s += fmt.Sprintf(" %#v", v.Value)
	}
	for _, r := range v.RelatedNodes {
		s += fmt.Sprintf(" →%s %q", r.Idref, r.Text)
	}
	return s
}

// axTree is the answer of getFullAXTree as lines.
func axTree(t *testing.T, answer string) string {
	var m struct{ Result struct{ Nodes []axSaid } }
	if err := json.Unmarshal([]byte(answer), &m); err != nil || len(m.Result.Nodes) == 0 {
		t.Fatalf("%v: %.300s", err, answer)
	}
	of := map[string]*axSaid{}
	for i := range m.Result.Nodes {
		n := &m.Result.Nodes[i]
		if of[n.NodeID] == nil {
			of[n.NodeID] = n
		}
	}
	var b strings.Builder
	var walk func(n *axSaid, in string)
	walk = func(n *axSaid, in string) {
		if len(in) > 200 {
			t.Fatal("the tree has a circle")
		}
		fmt.Fprintf(&b, "%s%v %v", in, n.Role.Value, n.ChromeRole.Value)
		switch n.ChromeRole.Value {
		case 101.0, 116.0, 144.0: // what is in a control of Chromium's own has a node there, and none here
			if n.BackendDOMNodeID == 0 {
				b.WriteString(" *")
			}
		}
		if n.Ignored {
			b.WriteString(" ignored")
			for _, r := range n.IgnoredReasons {
				fmt.Fprintf(&b, " %s(%s)", r.Name, &r.Value)
			}
		}
		if n.Name != nil {
			fmt.Fprintf(&b, " %q", n.Name.Value)
		}
		if n.Description != nil {
			fmt.Fprintf(&b, " described %q", n.Description.Value)
		}
		if n.Value != nil {
			fmt.Fprintf(&b, " = %s", n.Value)
		}
		b.WriteByte('\n')
		for _, p := range n.Properties {
			fmt.Fprintf(&b, "%s    . %s %s\n", in, p.Name, &p.Value)
		}
		if n.Name != nil {
			for _, s := range n.Name.Sources {
				if s.Value == nil && s.AttributeValue == nil && s.NativeSourceValue == nil {
					fmt.Fprintf(&b, "%s    ? %s %s%s", in, s.Type, s.Attribute, s.NativeSource)
				} else {
					fmt.Fprintf(&b, "%s    ? %s %s%s %s of %s", in, s.Type, s.Attribute, s.NativeSource, s.Value, s.AttributeValue)
					if s.NativeSourceValue != nil {
						fmt.Fprintf(&b, " %s", s.NativeSourceValue)
					}
				}
				if s.Superseded {
					b.WriteString(" superseded")
				}
				if s.Invalid {
					b.WriteString(" invalid")
				}
				b.WriteByte('\n')
			}
		}
		switch n.ChromeRole.Value {
		case 27.0, 17.0, 129.0: // the parts of date and color fields and meters aren't here
			return
		}
		for _, id := range n.ChildIDs {
			if c := of[id]; c != nil {
				walk(c, in+"  ")
			} else {
				b.WriteString(in + "  missing\n")
			}
		}
	}
	walk(&m.Result.Nodes[0], "")
	return b.String()
}

// TestAccessibility compares the tree of pages with that of Chromium 162, as like does.
func TestAccessibility(t *testing.T) {
	pages, _ := filepath.Glob("testdata/accessibility/*.html")
	for _, page := range pages {
		name := strings.TrimSuffix(filepath.Base(page), ".html")
		t.Run(name, func(t *testing.T) {
			html, err := os.ReadFile(page)
			if err != nil {
				t.Fatal(err)
			}
			at := site(t, map[string]string{"/": string(html)}) + "/"
			ask := func(c asker) string {
				c.do("Accessibility.enable", "{}")
				l := c.do("Accessibility.getFullAXTree", "{}")
				return strings.ReplaceAll(axTree(t, l[len(l)-1]), at, "SITE/")
			}
			compare(t, strings.TrimSuffix(page, ".html")+".txt", at, ask)
		})
	}
}

// TestAccessibilityCommands compares the answers of the other commands with Chromium's.
func TestAccessibilityCommands(t *testing.T) {
	at := site(t, map[string]string{"/": `<!doctype html><title>Commands</title><main id=main><h1>Head <b id=b>bold</b></h1>
<div id=gone hidden>Not here</div><div id=quiet aria-hidden=true><p id=in>Quiet</p></div><span id=plain>plain</span>
<button>Save</button><p><button aria-label=Save>x</button></p></main>`}) + "/"
	ask := func(c asker) string {
		var b strings.Builder
		names := map[string]string{"0": "0"}
		short := func(id string) string {
			if id != "" && names[id] == "" {
				names[id] = fmt.Sprint("n", len(names))
			}
			return names[id]
		}
		node := map[string]string{}
		do := func(method, params string) string {
			for k, v := range node {
				params = strings.ReplaceAll(params, `"`+k+`"`, v)
			}
			for k, v := range names {
				params = strings.ReplaceAll(params, `"id":"`+v+`"`, `"id":"`+k+`"`)
			}
			l := c.do(method, params)
			return l[len(l)-1]
		}
		step := func(method, params string) {
			fmt.Fprintf(&b, "=== %s %s\n", method, params)
			var m struct {
				Error *struct {
					Code    int
					Message string
				}
				Result struct {
					Nodes []axSaid
					Node  *axSaid
				}
			}
			answer := do("Accessibility."+method, params)
			if err := json.Unmarshal([]byte(answer), &m); err != nil {
				t.Fatal(err)
			}
			if m.Error != nil {
				fmt.Fprintf(&b, "%d %s\n", m.Error.Code, m.Error.Message)
			}
			if m.Result.Node != nil {
				m.Result.Nodes = append(m.Result.Nodes, *m.Result.Node)
			}
			for _, n := range m.Result.Nodes {
				var kids []string
				for _, id := range n.ChildIDs {
					kids = append(kids, short(id))
				}
				fmt.Fprintf(&b, "%s in %q %v %v %v %v frame %v", short(n.NodeID), short(n.ParentID), n.Role.Value, n.Name, n.Ignored, kids, n.FrameID != "")
				for _, r := range n.IgnoredReasons {
					fmt.Fprintf(&b, " %s", r.Name)
				}
				b.WriteByte('\n')
			}
		}
		step("getRootAXNode", "{}")
		step("getAXNodeAndAncestors", "{}")
		step("getChildAXNodes", `{"id":"1"}`)
		do("Accessibility.enable", "{}")
		var d struct {
			Result struct {
				NodeID int
				Root   struct{ NodeID int }
			}
		}
		_ = json.Unmarshal([]byte(do("DOM.getDocument", "{}")), &d)
		node["DOCUMENT"] = fmt.Sprint(d.Result.Root.NodeID)
		for _, id := range []string{"main", "b", "gone", "quiet", "in", "plain"} {
			_ = json.Unmarshal([]byte(do("DOM.querySelector", `{"nodeId":"DOCUMENT","selector":"#`+id+`"}`)), &d)
			node[strings.ToUpper(id)] = fmt.Sprint(d.Result.NodeID)
		}
		step("getRootAXNode", "{}")
		step("getChildAXNodes", `{"id":"n1"}`)
		step("getChildAXNodes", `{"id":"99999"}`)
		step("getRootAXNode", `{"frameId":"none"}`)
		step("getFullAXTree", `{"depth":1}`)
		step("getFullAXTree", `{"depth":2}`)
		step("getFullAXTree", `{"frameId":"none"}`)
		for _, id := range []string{"MAIN", "B", "GONE", "QUIET", "IN", "PLAIN"} {
			step("getPartialAXTree", `{"nodeId":"`+id+`"}`)
			step("getPartialAXTree", `{"nodeId":"`+id+`","fetchRelatives":false}`)
			step("getAXNodeAndAncestors", `{"nodeId":"`+id+`"}`)
		}
		step("getPartialAXTree", "{}")
		step("getPartialAXTree", `{"nodeId":12345}`)
		step("queryAXTree", `{"nodeId":"DOCUMENT","accessibleName":"Save"}`)
		step("queryAXTree", `{"nodeId":"DOCUMENT","role":"button"}`)
		step("queryAXTree", `{"nodeId":"MAIN","role":"heading","accessibleName":"Head bold"}`)
		step("queryAXTree", `{"nodeId":"QUIET","role":"paragraph"}`)
		step("queryAXTree", `{"role":"button"}`)
		return b.String()
	}
	compare(t, "testdata/accessibility/commands.txt", at, ask)
}

// compare fails if ask gets something else here than from Chromium 162, whose answer
// is in file.
func compare(t *testing.T, file, at string, ask func(asker) string) {
	t.Helper()
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		if err := os.WriteFile(file, []byte(ask(newChromium(t, chromium, at))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want, got := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n"), strings.Split(ask(newOwn(t, at)), "\n")
	if !slices.Equal(want, got) {
		t.Error(difference(got, want))
	}
}

// difference is what is only in one of two texts, with a line around it.
func difference(got, want []string) string {
	// The longest common subsequence.
	n, m := len(got), len(want)
	long := make([][]int32, n+1)
	for i := range long {
		long[i] = make([]int32, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if got[i] == want[j] {
				long[i][j] = long[i+1][j+1] + 1
			} else {
				long[i][j] = max(long[i+1][j], long[i][j+1])
			}
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d lines of %d are the same\n", long[0][0], m)
	last := ""
	for i, j := 0, 0; i < n || j < m; {
		switch {
		case i < n && j < m && got[i] == want[j]:
			last = got[i]
			i, j = i+1, j+1
			continue
		case last != "":
			b.WriteString("  " + last + "\n")
			last = ""
		}
		if j == m || i < n && long[i+1][j] >= long[i][j+1] {
			b.WriteString("- " + got[i] + "\n")
			i++
		} else {
			b.WriteString("+ " + want[j] + "\n")
			j++
		}
	}
	return b.String()
}

// TestAccessibilityOfClosed asks for a node of a document that was loaded anew.
func TestAccessibilityOfClosed(t *testing.T) {
	o := newOwn(t, site(t, map[string]string{"/": "<!DOCTYPE html><input type=submit value=Go>"})+"/")
	o.do("DOM.getDocument", `{"depth": 0}`)
	ask := func() string {
		return strings.Join(o.do("Accessibility.queryAXTree", `{"backendNodeId": 1, "accessibleName": "Go"}`), "")
	}
	if s := ask(); strings.Count(s, `"backendDOMNodeId"`) != 2 { // the button, and the text in it
		t.Error(s)
	}
	o.do("Page.reload", "")
	for i := 0; i < 20 && !strings.Contains(ask(), "Document is not active."); i++ {
		o.run("0")
	}
	if s := ask(); !strings.Contains(s, "Document is not active.") {
		t.Error(s)
	}
}
