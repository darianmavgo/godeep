package devtools

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestFormIssues: a page tells of its forms by itself, when it is there, when the tools
// come and when it gets more fields, as Chromium 162 does (testdata/formissues.txt).
func TestFormIssues(t *testing.T) {
	mux := http.NewServeMux()
	page := func(at, body string) {
		mux.HandleFunc(at, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<!DOCTYPE html><title>x</title>" + body))
		})
	}
	page("/", `<input>`)
	page("/all", `<form><input id=same><input id=same><label>a</label><input name=email autocomplete=""><input name=q autocomplete="e-mail"><input id=k aria-labelledby=none><label for=q>q</label><label for=gone>g</label><input type=checkbox><input type=submit></form><select></select><textarea></textarea>`)
	page("/frame", `<input id=ok><iframe src="/"></iframe>`)
	page("/none", `<p id=p>x</p>`)
	page("/shadow", `<input id=a><label>in the page</label><div><template shadowrootmode=open><input><input id=a><label>in the tree</label><input id=b><input id=b><label for=none>n</label></template></div>
<form><div><template shadowrootmode=closed><input name=email><form><input autocomplete=""></form></template></div><input id=ok></form>`)
	page("/late", `<div id=d></div>`)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	kind := regexp.MustCompile(`"errorType":"(\w+)"`)
	attr := regexp.MustCompile(`"violatingNodeAttribute":"([^"]*)"`)
	node := regexp.MustCompile(`"violatingNodeId":(\d+)`)
	say := func(c asker) string {
		var b strings.Builder
		tell := func(name string, l []string) {
			if o, ok := c.(*own); ok {
				o.calm(600 * time.Millisecond)
				l = append(l, o.take()...)
			} else {
				time.Sleep(600 * time.Millisecond)
			}
			l = append(l, c.run("0")...)
			fmt.Fprintf(&b, "=== %s\n", name)
			nodes := map[string]int{}
			for _, m := range l {
				if k := kind.FindStringSubmatch(m); k != nil && strings.Contains(m, "GenericIssue") {
					n := node.FindStringSubmatch(m)[1]
					if nodes[n] == 0 {
						nodes[n] = len(nodes) + 1
					}
					fmt.Fprintf(&b, "%s %q node %d\n", k[1], attr.FindStringSubmatch(m)[1], nodes[n])
				}
			}
		}
		tell("tools come", c.do("Audits.enable", ""))
		tell("a field more", c.run(`document.body.append(document.createElement("input")); 0`))
		tell("two at once", c.run(`document.body.append(document.createElement("input"), document.createElement("select")); 0`))
		tell("a box to tick", c.run(`const x = document.createElement("input"); x.type = "checkbox"; document.body.append(x); 0`))
		tell("a form", c.run(`document.body.append(document.createElement("form")); 0`))
		tell("one gone", c.run(`document.querySelector("input").remove(); 0`))
		tell("a name", c.run(`document.querySelector("input").name = "n"; 0`))
		tell("asked", c.do("Audits.checkFormsIssues", ""))
		for _, at := range []string{"/all", "/frame", "/none", "/shadow", "/late", "/"} {
			l := c.do("Page.navigate", `{"url":"`+srv.URL+at+`"}`)
			l = append(l, c.run("0")...)
			if o, ok := c.(*own); ok {
				o.loaded()
			}
			tell(at, l)
			if at == "/late" {
				tell("a shadow tree", c.run(`d.attachShadow({mode: "open"}).innerHTML = "<input>"; 0`))
				tell("a field more in it", c.run(`d.shadowRoot.append(document.createElement("textarea")); 0`))
			}
		}
		tell("again on", append(c.do("Audits.disable", ""), c.do("Audits.enable", "")...))
		return b.String()
	}
	file := filepath.Join("testdata", "formissues.txt")
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		c := newChromium(t, chromium, srv.URL+"/")
		time.Sleep(time.Second)
		if err := os.WriteFile(file, []byte(say(c)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "=== ")
	got := strings.Split(say(stays(newOwn(t, srv.URL+"/"))), "=== ")
	for i := range min(len(got), len(want)) {
		if got[i] != want[i] {
			t.Errorf("step %d\n--- got\n%s--- want\n%s", i, got[i], want[i])
		}
	}
}
