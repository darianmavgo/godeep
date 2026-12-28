package devtools

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestContainersAsked(t *testing.T) {
	like(t, "containersasked", map[string]string{"/": `<!DOCTYPE html><style>
#any { container-name: any } #size { container-type: size } #inline { container-type: inline-size; container-name: in more }
#tall { container-type: inline-size; writing-mode: vertical-rl } #scroll { container-type: scroll-state } #both { container-type: scroll-state inline-size; container-name: both }
#flat { writing-mode: horizontal-tb }</style>
<div id=any><div id=size><div id=scroll><div id=both><div id=tall><div id=inline><p id=p>x</p></div><p id=q>x</p></div><p id=r>x</p></div><p id=s>x</p></div></div></div>`},
		`DOM.getDocument {}`,
		`DOM.getContainerForNode NODE #p`,
		`DOM.getContainerForNode NODE #any`,
		`DOM.getContainerForNode NODE #p {"containerName": "more"}`,
		`DOM.getContainerForNode NODE #p {"containerName": "any"}`,
		`DOM.getContainerForNode NODE #p {"containerName": "any", "physicalAxes": "Horizontal"}`,
		`DOM.getContainerForNode NODE #p {"containerName": "none"}`,
		`DOM.getContainerForNode NODE #q {"physicalAxes": "Horizontal"}`,
		`DOM.getContainerForNode NODE #q {"physicalAxes": "Vertical"}`,
		`DOM.getContainerForNode NODE #q {"physicalAxes": "Both"}`,
		`DOM.getContainerForNode NODE #q {"logicalAxes": "Inline"}`,
		`DOM.getContainerForNode NODE #q {"logicalAxes": "Block"}`,
		`DOM.getContainerForNode NODE #r {"physicalAxes": "Horizontal"}`,
		`DOM.getContainerForNode NODE #r {"logicalAxes": "Both"}`,
		`DOM.getContainerForNode NODE #q {"queriesScrollState": true}`,
		`DOM.getContainerForNode NODE #s {"queriesScrollState": true}`,
		`DOM.getContainerForNode NODE #s {"queriesScrollState": true, "logicalAxes": "Inline"}`,
		`DOM.getContainerForNode NODE #q {"queriesScrollState": true, "logicalAxes": "Inline"}`,
		`DOM.getContainerForNode NODE #q {"queriesAnchored": true}`)
}

// TestInterestIssues compares which buttons are told of that show one popover for the interest
// of the user and another at a click, with testdata/interestissues.txt, what Chromium said.
func TestInterestIssues(t *testing.T) {
	at := site(t, map[string]string{"/": `<!DOCTYPE html><div id=rich popover><a href="/x">link</a></div><div id=plain popover>only <b>text</b></div><div id=menu popover>m</div>
<button id=a interestfor=rich popovertarget=menu>a</button><button id=b interestfor=rich commandfor=menu command=toggle-popover>b</button>
<button id=c interestfor=plain popovertarget=menu>c</button><button id=d interestfor=rich>d</button><button id=e disabled interestfor=rich popovertarget=menu>e</button>
<button id=f interestfor=rich commandfor=menu command=close>f</button><button id=g interestfor=rich popovertarget=menu aria-expanded=false aria-details=x>g</button><p id=p></p>`})
	compareWith(t, "testdata/interestissues.txt", at, func(b interface{ do(m, p string) []string }) string {
		var out strings.Builder
		b.do("DOM.getDocument", `{"depth":-1}`)
		b.do("Audits.enable", "{}")
		for _, s := range []string{`document.body.append("x")`, `d.setAttribute("popovertarget", "menu")`, `p.innerHTML = "<button id=h interestfor=rich popovertarget=menu>h</button>"`,
			`f.setAttribute("command", "show-popover")`, `plain.innerHTML = "<button>now rich</button>"`, `a.title = "again"`, `e.disabled = false`} {
			fmt.Fprintln(&out, "==", s)
			script, _ := json.Marshal(s + "; new Promise((r) => setTimeout(() => r(0), 200))")
			for _, m := range b.do("Runtime.evaluate", `{"awaitPromise":true,"expression":`+string(script)+`}`) {
				var v struct {
					Params struct {
						Issue struct {
							Details struct {
								GenericIssueDetails *struct {
									ErrorType, ViolatingNodeAttribute string
									ViolatingNodeID                   int
								}
							}
						}
					}
				}
				if _ = json.Unmarshal([]byte(m), &v); v.Params.Issue.Details.GenericIssueDetails == nil {
					continue
				}
				d := v.Params.Issue.Details.GenericIssueDetails
				id := regexp.MustCompile(`"id","(\w+)"`).FindStringSubmatch(strings.Join(b.do("DOM.describeNode", fmt.Sprintf(`{"backendNodeId":%d}`, d.ViolatingNodeID)), ""))
				fmt.Fprintln(&out, d.ErrorType, d.ViolatingNodeAttribute, id)
			}
		}
		return out.String()
	})
}

// TestSelectParts compares what is told of a closed menu and of an open list with
// testdata/selectparts.txt, what Chromium said. Its menu is an element of its own there, so
// the numbers differ.
func TestSelectParts(t *testing.T) {
	at := site(t, map[string]string{"/": `<!DOCTYPE html><title>t</title><select id=s>
  <option>one</option>
  <optgroup label=g>
    <option>two</option>
  </optgroup>
</select><select id=l size=3>
  <option>one</option>
</select>`})
	say := func(b interface{ do(m, p string) []string }) string {
		var out strings.Builder
		b.do("DOM.getDocument", "{}")
		for _, q := range []string{"#s", "#l", "optgroup", "option"} {
			var found struct{ Result struct{ NodeID int } }
			l := b.do("DOM.querySelector", fmt.Sprintf(`{"nodeId":1,"selector":%q}`, q))
			_ = json.Unmarshal([]byte(l[len(l)-1]), &found)
			l = b.do("Accessibility.getPartialAXTree", fmt.Sprintf(`{"nodeId":%d}`, found.Result.NodeID))
			var v struct {
				Result struct {
					Nodes []struct {
						Ignored    bool
						Role, Name struct{ Value string }
						ChildIDs   []string
					}
				}
			}
			_ = json.Unmarshal([]byte(l[len(l)-1]), &v)
			fmt.Fprintln(&out, "==", q)
			for _, n := range v.Result.Nodes {
				fmt.Fprintf(&out, "%s %q ignored %v, %d in it\n", n.Role.Value, n.Name.Value, n.Ignored, len(n.ChildIDs))
			}
		}
		return out.String()
	}
	compareWith(t, "testdata/selectparts.txt", at, say)
}

func compareWith(t *testing.T, file, at string, say func(interface{ do(m, p string) []string }) string) {
	t.Helper()
	if path := os.Getenv("DEVTOOLS_CHROMIUM"); path != "" {
		if err := os.WriteFile(file, []byte(say(newChromium(t, path, at+"/"))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if got := say(newOwn(t, at+"/")); got != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Errorf("--- got\n%s\n--- want\n%s", got, want)
	}
}

func TestEmptyFrames(t *testing.T) {
	like(t, "emptyframes", map[string]string{"/": `<!DOCTYPE html><iframe></iframe><iframe src="about:blank"></iframe>`},
		`Runtime.enable {}`,
		`run document.querySelector("iframe").remove()`,
		`run document.body.append(document.createElement("iframe")); 0`,
		`run frames.length`)
}

// TestSentAs compares the types and the referrer policies of requests with testdata/sentas.txt,
// what Chromium said.
func TestSentAs(t *testing.T) {
	at := site(t, map[string]string{"/": `<!DOCTYPE html><title>x</title>`, "/own": `<!DOCTYPE html><meta name=referrer content=origin><link rel=stylesheet href="/s.css"><img src="/a.png"><script src="/s.js" referrerpolicy=no-referrer></script><img src="/b.png" referrerpolicy=unsafe-url>`,
		"/s.css": `body { background: url(/c.png) }`, "/s.js": "", "/f": "x"})
	say := func(b interface{ do(m, p string) []string }) string {
		of := map[string]string{}
		tell := func(l []string) {
			for _, m := range l {
				var v struct {
					Method string
					Params struct {
						Type    string
						Request struct{ URL, ReferrerPolicy, InitialPriority string }
					}
				}
				if _ = json.Unmarshal([]byte(m), &v); v.Method == "Network.requestWillBeSent" && !strings.HasSuffix(v.Params.Request.URL, "favicon.ico") {
					of[strings.TrimPrefix(v.Params.Request.URL, at)] = fmt.Sprintln(v.Params.Type, v.Params.Request.ReferrerPolicy, v.Params.Request.InitialPriority)
				}
			}
		}
		wait := func() {
			for range 5 {
				if o, isOwn := b.(*own); isOwn {
					o.settle(100 * time.Millisecond)
				} else {
					time.Sleep(100 * time.Millisecond)
				}
				tell(b.do("Runtime.evaluate", `{"expression":"0"}`))
			}
		}
		b.do("Network.enable", "{}")
		tell(b.do("Page.navigate", `{"url":"`+at+`/own"}`))
		wait()
		tell(b.do("Runtime.evaluate", `{"expression":"fetch('/f?1'); fetch('/f?2', {referrerPolicy: 'same-origin'}); navigator.sendBeacon('/f?3', 'x'); fetch('/f?4', {keepalive: true}); new Image().src = '/f?5'; const x = new XMLHttpRequest(); x.open('GET', '/f?6'); x.send(); 0"}`))
		wait()
		var l []string
		for k, v := range of {
			l = append(l, k+" "+v)
		}
		slices.Sort(l)
		return strings.Join(l, "")
	}
	compareWith(t, "testdata/sentas.txt", at, say)
}

// TestObjectsOfTheLast asks a second client for an object that only the first one had.
func TestObjectsOfTheLast(t *testing.T) {
	at := site(t, map[string]string{"/": `<!DOCTYPE html><title>x</title>`})
	o := newOwn(t, at+"/")
	l := o.do("Runtime.evaluate", `{"expression":"({a: 1})"}`)
	id := regexp.MustCompile(`"objectId":"([^"]+)"`).FindStringSubmatch(l[len(l)-1])
	if id == nil {
		t.Fatal(l)
	}
	o.s.Close()
	o.s = NewSession(o.b, func(m []byte) { o.got = append(o.got, string(m)) })
	l = o.do("Runtime.getProperties", `{"objectId":"`+id[1]+`"}`)
	if got := l[len(l)-1]; !strings.Contains(got, "Could not find object with given id") {
		t.Error(got)
	}
}
