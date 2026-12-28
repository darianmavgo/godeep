package gomiumgio

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

//go:embed toolspeed.js
var toolspeedJS string

// The page works as sites do: scripts, the tree with its layout, requests and the console.
const toolspeedPage = `globalThis.bench = async () => {
  const o = {}, time = async (name, fn) => { const l = []; for (let i = 0; i < 5; i++) { const t = performance.now(); await fn(); l.push(performance.now() - t); await new Promise(r => setTimeout(r, 30)); } l.sort((a, b) => a - b); o[name] = l[2]; };
  await time("script", () => { let x = 0; for (let i = 0; i < 2e6; i++) x = (x * 31 + i) | 0; globalThis.x = x; });
  await time("tree", () => { const d = document.createElement("div"); document.body.append(d); for (let i = 0; i < 300; i++) { const p = document.createElement("p"); p.textContent = "row " + i; p.className = "r" + i % 7; d.append(p); if (i % 30 === 0) d.offsetHeight; } d.offsetHeight; d.remove(); });
  await time("requests", async () => { for (let i = 0; i < 40; i++) await (await fetch("/small?" + Math.random())).text(); });
  await time("console", () => { for (let i = 0; i < 200; i++) console.log("line", i, {a: i}); });
  return o;
};`

func toolspeedSite(t *testing.T) string {
	rows := toolspeedRows()
	mux := http.NewServeMux()
	html := func(path, body string) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, "<!doctype html><title>Page</title><script>"+toolspeedPage+"</script>"+body)
		})
	}
	var list strings.Builder
	for i := range rows {
		fmt.Fprintf(&list, "<div class=\"row r%d\" data-n=\"%d\"><b>row</b> %d</div>\n", i%7, i, i)
	}
	if dir := os.Getenv("TOOLSPEED_DIR"); dir != "" { // a folder with the page to measure instead, index.html
		b, err := os.ReadFile(filepath.Join(dir, "index.html"))
		if err != nil {
			t.Fatal(err)
		}
		html("/page", string(b))
		mux.Handle("/", http.FileServer(http.Dir(dir)))
	} else {
		html("/page", list.String())
	}
	html("/many", `<p>many<script>(async () => { for (let i = 0; i < 500; i += 10) await Promise.all(Array.from({length: 10}, (_, k) => fetch("/small?" + (i + k)).then(r => r.text()))); document.title = "all"; })()</script>`)
	mux.HandleFunc("/small", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, "small")
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s.URL
}

// toolspeedRows is how many lines the measured page has: TOOLSPEED_ROWS, or 480.
func toolspeedRows() int {
	n, _ := strconv.Atoi(cmp.Or(os.Getenv("TOOLSPEED_ROWS"), "480"))
	return n
}

// toolsBrowser is a browser whose developer tools are measured.
type toolsBrowser interface {
	open()                    // the tools, as F12 does, until Elements can be used
	close()                   // the tools
	inPage(js string) string  // the JSON of what js gives in the page, once that has settled
	inTools(js string) string // the same in the tools' page
	navigate(address string)  // and waits until its title is "all"
	memory() float64          // MB
}

func measureTools(t *testing.T, name, site string, b toolsBrowser) map[string]float64 {
	out := map[string]float64{}
	note := func(what, js string) {
		var v any
		if err := json.Unmarshal([]byte(js), &v); err != nil {
			t.Errorf("%s: %s: %s", name, what, js)
			return
		}
		var walk func(at string, v any)
		walk = func(at string, v any) {
			switch v := v.(type) {
			case float64:
				out[at] = v
			case map[string]any:
				for k, v := range v {
					walk(at+"."+k, v)
				}
			}
		}
		walk(what, v)
	}
	b.inPage("bench()") // warm
	note("page.closed", b.inPage("bench()"))
	before := b.memory()
	start := time.Now()
	b.open()
	out["open"] = float64(time.Since(start).Microseconds()) / 1000 // the first lines are there
	b.inTools(fmt.Sprintf("speed.whole(%d)", toolspeedRows()))
	out["open.whole"] = float64(time.Since(start).Microseconds()) / 1000
	t.Log(name, "tools:", b.inTools("speed.size()"))
	out["memory.elements"] = b.memory() - before
	b.close()
	start = time.Now()
	b.open()
	out["again.open"] = float64(time.Since(start).Microseconds()) / 1000
	b.inTools(fmt.Sprintf("speed.whole(%d)", toolspeedRows()))
	out["again.open.whole"] = float64(time.Since(start).Microseconds()) / 1000
	note("idle", b.inTools("speed.frames()"))
	note("page.elements", b.inPage("bench()"))
	note("elements.scroll", b.inTools(fmt.Sprintf(`speed.scroll("elements", %d)`, toolspeedRows()*9/10)))
	if js := os.Getenv("TOOLSPEED_ASK"); js != "" {
		t.Log(b.inTools(js))
		return out
	}
	note("first", b.inTools("speed.first()"))
	note("again", b.inTools("speed.again()"))
	note("console.type", b.inTools(`speed.type("document.title.length + 12")`))
	note("page.all", b.inPage("bench()"))
	b.navigate(site + "/many")
	note("network.scroll", b.inTools(`speed.scroll("network", 480)`))
	out["memory.all"] = b.memory() - before
	return out
}

type gomiumTools struct {
	t    *testing.T
	r    *settingsRig
	each func() // after each frame; may be nil
}

func (g *gomiumTools) frame() {
	g.r.frame(max(0, time.Since(g.r.now)), g.r.win.Frame)
	if g.each != nil {
		g.each()
	}
	time.Sleep(100 * time.Microsecond)
}

func (g *gomiumTools) until(what string, ok func() bool) {
	for end := time.Now().Add(300 * time.Second); !ok(); g.frame() {
		if time.Now().After(end) {
			b := make([]byte, 1<<20)
			g.t.Fatalf("Gomium: too long: %s\n%s", what, b[:runtime.Stack(b, true)])
		}
	}
}

func (g *gomiumTools) in(of func() *Tab, js string) string {
	eval := func(js string) string {
		g.until("the page", func() bool { return of().web.page != nil }) // it may be away with its scripts
		got, err := of().web.page.EvalConsole(js)
		if err != nil {
			g.t.Fatal(js, err)
		}
		return got
	}
	eval(`globalThis.__got = ""; Promise.resolve(` + js + `).then(v => { __got = "=" + JSON.stringify(v); }, e => { __got = "!" + e + e.stack; }); 0`)
	got := ""
	next := time.Now()
	g.until(js, func() bool { // asking is work for the page as well
		if time.Now().Before(next) {
			return false
		}
		next = time.Now().Add(15 * time.Millisecond)
		got = eval("__got")
		return got != `""` && got != ""
	})
	if s, err := unquoted(got); err == nil {
		got = s
	}
	if !strings.HasPrefix(got, "=") {
		g.t.Error("Gomium: ", js, ": ", got)
	}
	return got[1:]
}

func unquoted(s string) (out string, err error) { return out, json.Unmarshal([]byte(s), &out) }

func (g *gomiumTools) page() *Tab  { return g.r.win.tab() }
func (g *gomiumTools) tools() *Tab { return g.r.win.tab().tools.tab }

func (g *gomiumTools) inPage(js string) string  { return g.in(g.page, js) }
func (g *gomiumTools) inTools(js string) string { return g.in(g.tools, js) }

func (g *gomiumTools) open() {
	start := time.Now()
	g.page().toggleTools() // as F12
	g.until("opening", func() bool {
		tl := g.r.win.tab().tools
		return tl != nil && tl.front != nil && tl.tab.WebPage() != nil
	})
	g.t.Log("Gomium: their page is there after ", time.Since(start))
	g.until("their page", func() bool { return g.tools().web.page != nil })
	if _, err := g.tools().web.page.EvalConsole(toolspeedJS); err != nil {
		g.t.Fatal(err)
	}
	g.until("being seen", func() bool { return g.page().tools.shows })
	g.t.Log("Gomium: they show after ", time.Since(start))
	g.until("Elements", func() bool {
		if g.tools().web.page == nil {
			return false
		}
		got, err := g.tools().web.page.EvalConsole("speed.ready()")
		if err != nil {
			g.t.Fatal(err)
		}
		return got == "true"
	})
}

func (g *gomiumTools) close() {
	old := g.page().tools
	g.page().toggleTools()
	g.until("closing", old.quiet.Load)
}

func (g *gomiumTools) navigate(address string) {
	g.page().navigate(address, true)
	g.until("the requests", func() bool { return g.page().web.page != nil && g.page().web.page.Title == "all" })
}

func (g *gomiumTools) memory() float64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return float64(m.HeapAlloc) / (1 << 20)
}

type chromiumTools struct {
	t           *testing.T
	c           *websocket.Conn
	id          int
	page, tools string // sessions
	target      string
	toolsTarget string
	pid         int
}

func (c *chromiumTools) call(session, method string, params any) (result json.RawMessage) {
	c.id++
	m := map[string]any{"id": c.id, "method": method, "params": params}
	if session != "" {
		m["sessionId"] = session
	}
	b, _ := json.Marshal(m)
	if err := c.c.Write(context.Background(), websocket.MessageText, b); err != nil {
		c.t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	for {
		_, b, err := c.c.Read(ctx)
		if err != nil {
			c.t.Fatal(method, err)
		}
		var a struct {
			ID     int
			Result json.RawMessage
			Error  *struct{ Message string }
		}
		if json.Unmarshal(b, &a) != nil || a.ID != c.id {
			continue
		}
		if a.Error != nil {
			c.t.Fatal(method, a.Error.Message)
		}
		return a.Result
	}
}

func (c *chromiumTools) attach(target string) string {
	var a struct{ SessionID string }
	_ = json.Unmarshal(c.call("", "Target.attachToTarget", map[string]any{"targetId": target, "flatten": true}), &a)
	return a.SessionID
}

func (c *chromiumTools) in(session, js string) string {
	var a struct {
		Result struct{ Value string }
		Error  json.RawMessage `json:"exceptionDetails"`
	}
	_ = json.Unmarshal(c.call(session, "Runtime.evaluate", map[string]any{"expression": "Promise.resolve(" + js + ").then(v => JSON.stringify(v))", "awaitPromise": true, "returnByValue": true}), &a)
	if a.Error != nil {
		c.t.Error("Chromium: ", js, ": ", string(a.Error))
	}
	return a.Result.Value
}

func (c *chromiumTools) inPage(js string) string  { return c.in(c.page, js) }
func (c *chromiumTools) inTools(js string) string { return c.in(c.tools, js) }

func (c *chromiumTools) open() {
	var a struct{ TargetID string }
	_ = json.Unmarshal(c.call("", "Target.openDevTools", map[string]any{"targetId": c.target, "panelId": "elements"}), &a)
	c.tools, c.toolsTarget = c.attach(a.TargetID), a.TargetID
	for end := time.Now().Add(60 * time.Second); ; time.Sleep(time.Millisecond) {
		if c.in(c.tools, `(() => { if (!document.body || !globalThis.DevToolsAPI) return false; if (!globalThis.speed) { (0, eval)(`+quoted(toolspeedJS)+`); } return speed.ready(); })()`) == "true" {
			return
		}
		if time.Now().After(end) {
			c.t.Fatal("Chromium: the tools don't open")
		}
	}
}

func quoted(s string) string { b, _ := json.Marshal(s); return string(b) }

func (c *chromiumTools) close() {
	c.call("", "Target.closeTarget", map[string]any{"targetId": c.toolsTarget})
	time.Sleep(300 * time.Millisecond)
}

func (c *chromiumTools) navigate(address string) {
	c.call(c.page, "Page.navigate", map[string]any{"url": address})
	for end := time.Now().Add(60 * time.Second); c.inPage("document.title") != `"all"`; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			c.t.Fatal("Chromium: too long: the requests")
		}
	}
}

// memory is what all of the browser's processes have for themselves.
func (c *chromiumTools) memory() float64 {
	var a struct {
		Info []struct{ ID int } `json:"processInfo"`
	}
	_ = json.Unmarshal(c.call("", "SystemInfo.getProcessInfo", map[string]any{}), &a)
	sum := 0.0
	for _, p := range a.Info {
		b, err := exec.Command("powershell", "-NoProfile", "-Command", fmt.Sprintf("(Get-Process -Id %d).PrivateMemorySize64", p.ID)).Output()
		var n float64
		if _, scan := fmt.Sscan(string(b), &n); err == nil && scan == nil {
			sum += n / (1 << 20)
		}
	}
	return sum
}

func openChromiumTools(t *testing.T, path, address string, prepare ...func(profile string)) *chromiumTools {
	return openChromiumToolsWith(t, path, address, nil, prepare...)
}

// openChromiumToolsWith is openChromiumTools with more flags.
func openChromiumToolsWith(t *testing.T, path, address string, flags []string, prepare ...func(profile string)) *chromiumTools {
	dir := t.TempDir()
	for _, fn := range prepare {
		fn(dir)
	}
	cmd := exec.Command(path, append(append([]string{"--headless=new", "--mute-audio", "--no-first-run", "--window-size=1264,892", "--disable-gpu-vsync", "--disable-frame-rate-limit", "--remote-debugging-port=0", "--user-data-dir=" + dir}, flags...), address)...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	c := &chromiumTools{t: t, pid: cmd.Process.Pid}
	t.Cleanup(func() {
		if c.c != nil {
			_ = c.c.Write(context.Background(), websocket.MessageText, []byte(`{"id":1000000,"method":"Browser.close"}`))
		}
		time.AfterFunc(5*time.Second, func() { _ = cmd.Process.Kill() })
		_ = cmd.Wait()
		time.Sleep(500 * time.Millisecond) // for its folder
	})
	for end := time.Now().Add(30 * time.Second); c.c == nil; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("Chromium doesn't answer")
		}
		b, err := os.ReadFile(filepath.Join(dir, "DevToolsActivePort"))
		port, at, ok := strings.Cut(strings.TrimSpace(string(b)), "\n")
		if err != nil || !ok {
			continue
		}
		if c.c, _, err = websocket.Dial(t.Context(), "ws://127.0.0.1:"+strings.TrimSpace(port)+strings.TrimSpace(at), nil); err != nil {
			t.Fatal(err)
		}
		c.c.SetReadLimit(1 << 28)
	}
	for end := time.Now().Add(30 * time.Second); c.target == ""; time.Sleep(50 * time.Millisecond) {
		var a struct {
			TargetInfos []struct{ TargetID, Type, URL string }
		}
		_ = json.Unmarshal(c.call("", "Target.getTargets", map[string]any{}), &a)
		for _, one := range a.TargetInfos {
			if one.Type == "page" && one.URL == address {
				c.target = one.TargetID
			}
		}
		if time.Now().After(end) {
			t.Fatal("Chromium has no page")
		}
	}
	c.page = c.attach(c.target)
	for c.inPage("!!globalThis.bench && document.readyState === 'complete'") != "true" {
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(time.Second)
	return c
}

// TestToolSpeed measures how fast the developer tools are, in Gomium and, if
// TOOLSPEED is a path and not just 1, in that Chromium. TOOLSPEED_OUT takes the numbers.
func TestToolSpeed(t *testing.T) {
	path := os.Getenv("TOOLSPEED")
	if path == "" {
		t.Skip("TOOLSPEED isn't set")
	}
	site := toolspeedSite(t)
	of := map[string]map[string]float64{}
	if os.Getenv("TOOLSPEED_ONLY") != "chromium" {
		r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), site+"/page")
		of["gomium"] = measureTools(t, "gomium", site, &gomiumTools{t: t, r: r})
	}
	if path != "1" && os.Getenv("TOOLSPEED_ONLY") != "gomium" {
		of["chromium"] = measureTools(t, "chromium", site, openChromiumTools(t, path, site+"/page"))
	}
	b, _ := json.MarshalIndent(of, "", " ")
	if out := os.Getenv("TOOLSPEED_OUT"); out != "" {
		if err := os.WriteFile(out, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Log(string(b))
}
