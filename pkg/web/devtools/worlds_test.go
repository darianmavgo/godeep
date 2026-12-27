package devtools

import (
	"encoding/json"
	"fmt"
	"image"
	"regexp"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/content"
)

func TestIsolatedWorld(t *testing.T) {
	at := site(t, map[string]string{"/": `<title>One</title><p id=p>x</p><script>var mine = 1; addEventListener("click", () => {})</script>`, "/two": "<title>Two</title>"})
	b := newTab(t, at+"/")
	c := newTalker(t, b)
	c.must("Runtime.enable", "{}")
	c.must("Runtime.addBinding", `{"name":"tell","executionContextName":"apart"}`)
	src, _ := json.Marshal(`window.secret = 5; const own = 1; Window.prototype.addEventListener = 7; Document.prototype.x = 8;
globalThis.PerformanceObserver = class extends globalThis.PerformanceObserver { constructor(f) { super(f); this.ours = true } };
window.node = () => document.getElementById("p") // the last line
setTimeout(() => tell(document.title + secret + typeof mine + (window === self) + (self === globalThis) + new PerformanceObserver(() => {}).ours), 0)`)
	c.ask("Page.addScriptToEvaluateOnNewDocument", `{"source":`+string(src)+`,"worldName":"apart","runImmediately":true}`)
	world := func() (id int) {
		t.Helper()
		for _, e := range c.said() {
			var m struct {
				Method string
				Params struct {
					Context struct {
						ID   int
						Name string
						Aux  struct{ IsDefault bool } `json:"auxData"`
					}
				}
			}
			if json.Unmarshal([]byte(e), &m) == nil && m.Method == "Runtime.executionContextCreated" && m.Params.Context.Name == "apart" && !m.Params.Context.Aux.IsDefault {
				id = m.Params.Context.ID
			}
		}
		return id
	}
	id := world()
	if id == 0 {
		t.Fatalf("no world: %s", c.said())
	}
	heard := func(want string) {
		t.Helper()
		for range 100 {
			if c.b.tick(); strings.Contains(strings.Join(c.said(), "\n"), want) {
				return
			}
		}
		t.Errorf("no %s in %s", want, c.said())
	}
	heard(fmt.Sprintf(`"executionContextId":%d,"name":"tell","payload":"One5undefinedtruetruetrue"`, id))
	c.evals(`typeof secret + typeof own + typeof tell + typeof node + typeof addEventListener + typeof document.x + new PerformanceObserver(() => {}).ours`, "undefinedundefinedundefinedundefinedfunctionundefinedundefined")
	eval := func(js string) string {
		b, _ := json.Marshal(js)
		return c.ask("Runtime.evaluate", fmt.Sprintf(`{"contextId":%d,"expression":%s}`, id, b))
	}
	for js, want := range map[string]string{
		`secret + typeof mine`: `"value":"5undefined"`,
		`window.node()`:        `"subtype":"node"`,
		`let a = 2; a`:         `"type":"undefined"`,
		`nothing`:              `nothing is not defined`,
		`1 +`:                  `SyntaxError`,
		`"mine" in window || Object.keys(window).includes("mine") || !("name" in window) || !p.id`:     `"value":false`,
		`Element.prototype.matches.call(p, "#p") && (window.has = p.matches, window.has.call(p, "p"))`: `"value":true`,
		`document instanceof Document && window instanceof Window`:                                     `"value":true`,
		`getComputedStyle(document.body).display`:                                                      `"value":"block"`,
	} {
		if got := eval(js); !strings.Contains(got, want) {
			t.Errorf("%s: %s", js, got)
		}
	}
	if got := c.ask("Runtime.callFunctionOn", fmt.Sprintf(`{"executionContextId":%d,"functionDeclaration":"function(a) { return this.secret + a }","arguments":[{"value":2}]}`, id)); !strings.Contains(got, `"value":7`) {
		t.Error(got)
	}
	if got := c.ask("Runtime.evaluate", `{"contextId":99,"expression":"1"}`); got != "error: Cannot find context with specified id" {
		t.Error(got)
	}
	b.Navigate(at + "/two")
	b.tick()
	if now := world(); now == id {
		t.Error("the next page has no such world")
	} else {
		id = now
	}
	if got := eval("secret"); !strings.Contains(got, `"value":5`) {
		t.Error(got)
	}
	c.must("Page.removeScriptToEvaluateOnNewDocument", `{"identifier":"1"}`)
	if got := c.ask("Page.createIsolatedWorld", fmt.Sprintf(`{"frameId":%q,"worldName":"another"}`, c.s.FrameID())); !strings.Contains(got, "executionContextId") {
		t.Error(got)
	}
	if got := c.ask("Page.createIsolatedWorld", `{"frameId":"x"}`); got != "error: No frame for given id found" {
		t.Error(got)
	}
	b.Navigate(at + "/")
	b.tick()
	c.evals("typeof secret", "undefined")
	if got := c.ask("Page.removeScriptToEvaluateOnNewDocument", `{"identifier":"1"}`); got != "error: Script not found" {
		t.Error(got)
	}
}

// The frontend asks once, and that may be before there is a page.
func TestIsolateID(t *testing.T) {
	b := newTab(t, "")
	var got []string
	s := NewSession(b, func(m []byte) { got = append(got, string(m)) })
	defer s.Close()
	for _, fn := range b.queue {
		fn(nil)
	}
	b.queue = nil
	s.Receive([]byte(`{"id":1,"method":"Runtime.getIsolateId"}`))
	s.Receive([]byte(`{"id":2,"method":"Runtime.getHeapUsage"}`))
	for _, fn := range b.queue {
		fn(nil)
	}
	if len(got) != 2 || strings.Contains(got[0]+got[1], "error") {
		t.Errorf("%s", got)
	}
}

// The Performance panel shows how the page has loaded, which a script of the frontend
// finds out in a world of its own.
func TestLiveMetrics(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<!doctype html><h1 id=one class=box>Hello world of paint</h1><p>text</p>`})+"/")
	f, err := Open(t.Context(), content.Options{ViewportWidth: 1200, ViewportHeight: 700, Fetcher: b.fetcher}, b, Window{}, "timeline")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b.shown = f.Session.Shows
	img, text := image.NewNRGBA(image.Rect(0, 0, 800, 600)), ""
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		b.tick()
		b.page.RenderViewport(img, 1, nil)
		f.Page.Tick()
		if text, _, err = f.Page.Runtime.EvalText(deepText, "test"); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(text, "LCP element\nh1") && regexp.MustCompile(`Your local\nLCP\nvalue of\n[\d.]+\p{Zs}m?s`).MatchString(text) && regexp.MustCompile(`\(CLS\)\n0\n`).MatchString(text) {
			shot(t, f.Page, "live-metrics")
			return
		}
	}
	t.Errorf("no LCP, its element and CLS in\n%s", text)
}
