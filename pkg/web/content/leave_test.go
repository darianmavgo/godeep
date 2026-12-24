package content

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

const heard = `<script>const heard = [];
const hear = (e) => heard.push([e.type, e.constructor.name, e.persisted, e.cancelable, e.bubbles, e.isTrusted, document.visibilityState].join());
for (const t of ["pageshow", "pagehide", "unload"]) addEventListener(t, hear);
document.addEventListener("visibilitychange", hear);</script>`

// What Chromium 162 tells a page that is left.
func TestLeave(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<body>" + heard))
	}))
	defer srv.Close()
	p, err := Load(t.Context(), srv.URL, fetch.New())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	eval := func(js string) string {
		v, err := p.EvalV8(t.Context(), js)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if got := eval(`heard.splice(0).join("\n")`); got != "pageshow,PageTransitionEvent,false,true,true,true,visible" {
		t.Errorf("shown: %s", got)
	}
	if p.HearsLeave() {
		t.Error("nobody has asked to hear of it")
	}
	p.Leave(false)
	p.Leave(false)
	if got := eval(`heard.splice(0).join("\n")`); got != "pagehide,PageTransitionEvent,false,true,true,true,visible\nvisibilitychange,Event,,false,true,true,hidden" {
		t.Errorf("left: %s", got)
	}
}

func TestAskLeave(t *testing.T) {
	for _, c := range []struct {
		name, page  string
		hears, asks bool
	}{
		{"nobody", ``, false, false},
		{"only told", `<script>addEventListener("beforeunload", (e) => { window.got = e.constructor.name + e.cancelable + e.bubbles + "[" + e.returnValue + "]" })</script>`, true, false},
		{"preventDefault", `<script>addEventListener("beforeunload", (e) => e.preventDefault())</script>`, true, true},
		{"returnValue", `<script>addEventListener("beforeunload", (e) => { e.returnValue = "x" })</script>`, true, true},
		{"empty returnValue", `<script>addEventListener("beforeunload", (e) => { e.returnValue = "" })</script>`, true, false},
		{"handler", `<script>onbeforeunload = () => "x"</script>`, true, true},
		{"handler with false", `<script>onbeforeunload = () => false</script>`, true, true},
		{"handler with nothing", `<script>onbeforeunload = () => {}</script>`, true, false},
		{"handler with null", `<script>onbeforeunload = () => null</script>`, true, false},
		{"listener's value", `<script>addEventListener("beforeunload", () => "x")</script>`, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write([]byte("<body>" + c.page))
			}))
			defer srv.Close()
			p, err := Load(t.Context(), srv.URL, fetch.New())
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			if p.HearsLeave() != c.hears {
				t.Errorf("hears of it: %v", !c.hears)
			}
			if p.AskLeave() {
				t.Error("asks before the user has done anything")
			}
			p.everUsed.Store(true)
			if p.AskLeave() != c.asks {
				t.Errorf("asks: %v", !c.asks)
			}
			if c.name == "only told" {
				if v, err := p.EvalV8(t.Context(), "got"); err != nil || v != "BeforeUnloadEventtruefalse[]" {
					t.Errorf("got %q, %v", v, err)
				}
			}
		})
	}
}

// What a page sends as it is left arrives, also when it is closed at once.
func TestSentOnLeaving(t *testing.T) {
	got := make(chan string, 9)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			time.Sleep(100 * time.Millisecond) // the page is gone by now
			select {
			case <-r.Context().Done():
			default:
				got <- r.URL.Path
			}
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<body><script>addEventListener("pagehide", () => {
			navigator.sendBeacon("/beacon", "x");
			fetch("/kept", { method: "POST", keepalive: true, body: "x" });
		})</script>`))
	}))
	defer srv.Close()
	p, err := Load(t.Context(), srv.URL, fetch.New())
	if err != nil {
		t.Fatal(err)
	}
	p.Leave(false)
	_ = p.Close()
	all := ""
	for range 2 {
		select {
		case s := <-got:
			all += s
		case <-time.After(5 * time.Second):
			t.Fatalf("only %q came", all)
		}
	}
	if !strings.Contains(all, "/beacon") || !strings.Contains(all, "/kept") {
		t.Errorf("got %s", all)
	}
}
