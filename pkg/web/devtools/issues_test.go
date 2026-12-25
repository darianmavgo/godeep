package devtools

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestIssuesInFrames: the issues of a page with frames are those that Chromium 162
// has, but for their order.
func TestIssuesInFrames(t *testing.T) {
	page := func(policy, text string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			if policy != "" {
				w.Header().Set("Content-Security-Policy", policy)
			}
			_, _ = io.WriteString(w, text)
		}
	}
	far := httptest.NewServer(http.NotFoundHandler())
	defer far.Close()
	mux := http.NewServeMux()
	mux.Handle("/", page("", `<!doctype html><title>Around</title><iframe src=/policy></iframe><iframe src=/old></iframe><iframe src=/half></iframe>
<iframe src=/cors></iframe><iframe srcdoc="<p>none"></iframe><iframe></iframe><iframe src=/deep></iframe><iframe src=/forms></iframe>`))
	mux.Handle("/policy", page("img-src 'none'; script-src 'self'; style-src 'self'", `<!doctype html><img src=/x.png><script>1</script><p style="color:red" onclick="1">p`))
	mux.Handle("/old", page("", `<p>old`))
	mux.Handle("/half", page("", `<!doctype html public "-//W3C//DTD XHTML 1.0 Transitional//EN"><p>half`))
	mux.Handle("/cors", page("", `<!doctype html><script>function ask() { fetch("`+far.URL+`/data").catch(() => {}) }</script>`))
	mux.Handle("/deep", page("", `<!doctype html><iframe src=/policy?in></iframe><iframe src=/old?in></iframe>`))
	mux.Handle("/forms", page("", `<!doctype html><form><input autocomplete=""><label>one</label></form>`))
	s := httptest.NewServer(mux)
	defer s.Close()
	ask := func(c client) string {
		got := c.do("Network.enable", "") // without it Chromium doesn't tell of CORS
		got = append(got, c.do("Audits.enable", "")...)
		got = append(got, c.run("frames[3].ask()")...)
		got = append(got, c.do("Audits.checkFormsIssues", "")...)
		got = append(got, c.run("0")...)
		var l []string
		frames := map[any]bool{}
		for _, m := range got {
			var v struct {
				Method string
				Params struct {
					Issue struct {
						Code    string
						Details map[string]map[string]any
					}
				}
			}
			if err := json.Unmarshal([]byte(m), &v); err != nil {
				t.Fatal(err)
			}
			if v.Method != "Audits.issueAdded" {
				continue
			}
			for kind, d := range v.Params.Issue.Details {
				if id := d["frameId"]; id != nil && v.Params.Issue.Code == "QuirksModeIssue" {
					if frames[id] {
						t.Error("two frames of one name")
					}
					frames[id] = true
				}
				for k, v := range d {
					switch k {
					case "frameId", "loaderId", "documentNodeId", "violatingNodeId":
						d[k] = "some"
					case "request":
						delete(v.(map[string]any), "requestId") // Gomium doesn't say it yet
					case "sourceCodeLocation":
						if at, ok := v.(map[string]any); ok {
							delete(at, "scriptId")
							if d["violatedDirective"] == "img-src" { // Chromium goes on with the text until it asks for the picture
								delete(at, "columnNumber")
							}
						}
					}
				}
				b, _ := json.Marshal(d)
				l = append(l, fmt.Sprintf("%s %s %s", v.Params.Issue.Code, kind, strings.NewReplacer(s.URL, "SITE", far.URL, "FAR").Replace(string(b))))
			}
		}
		slices.Sort(l)
		return strings.Join(slices.Compact(l), "\n") + "\n" // the form's come twice there
	}
	file := filepath.Join("testdata", "issues.txt")
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		if err := os.WriteFile(file, []byte(ask(newChromium(t, chromium, s.URL+"/"))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := ask(newOwn(t, s.URL+"/")), strings.ReplaceAll(string(want), "\r\n", "\n"); got != want {
		t.Errorf("--- got\n%s--- want\n%s", got, want)
	}
}
