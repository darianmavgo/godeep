package content

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// When a frame and its window have their load events, and what a late script's
// document.write does, as in Chromium 162.
func TestFrameLoadOrder(t *testing.T) {
	const told = `<!doctype html><script>for(const e of ["load","pageshow"])addEventListener(e,()=>parent.log("in "+e))</script>`
	for _, c := range [][2]string{
		{`<script type=module>parent.log("m");setTimeout(()=>{parent.log("timer");document.write("W");document.close();parent.log("closed")},0)</script>I`, "m|in load|LOAD I|in pageshow|timer|LOAD W|closed"},
		{`<script type=module>document.write("W");parent.log("wrote");document.close()</script>I`, "wrote|in load|LOAD I|in pageshow"},
		{`<script>onload=()=>{parent.log("L");document.write("W");document.close();parent.log("closed")}</script>I`, "in load|L|closed|LOAD W"},
		{`<script>setTimeout(()=>{parent.log("timer");document.write("W");document.close();parent.log("closed")},0)</script>I`, "in load|LOAD I|in pageshow|timer|LOAD W|closed"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			if r.URL.Path == "/f" {
				_, _ = w.Write([]byte(told + c[0]))
				return
			}
			_, _ = w.Write([]byte(`<!doctype html><body><script>var l=[];function log(s){l.push(s)}</script><iframe src=/f onload="log('LOAD '+contentDocument.body.textContent)"></iframe>`))
		}))
		p, err := LoadWithOptions(context.Background(), srv.URL+"/", Options{ViewportWidth: 800, ViewportHeight: 600, Settle: 3 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		got, want := "", `"`+c[1]+`"`
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && got != want; time.Sleep(20 * time.Millisecond) {
			p.Tick()
			got, _ = p.Runtime.EvalValue(`l.join("|")`, "test")
		}
		if got != want {
			t.Errorf("%s:\n%q, want\n%q", c[0], got, want)
		}
		_ = p.Close()
		srv.Close()
	}
}

// A frame whose page has no scripts is written anew by a javascript address,
// and tells of that load too.
func TestFrameWrittenByAddress(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body>`)
	evals(t, p, [][2]string{{`var said = "", n = 0, f = document.createElement("iframe"); f.srcdoc = "<p>I"; f.onload = () => {
		said += f.contentDocument.body.textContent;
		if (++n === 1) f.contentWindow.location = "javascript:'made'";
	}; document.body.append(f); said`, ""}})
	got := ""
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && got != `"Imade"`; time.Sleep(20 * time.Millisecond) {
		p.Tick()
		got, _ = p.Runtime.EvalValue("said", "test")
	}
	if got != `"Imade"` {
		t.Errorf("the frame's loads: %s", got)
	}
}

// Frames whose address is a script show the text it gives, as in Chromium 162.
func TestFrameWithScriptAddress(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body>`)
	evals(t, p, [][2]string{{`var said = [];
		for (const u of ["javascript:'a'", "javascript:1", "javascript:'<b>'+location.href", "javascript:document.write('w');document.close()"]) {
			const f = document.createElement("iframe"), i = said.length;
			said.push("");
			f.onload = () => { said[i] += "L" + f.contentDocument.body.textContent; };
			f.src = u;
			document.body.append(f);
		}
		var n = document.createElement("iframe"), a = document.createElement("a");
		n.name = "to"; a.target = "to"; a.href = "javascript:'link'"; document.body.append(n, a); a.click();
		n.contentDocument.body.textContent`, ""}})
	const want = `"La|L|Labout:blank|Lw|link|5"`
	got := ""
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && got != want; time.Sleep(20 * time.Millisecond) {
		p.Tick()
		got, _ = p.Runtime.EvalValue(`[...said, n.contentDocument.body.textContent, document.querySelectorAll("iframe").length].join("|")`, "test")
	}
	if got != want {
		t.Errorf("%s, want %s", got, want)
	}
}
