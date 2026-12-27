package devtools

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Answers of other sites that may not be read are issues only while the client looks at
// the requests.
func TestCORSIssues(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/data", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("1")) })
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/boxed" {
			w.Header().Set("Content-Security-Policy", "sandbox allow-scripts")
		}
		_, _ = w.Write([]byte(`<!doctype html><title>x</title><script>const ask = () => fetch("http://localhost:" + location.port + "/data").catch(() => 0); var asked = ask()</script>`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	id := regexp.MustCompile(`"requestId":"[^"]*",?`)
	names := strings.NewReplacer(srv.URL, "SITE", strings.Replace(srv.URL, "127.0.0.1", "localhost", 1), "OTHER")
	compare(t, "testdata/corsissues.txt", srv.URL+"/", func(c asker) string {
		var b strings.Builder
		tell := func(name string, l []string) {
			if o, ok := c.(*own); ok {
				l = append(l, o.run("asked = Promise.resolve(asked); 0")...)
				l = append(l, o.over("asked")...)
				o.calm(200 * time.Millisecond)
				l = append(l, o.take()...)
			}
			fmt.Fprintf(&b, "=== %s\n", name)
			for _, m := range append(l, c.run("0")...) {
				if strings.Contains(m, `"CorsIssue"`) {
					for _, part := range []string{`"corsError":"\w+"`, `"initiatorIPAddressSpace":"\w+"`, `"initiatorIsSecureContext":\w+`, `"initiatorOrigin":"[^"]*"`, `"request":\{[^}]*\}`} {
						fmt.Fprintf(&b, "%s ", names.Replace(id.ReplaceAllString(regexp.MustCompile(part).FindString(m), "")))
					}
					b.WriteByte('\n')
				}
			}
		}
		tell("from before", c.do("Audits.enable", ""))
		tell("without the network", c.run("asked = ask(); 0"))
		tell("the network on", c.do("Network.enable", ""))
		tell("with the network", c.run("asked = ask(); 0"))
		tell("issues again", append(c.do("Audits.disable", ""), c.do("Audits.enable", "")...))
		l := c.do("Page.navigate", `{"url":"`+srv.URL+`/boxed"}`)
		l = append(l, c.run("0")...)
		if o, ok := c.(*own); ok {
			for end := time.Now().Add(20 * time.Second); !strings.HasSuffix(o.b.page.URL, "/boxed") && time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
				o.b.tick()
			}
			o.loaded()
			o.s.Shows()
		}
		tell("in a sandbox", append(l, c.run("0")...))
		tell("the network off", c.do("Network.disable", ""))
		tell("without it again", c.run("asked = ask(); 0"))
		return b.String()
	})
}
