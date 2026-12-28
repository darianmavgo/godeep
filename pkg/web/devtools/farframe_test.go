package devtools

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A frame from another site has a session of its own, which can send it to another page
// too. It is answered when that is there. As recorded from Chromium 162; which of the
// answer and Target.targetInfoChanged comes first isn't compared.
func TestFarFrameNavigates(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/none":
			w.WriteHeader(http.StatusNoContent)
			return
		case "/cut":
			c, _, _ := w.(http.Hijacker).Hijack()
			_ = c.Close()
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, "<!DOCTYPE html><title>%s</title><link rel=icon href=data:,>", r.URL.Path)
	}))
	defer srv.Close()
	other := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	say := func(c asker) string {
		var b strings.Builder
		c.do("Target.setAutoAttach", `{"autoAttach":true,"waitForDebuggerOnStart":false,"flatten":true}`)
		session := ""
		for _, m := range c.run(`new Promise((r) => { const f = document.createElement("iframe"); f.src = "` + other + `/in"; f.onload = r; document.body.append(f) })`) {
			if id := attachedTo.FindStringSubmatch(m); id != nil {
				session = id[1]
			}
		}
		ask := func(what, params string) {
			fmt.Fprintf(&b, "%s %s\n", what, strings.ReplaceAll(params, other, "OTHER"))
			for _, m := range c.do(what, params[:len(params)-1]+`},"sessionId":"`+session+`"`) {
				if !strings.Contains(m, `"method":`) {
					var v struct {
						Error  *struct{ Message string }
						Result struct {
							LoaderID, ErrorText string
							Result              struct{ Value any }
						}
					}
					if err := json.Unmarshal([]byte(m), &v); err != nil {
						t.Fatal(err, m)
					}
					if v.Error != nil {
						b.WriteString("  error: " + v.Error.Message + "\n")
					} else if what == "Page.navigate" {
						fmt.Fprintf(&b, "  loader: %v %s\n", v.Result.LoaderID != "", v.Result.ErrorText)
					} else {
						fmt.Fprintf(&b, "  %v\n", v.Result.Result.Value)
					}
				}
			}
		}
		title := `{"expression":"document.title + location.hash"}`
		for _, to := range []string{"nothing", other + "/next", other + "/next#a", other + "/next#b", other + "/last"} {
			ask("Page.navigate", `{"url":"`+to+`"}`)
			ask("Runtime.evaluate", title)
		}
		ask("Page.navigate", `{"url":"about:blank","frameId":"0123456789ABCDEF0123456789ABCDEF"}`)
		ask("Page.reload", `{}`)
		ask("Page.navigate", `{"url":"`+other+`/none"}`)
		ask("Page.navigate", `{"url":"`+other+`/cut"}`) // in Gomium the session ends with it
		return b.String()
	}
	file := filepath.Join("testdata", "farframe.txt")
	if at := os.Getenv("DEVTOOLS_CHROMIUM"); at != "" {
		if err := os.WriteFile(file, []byte(say(newChromium(t, at, srv.URL+"/"))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if d := lineDiff(say(newOwn(t, srv.URL+"/")), strings.ReplaceAll(string(want), "\r\n", "\n")); d != "" {
		t.Error(d)
	}
}

// The document of a frame from another site is in the tree of its own session only: the
// page's tells of the element again when such a page comes first, and of no later one.
func TestFarFrameTree(t *testing.T) {
	like(t, "farframetree", map[string]string{
		"/":     `<!DOCTYPE html><title>Top</title><link rel=icon href=data:,><script>var O = location.origin.replace("127.0.0.1", "localhost")</script><p>Text`,
		"/in":   `<!DOCTYPE html><title>In</title><p>In`,
		"/next": `<!DOCTYPE html><title>Next</title><p>Next`,
	}, `DOM.enable {}`, `DOM.getDocument {"depth":-1}`,
		`run new Promise((r) => { const f = document.createElement("iframe"); f.src = O + "/in"; f.onload = r; document.body.append(f) })`,
		`run new Promise((r) => { const f = document.querySelector("iframe"); f.onload = r; f.src = O + "/next" })`,
		`DOM.getDocument {"depth":-1,"pierce":true}`)
}
