package content

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// An XMLHttpRequest sends its body, whether or not anyone listens to the upload, from a
// page and from a worker, with no developer tools open.
func TestXHRWithBody(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/post":
			b, _ := io.ReadAll(r.Body)
			io.WriteString(w, r.Method+" "+string(b))
		case "/w.js":
			w.Header().Set("Content-Type", "text/javascript")
			io.WriteString(w, `const x = new XMLHttpRequest; x.open("POST", "/post"); x.onload = () => postMessage(x.responseText); x.send("three")`)
		default:
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<!doctype html><script>var res</script>`)
		}
	}))
	defer s.Close()
	post := func(more string) string {
		return `() => new Promise((r) => { let up = ""; const x = new XMLHttpRequest; ` + more + `; x.open("POST", "/post"); x.onload = () => r(x.responseText + up); x.send("body") })`
	}
	runCases(t, s.URL, []scriptCase{
		{"nobody listens", post(""), "POST body"},
		{"the upload is heard", post(`x.upload.onload = (e) => { up = ", " + e.loaded }`), "POST body, 4"},
		{"from a worker", `() => new Promise((r) => { new Worker("/w.js").onmessage = (e) => r(e.data) })`, "POST three"},
	})
}
