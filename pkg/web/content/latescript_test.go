package content

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// A script element that was in the page before it had an address or a text runs
// when it gets one, once, as in Chromium 162.
func TestScriptFilledLater(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = fmt.Fprintf(w, "ran.push(%q)", r.URL.RawQuery)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, `<!doctype html><head><script>
var ran = [];
function put(fill, el) { const s = el || document.createElement("script"); if (!el) document.head.appendChild(s); fill(s); return s; }
document.addEventListener("readystatechange", () => ran.push(document.readyState[0]), { once: true });
</script></head><body><script id=empty></script><script id=typed type="text/plain">ran.push("typed")</script>
<script id=later defer src="/x?deferred"></script><div id=html></div>
<script>
put((s) => { s.src = "/x?prop"; });
put((s) => { s.setAttribute("src", "/x?attr"); s.src = "/x?no"; s.text = "ran.push('no')"; });
put((s) => { s.type = "module"; s.src = "/x?module"; });
put((s) => { s.src = ""; });
put((s) => { s.append("ran.push('append')"); s.append("ran.push('no')"); s.src = "/x?no"; });
put((s) => { s.text = "ran.push('text')"; });
put((s) => { s.innerHTML = "ran.push('html')"; });
put((s) => { s.textContent = "ran.push('empty')"; }, empty);
put((s) => { s.type = "text/javascript"; }, typed);       // a type is no reason to start
put((s) => { s.append(""); s.append("//"); }, typed);     // a child is
put((s) => { s.src = "/x?no"; }, later);                  // the parser runs it, with the address it had
html.innerHTML = "<script></"+"script>";
put((s) => { s.src = "/x?no"; }, html.firstChild);
put((s) => { s.type = "text/plain"; s.text = "ran.push('no')"; });
{ const d = new DOMParser().parseFromString("<script></"+"script>", "text/html"); put((s) => { s.text = "ran.push('no')"; }, d.querySelector("script")); }
{ const s = document.createElement("script"); s.text = "ran.push('no')"; s.src = "/x?no"; } // not in the page
ran.push("end");
</script>`)
	}))
	defer srv.Close()
	p, err := Load(t.Context(), srv.URL+"/", fetch.New())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for end := time.Now().Add(time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		p.Tick()
	}
	evals(t, p, [][2]string{
		{`ran.slice(0, ran.indexOf("end") + 1).join()`, "append,text,html,empty,typed,end"},
		{`ran.slice(ran.indexOf("end") + 1).sort().join()`, "attr,deferred,i,module,prop"},
	})
}
