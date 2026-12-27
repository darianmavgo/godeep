package content

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// What a script in the page imports is found from the document's base, whatever the
// script is called, and asked for in the name of the document.
func TestInlineImportBase(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<base href="/deep/"><script>var said = []; function say(w, i) { i.then((m) => said.push(w + m.default), (e) => said.push(w + e)) } say("page ", import("./a.mjs"))</script><iframe srcdoc="<script>parent.say('frame ', import('./b.mjs'))</script>"></iframe>`)
		case "/deep/a.mjs", "/deep/b.mjs":
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = io.WriteString(w, `export default "`+r.URL.Path+" for "+r.Header.Get("Referer")[len("http://"+r.Host):]+`"`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{ViewportWidth: 800, ViewportHeight: 600, Settle: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got, want := "", `"frame /deep/b.mjs for /|page /deep/a.mjs for /"`
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && got != want; time.Sleep(20 * time.Millisecond) {
		p.Tick()
		got, _ = p.Runtime.EvalValue(`said.sort().join("|")`, "test")
	}
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
