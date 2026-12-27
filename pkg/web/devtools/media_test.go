package devtools

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

// uaText draws the shadow trees of the browser's own in what DOM.getDocument has said, a line
// for each node. What depends on what a player did before is left out: the order of attributes,
// a style that is empty, the numbers of lines that the menu doesn't show, and the wheel that
// turns while a video loads. Without exact it is left out too how far the lines are filled:
// Chromium has the end of a WebM file a little earlier.
func uaText(t *testing.T, l []string, exact bool) string {
	type node struct {
		Name     string   `json:"nodeName"`
		Value    string   `json:"nodeValue"`
		Kind     string   `json:"shadowRootType"`
		Attrs    []string `json:"attributes"`
		Children []*node  `json:"children"`
		Shadow   []*node  `json:"shadowRoots"`
	}
	var v struct {
		Result struct {
			Root *node `json:"root"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(l[len(l)-1]), &v); err != nil || v.Result.Root == nil {
		t.Fatal(err, l)
	}
	var b strings.Builder
	var draw func(n *node, in int)
	draw = func(n *node, in int) {
		var a []string
		has := map[string]string{}
		for i := 0; i+1 < len(n.Attrs); i += 2 {
			has[n.Attrs[i]] = n.Attrs[i+1]
		}
		hidden := strings.Contains(has["style"], "none")
		for k, v := range has {
			if k == "style" && v == "" || k == "class" && hidden && strings.HasPrefix(v, "animated-") || !exact && strings.HasPrefix(v, "width:") {
				continue
			}
			if k == "class" {
				w := strings.Fields(v)
				slices.Sort(w)
				v = strings.Join(w, " ")
			}
			a = append(a, k+"="+v)
		}
		slices.Sort(a)
		loads := has["pseudo"] == "-internal-media-controls-loading-panel"
		if loads {
			a = nil
		}
		fmt.Fprintln(&b, strings.TrimRight(strings.Repeat(" ", in)+n.Name+n.Kind+" "+strings.Join(append(a, n.Value), " "), " "))
		if !loads {
			for _, c := range append(n.Shadow, n.Children...) {
				draw(c, in+1)
			}
		}
	}
	draw(v.Result.Root.Children[1].Children[1], 0)
	return b.String()
}

// What the controls of videos and sounds are made of.
// Those that are too small for all buttons are not compared: what Chromium shows of them is
// another thing from one load to the next.
func TestMediaShadow(t *testing.T) {
	file := func(name string) string {
		b, err := os.ReadFile("../content/testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	files := map[string]string{"/b.wav": file("beep.wav"), "/v.webm": file("vp8.webm"), "/w.webm": file("beep.webm")}
	var got, want strings.Builder
	chromium := os.Getenv("DEVTOOLS_CHROMIUM")
	for i, c := range []struct{ page, then string }{
		{`<audio controls></audio><audio></audio><video controls></video><video></video><video controls width=600 height=300></video><video controls controlslist="nodownload nofullscreen noplaybackrate" disablepictureinpicture></video>`, ""},
		{`<audio id=a controls src=/b.wav></audio><video controls src=/b.wav width=600></video><video id=c src=/b.wav></video><audio controls src=/none.wav></audio>`, `a.muted = true; a.volume = 0.5; c.controls = true`},
		{`<video id=a controls src=/v.webm></video><video controls src=/v.webm width=600 height=300></video><video id=c src=/v.webm width=300></video><video controls src=/v.webm width=200></video>`, `c.controls = true`},
		{`<audio controls src=/b.wav style="width:500px"></audio>`, ``},
		{`<video id=a controls src=/w.webm width=1500 controlslist=nodownload></video><video controls src=/w.webm poster=/none.png></video>`, `a.controls = false`},
	} {
		pages := map[string]string{"/": "<!DOCTYPE html><body>" + c.page}
		for k, v := range files {
			pages[k] = v
		}
		at := site(t, pages) + "/"
		ask := func(b *strings.Builder, a asker) {
			a.run("0")
			fmt.Fprintf(b, "=== %d\n%s", i, uaText(t, a.do("DOM.getDocument", `{"depth":-1,"pierce":true}`), i < 2))
			if c.then != "" {
				for _, s := range []string{c.then, "0", "0"} {
					a.run(s)
				}
				fmt.Fprintf(b, "=== %s\n%s", c.then, uaText(t, a.do("DOM.getDocument", `{"depth":-1,"pierce":true}`), i < 2))
			}
		}
		if chromium != "" {
			ask(&want, newChromium(t, chromium, at))
		}
		ask(&got, newOwn(t, at))
	}
	const name = "testdata/mediashadow.txt"
	if chromium != "" {
		if err := os.WriteFile(name, []byte(want.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	g, w := strings.Split(got.String(), "\n"), strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	step, wrong := "", 0
	for i := 0; i < min(len(g), len(w)); i++ {
		if strings.HasPrefix(w[i], "=== ") {
			step = w[i]
		}
		if g[i] != w[i] {
			if wrong++; wrong > 40 {
				break
			}
			t.Errorf("%s, line %d\n got %s\nwant %s", step, i, g[i], w[i])
		}
	}
	if len(g) != len(w) {
		t.Errorf("%d lines, not %d", len(g), len(w))
	}
}

// The tree follows a sound that plays and one that is muted.
func TestMediaShadowFollows(t *testing.T) {
	b, err := os.ReadFile("../content/testdata/beep.wav")
	if err != nil {
		t.Fatal(err)
	}
	o := newOwn(t, site(t, map[string]string{"/": `<!DOCTYPE html><audio id=a controls src=/b.wav></audio>`, "/b.wav": string(b)})+"/")
	o.run("0")
	o.do("DOM.getDocument", `{"depth":-1,"pierce":true}`)
	has := func(script, want string) {
		t.Helper()
		got := strings.Join(o.run(script), "\n")
		if !strings.Contains(got, want) {
			t.Errorf("%s: no %s in\n%s", script, want, got)
		}
	}
	has("a.muted = true", `"value":"unmute"`)
	has("a.play()", `"value":"phase-ready state-playing"`)
	has("a.pause()", `"value":"phase-ready state-stopped"`)
	if got := o.run("0"); len(got) > 0 {
		t.Errorf("it stands still, and there came %s", got)
	}
}
