package content

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// TestScriptsSeeWhatIsParsed has scripts look at the document while it is
// parsed. What they are to see is what Chromium 156 shows them.
func TestScriptsSeeWhatIsParsed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		if r.URL.Path == "/slow.js" {
			time.Sleep(50 * time.Millisecond)
			w.Write([]byte(`say("slow", ids() + " | " + document.readyState + " " + document.currentScript.nextSibling)`))
			return
		}
		w.Write([]byte(`say("defer", ids() + " | " + document.readyState)`))
	}))
	defer srv.Close()
	for file, want := range map[string]string{
		"parsing": `head: null null 1 0
saw: HEAD late
sheet: 1
saw: BODY one
saw: BODY outer
saw: DIV two
inline: late one outer two | 2 | last true | SCRIPT
color: rgb(1, 2, 3), next null
saw: DIV three
slow: late one outer two three | loading null
custom: x in DIV
saw: DIV x
write: late one outer two three x written
saw: BODY written
saw: BODY four
end: late one written four | loading
saw: BODY five
saw: BODY six
saw: BODY seven
defer: late one written four five six seven | interactive
ready: late one written four five six seven`,
		// Chromium gives the body its id later, when it comes to its tag.
		"headwrite": `b|<p id="w1">w1</p>|3
BODY
w1 a`,
	} {
		t.Run(file, func(t *testing.T) {
			b, err := os.ReadFile("testdata/" + file + ".html")
			if err != nil {
				t.Fatal(err)
			}
			p, err := LoadHTMLWithOptions(t.Context(), srv.URL+"/", string(b), Options{ViewportWidth: 320, ViewportHeight: 240, Settle: 10 * time.Millisecond})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			got, err := p.EvalV8(t.Context(), `R.join("\n")`)
			if err != nil || got != want {
				g, w := strings.Split(strings.TrimSpace(got), "\n"), strings.Split(want, "\n")
				for i := range max(len(g), len(w)) {
					a, b := "", ""
					if i < len(g) {
						a = g[i]
					}
					if i < len(w) {
						b = w[i]
					}
					if a != b {
						t.Errorf("line %d: %q, Chromium %q", i+1, a, b)
					}
				}
				t.Error(err, p.JSErrors)
			}
		})
	}
}

// A load that is stopped at a script leaves out what follows it.
func TestStoppedParser(t *testing.T) {
	load, stop := context.WithCancel(t.Context())
	defer stop()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stop()
		<-r.Context().Done()
	}))
	defer srv.Close()
	p, err := LoadHTMLWithOptions(t.Context(), srv.URL+"/", `<!doctype html><p id=one>one</p><script src=/never.js></script><p id=two>two</p>`,
		Options{Load: load, ViewportWidth: 320, ViewportHeight: 240, Settle: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if got, err := p.EvalV8(t.Context(), `document.body.innerText + document.getElementById("two")`); err != nil || got != "onenull" {
		t.Errorf("%q, %v", got, err)
	}
}
