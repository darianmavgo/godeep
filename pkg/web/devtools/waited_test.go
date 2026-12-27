package devtools

import (
	"fmt"
	"strings"
	"testing"
)

// What Chromium 162 says of synchronous requests that fail: where the script waits for
// them. Of others it only tells the address.
func TestSynchronousFails(t *testing.T) {
	p := newProbe(t, `<script>
function one(u) {
  const x = new XMLHttpRequest();
  x.open("GET", u, false);
  x.send();
}
function go() { try { one("/missing"); } catch (e) { console.log("caught", e.name) }
  try { one("http://127.0.0.1:1/"); } catch (e) { console.log("caught", e.name) }
  try { one("http://localhost:"+location.port+"/other"); } catch (e) { console.log("caught", e.name) }
  fetch("/missing");
}
go();
</script>`)
	p.call("Log.enable", "")
	for range 100 {
		p.b.tick()
	}
	page := p.b.page.Address()
	var got []string
	for _, e := range p.events("Log.entryAdded") {
		s := fmt.Sprint(at(e, "entry.source"), " ", strings.TrimPrefix(fmt.Sprint(at(e, "entry.text")), "Failed to load resource: "), " ",
			strings.Replace(fmt.Sprint(at(e, "entry.url")), page, "/", 1), " ", at(e, "entry.lineNumber"))
		l, _ := at(e, "entry.stackTrace.callFrames").([]any)
		for _, f := range l {
			s += fmt.Sprint(" ", at(f, "functionName"), ":", at(f, "lineNumber"), ":", at(f, "columnNumber"))
		}
		if at(e, "entry.source") != "security" {
			got = append(got, strings.ReplaceAll(s, strings.TrimSuffix(strings.Split(page, ":")[2], "/"), "PORT"))
		}
	}
	const missing = "network the server responded with a status of 404 (Not Found) "
	want := []string{
		missing + "/ 4 one:4:4 go:6:22 :11:0",
		"network net::ERR_UNSAFE_PORT / 4 one:4:4 go:7:8 :11:0",
		"javascript Access to XMLHttpRequest at 'http://localhost:PORT/other' from origin 'http://127.0.0.1:PORT' has been blocked by CORS policy: No 'Access-Control-Allow-Origin' header is present on the requested resource. / 4 one:4:4 go:8:8 :11:0",
		"network net::ERR_FAILED / 4 one:4:4 go:8:8 :11:0",
		missing + "/missing <nil>",
	}
	for i := range max(len(got), len(want)) {
		g, w := "", ""
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g != w {
			t.Errorf("message %d\n got %s\nwant %s", i, g, w)
		}
	}
}
