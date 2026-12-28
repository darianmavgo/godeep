package devtools

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

var backendIDs = regexp.MustCompile(`"backendNodeId":\d+`)

// TestStopsAtChanges compares where scripts stop that change the tree below a breakpoint,
// and what the client has heard by then, with testdata/domstops.txt, what Chromium said.
func TestStopsAtChanges(t *testing.T) {
	s := site(t, map[string]string{"/": `<!doctype html><style>.b::before{content:"x"}</style><div id=w><ul id=l><li id=b>1</li><li id=c>2</li><li id=d>3</li></ul><span id=s>x</span><p id=q class=b>k</p><p id=a>1</p><i id=h></i><input id=i><iframe id=f></iframe></div><div id=n><p id=m>1</p></div><script>h.attachShadow({mode: "open"}).innerHTML = "<b>in</b>"</script>`})
	say := func(b interface{ do(m, p string) []string }) string {
		var out strings.Builder
		tell := func(l []string) (paused bool) {
			for _, m := range l {
				var v struct {
					Method string
					Params json.RawMessage
				}
				if _ = json.Unmarshal([]byte(m), &v); v.Method == "Debugger.paused" {
					var p struct {
						Reason string
						Data   map[string]any
					}
					_ = json.Unmarshal(v.Params, &p)
					d, _ := json.Marshal(p.Data)
					fmt.Fprintf(&out, "stopped: %s %s\n", p.Reason, d)
					paused = true
				} else if strings.HasPrefix(v.Method, "DOM.child") {
					var p any
					_ = json.Unmarshal(v.Params, &p)
					v.Params, _ = json.Marshal(p) // in the same order
					fmt.Fprintf(&out, "%s %s\n", v.Method, backendIDs.ReplaceAll(v.Params, []byte(`"backendNodeId":0`)))
				}
			}
			return paused
		}
		o, isOwn := b.(*own)
		if isOwn {
			o.b.idle = func() {
				l := o.got
				if o.got = nil; tell(l) {
					o.s.Receive([]byte(`{"id":100000,"method":"Debugger.resume"}`))
				}
			}
		}
		b.do("DOM.enable", "{}")
		b.do("Debugger.enable", "{}")
		b.do("DOM.getDocument", `{"depth":-1,"pierce":true}`)
		for _, step := range []string{"#w subtree-modified", "c.remove()", "s.remove()", "q.remove()", "h.remove()", "i.remove()", "f.remove()", "w.prepend(a)", "b.textContent = 'new'", "d.innerHTML = '<b>1</b><b>2</b>'", "d.id = 'e'; e.remove()", "w.after(l)",
			"#a node-removed", "a.remove()", "#m node-removed", "#n subtree-modified", "m.remove()", "n.append(m)", "m.remove()"} {
			fmt.Fprintf(&out, "== %s\n", step)
			if q, kind, ok := strings.Cut(step, " "); ok && q[0] == '#' {
				l := b.do("DOM.querySelector", fmt.Sprintf(`{"nodeId":1,"selector":%q}`, q))
				var v struct{ Result struct{ NodeID int } }
				_ = json.Unmarshal([]byte(l[len(l)-1]), &v)
				tell(b.do("DOMDebugger.setDOMBreakpoint", fmt.Sprintf(`{"nodeId":%d,"type":%q}`, v.Result.NodeID, kind)))
				continue
			}
			e, _ := json.Marshal("setTimeout(() => { " + step + " }, 0); 0")
			tell(b.do("Runtime.evaluate", fmt.Sprintf(`{"expression":%s}`, e)))
			for range 8 {
				if !isOwn {
					time.Sleep(100 * time.Millisecond)
				}
				if tell(b.do("Runtime.getHeapUsage", "{}")) {
					tell(b.do("Debugger.resume", "{}"))
				}
			}
		}
		return out.String()
	}
	const file = "testdata/domstops.txt"
	if c := os.Getenv("DEVTOOLS_CHROMIUM"); c != "" {
		if err := os.WriteFile(file, []byte(say(newChromium(t, c, s+"/"))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Split(strings.ReplaceAll(string(b), "\r", ""), "\n== ")
	got := strings.Split(say(newOwn(t, s+"/")), "\n== ")
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Errorf("--- got\n%s\n--- want\n%s", append(got, make([]string, i+1)...)[i], want[i])
		}
	}
}
