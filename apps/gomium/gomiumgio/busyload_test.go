package gomiumgio

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// A hidden frame loads, tells of it and answers between the scripts of a page that is
// busy, and doesn't wait for the last of them. Its page needn't have settled for that.
func TestFrameAnswersBetweenScripts(t *testing.T) {
	s := newWebSite(t)
	s.page("app.test/", `<!doctype html><body><script>
const said = [], f = document.createElement("iframe");
f.style.display = "none";
f.src = "/frame";
f.onload = () => { said.push("load"); f.contentWindow.postMessage("ask", "*"); };
onmessage = (e) => said.push(e.data);
document.body.append(f);
</script>`+strings.Repeat(`<script src="/s.js"></script><script>for (const t = performance.now(); performance.now() - t < 120;);</script>`, 8)+
		`<script>said.push("end"); onload = () => { document.title = said.join(" "); }</script>`)
	s.page("app.test/frame", `<script>onmessage = async (e) => e.source.postMessage("answer", e.origin); setInterval(() => {}, 20);</script>`)
	s.at("app.test/s.js", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		w.Header().Set("Content-Type", "text/javascript")
	})
	b := s.open(t, s.profile(), "https://app.test/")
	b.title("load answer end")
}
