package content

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func liveDoc(t *testing.T, html string, opt Options) *Page {
	t.Helper()
	p, err := LoadHTMLWithOptions(context.Background(), "https://example.test/", html, opt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p
}

func saidIn(t *testing.T, p *Page, first string) string {
	t.Helper()
	v, err := p.EvalConsole(first + "document.getElementById(\"out\").textContent")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Trim(v, "\"")
}

// TestDisplay has a window of 1000 by 700 on a screen of 1920 by 1080, as Chromium says it.
func TestDisplay(t *testing.T) {
	at := Display{Screen: Area{W: 1920, H: 1080}, Free: Area{W: 1920, H: 1032}, Window: Area{X: 100, Y: 50, W: 1016, H: 839}, X: 108, Y: 137, Ratio: 1}
	p := liveDoc(t, `<!doctype html><style>#a{width:1px}@media (device-width:1920px) and (device-height:1080px){#a{width:2px}}</style><div id=a></div><p id=out></p><script>
const out=document.getElementById("out");
window.say=()=>[screen.width,screen.height,screen.availWidth,screen.availHeight,screen.availTop,outerWidth,outerHeight,screenX,screenTop,innerWidth,screen.isExtended,screen.orientation.type,
 matchMedia("(device-width:1920px)").matches,matchMedia("(device-aspect-ratio:16/9)").matches,getComputedStyle(a).width].join(" ");
out.textContent=say();</script>`, Options{ViewportWidth: 1000, ViewportHeight: 700, Where: func() Display { return at }})
	if got, want := saidIn(t, p, ""), "1920 1080 1920 1032 0 1016 839 100 50 1000 false landscape-primary true true 2px"; got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
	at.Screen, at.Window.X, at.More = Area{X: 1920, W: 1280, H: 1440}, 2000, true // moved to another
	if got, want := saidIn(t, p, "out.textContent=say();"), "1280 1440 1920 1032 0 1016 839 2000 50 1000 true portrait-primary false false 1px"; got != want {
		t.Errorf("on another screen\n got %s\nwant %s", got, want)
	}
	if x, y := p.onScreen(10, 20); x != 118 || y != 157 {
		t.Errorf("(10,20) of the page is at %v,%v on the screen", x, y)
	}
}

// TestFrameSizeAtOnce: a script that gives an iframe another size finds that in it.
func TestFrameSizeAtOnce(t *testing.T) {
	p := liveDoc(t, `<!doctype html><iframe id=f style="width:300px;height:150px;border:0"></iframe><p id=out></p><script>
const w=f.contentWindow,d=w.document,s=d.createElement("style");s.textContent="@media (max-width:100px){body{color:red}}";d.head.append(s);
let told=0;w.addEventListener("resize",()=>told++);
const say=()=>[w.innerWidth,w.innerHeight,w.matchMedia("(width)").matches,w.matchMedia("(max-width:100px)").matches,w.getComputedStyle(d.body).color].join(" ");
const all=[say()];f.style.width="80px";all.push(say());f.style.width="0";all.push(say());f.style.height="0";all.push(say(),told);
document.getElementById("out").textContent=all.join("|");</script>`, Options{ViewportWidth: 800, ViewportHeight: 600})
	if got, want := saidIn(t, p, ""), "300 150 true false rgb(0, 0, 0)|80 150 true true rgb(255, 0, 0)|0 150 false true rgb(255, 0, 0)|0 0 false true rgb(255, 0, 0)|0"; got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
}

// TestHiddenFrameAnswersWhileScriptsLoad has a page that waits for a slow script
// while its timer, the load of a hidden frame and that frame's answer come.
func TestHiddenFrameAnswersWhileScriptsLoad(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/slow.js":
			select {
			case <-time.After(1500 * time.Millisecond):
			case <-r.Context().Done():
			}
			w.Header().Set("Content-Type", "text/javascript")
			io.WriteString(w, "said.push('script')")
		case "/frame":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, "<script>onmessage=e=>e.source.postMessage('answer','*')</script>")
		default:
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, "<!doctype html><p id=out></p><script>const said=[];onmessage=e=>said.push(e.data);setTimeout(()=>said.push('timer'),1);"+
				"const f=document.createElement('iframe');f.style.display='none';f.src='/frame';f.onload=()=>f.contentWindow.postMessage('ask','*');document.documentElement.append(f)</script>"+
				"<script src=/slow.js></script><script>document.getElementById('out').textContent=said.join(' ')</script>")
		}
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL, Options{WallClock: true, Settle: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if got := saidIn(t, p, ""); got != "timer answer script" {
		t.Errorf("%q, want timer answer script", got)
	}
}
