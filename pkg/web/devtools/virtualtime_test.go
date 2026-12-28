package devtools

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestVirtualTime compares what a page sees of the time that Emulation.setVirtualTimePolicy
// gives it with testdata/virtualtime.txt, which DEVTOOLS_CHROMIUM=the path of a Chromium
// records again.
func TestVirtualTime(t *testing.T) {
	address := site(t, map[string]string{
		"/":      `<!doctype html><title>One</title><p>One<script>const say = (s) => console.log(s + " " + (Date.now() - 1e12)); addEventListener("message", (e) => say(e.data))</script>`,
		"/two":   `<!doctype html><title>Two</title><p>Two<script>const say = (s) => console.log(s); say("parsed"); setTimeout(() => say("250"), 250); onload = () => say("load"); globalThis.tell = say</script><img src="/none.png"><iframe src="/in"></iframe>`,
		"/in":    `<!doctype html><p>In<script>setTimeout(() => parent.tell("frame 100"), 100)</script>`,
		"/work":  `<!doctype html><p>Work<script>const say = (s) => console.log(s); const w = new Worker("/w.js"); w.onmessage = (e) => say(e.data)</script>`,
		"/w.js":  `setTimeout(() => postMessage("worker"), 300)`,
		"/in2":   `<!doctype html><script>document.title = "script"</script>`,
		"/in3":   `<!doctype html><title>three</title><p>x`,
		"/slow1": "slow",
	}) + "/"
	policy := func(s string) [2]string { return [2]string{"Emulation.setVirtualTimePolicy", "{" + s + "}"} }
	run := func(s string) [2]string {
		b, _ := json.Marshal(s)
		return [2]string{"Runtime.evaluate", `{"returnByValue":true,"expression":` + string(b) + `}`}
	}
	const grant = `"policy":"pauseIfNetworkFetchesPending","budget":`
	steps := [][2]string{
		{"Runtime.enable", ""},
		policy(``),
		policy(`"policy":"advance","budget":-1`),
		policy(`"policy":"pause","budget":10`),
		policy(`"policy":"pause","maxVirtualTimeTaskStarvationCount":10`),
		policy(`"policy":"pause","initialVirtualTime":1000000000`),
		run(`say("now"); const p0 = performance.now(); setTimeout(() => say("0"), 0); setTimeout(() => say("5"), 5); postMessage("message", "*"); Promise.resolve().then(() => say("promise")); queueMicrotask(() => say("micro"))`),
		run(`String([Date.now() - 1e12, new Date() - 1e12, performance.now() - p0, new Date(0).getTime(), Temporal.Now.instant().epochMilliseconds - 1e12, new Intl.DateTimeFormat("en", {timeZone: "UTC", dateStyle: "short"}).format()])`),
		policy(`"policy":"nonsense","initialVirtualTime":2000000000`),
		run(`requestAnimationFrame(() => globalThis.frames1 = 1); 0`),
		policy(`"policy":"pause"`),
		run(`frames1`),
		run(`say("same")`),
		policy(grant + `1`),
		run(`say("after 1"); String(Math.round(performance.now() - p0))`),
		policy(grant + `10`),
		run(`say("after 10"); setTimeout(() => say("1000"), 1000); setTimeout(() => say("1001"), 1001); setTimeout(() => say("1000 too"), 1000)`),
		policy(grant + `1001`),
		run(`say("after 1001")`),
		policy(grant + `1`),
		run(`const run = []; for (const [n, v] of [[4, "a"], [2, "b"], [1, "c"]]) setTimeout(() => say(v), n * 60000)`),
		policy(grant + `240000`),
		run(`say("4 minutes"); let n = 0; const i = setInterval(() => { say("each " + ++n); if (n === 5) clearInterval(i); }, 100)`),
		policy(grant + `350`),
		policy(grant + `350`),
		run(`(async () => { say("ask"); const r = await fetch("/slow1"); say(await r.text()); setTimeout(() => say("later"), 20) })(); setTimeout(() => say("while"), 50)`),
		policy(grant + `200`),
		run(`(async () => { say("ask"); const r = await fetch("/slow1"); say("came"); })(); setTimeout(() => say("while"), 50)`),
		policy(`"policy":"advance","budget":200`),
		policy(grant + `0`),
		run(`say("no budget"); setTimeout(() => say("a day"), 864e5)`),
		policy(grant + `0`),
		run(`say("busy"); { const c = new MessageChannel(); let n = 0; c.port1.onmessage = () => { n++; c.port2.postMessage(0) }; c.port2.postMessage(0); setTimeout(() => { say("in time " + (n > 0)); c.port1.close() }, 1000) }`),
		policy(grant + `1500,"maxVirtualTimeTaskStarvationCount":100`),
		policy(`"policy":"pause"`),
		{"Page.navigate", `{"url":"` + address + `two"}`},
		policy(grant + `5000`),
		run(`say(document.title)`),
		{"Page.navigate", `{"url":"` + address + `work"}`},
		policy(grant + `5000`),
		run(`say("end")`),
		policy(grant + `5000`),
		run(`for (const s of ["/in2", "/in3"]) document.body.append(Object.assign(document.createElement("iframe"), {src: s})); 0`),
		policy(`"policy":"pause"`),
		run(`globalThis.shown = () => [...document.querySelectorAll("iframe")].map((f) => f.contentDocument.URL.slice(-4) + " " + f.contentDocument.title + " " + f.contentDocument.readyState).join(); shown()`),
		policy(`"policy":"advance","budget":100`),
		run(`shown()`),
		run(`let failed = 0; { const i = new Image(); i.onerror = () => { failed++; i.src = "/none" + failed; }; i.src = "/none"; }`),
		policy(grant + `500`),
		run(`failed > 10`),
	}
	file := filepath.Join("testdata", "virtualtime.txt")
	if exe := os.Getenv("DEVTOOLS_CHROMIUM"); exe != "" {
		if err := os.WriteFile(file, []byte(strings.Join(inVirtualTime(newChromium(t, exe, address), steps, address), "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(b), "\r", "")), "\n")
	o := newOwn(t, address)
	o.b.shown = o.s.Shows
	got := inVirtualTime(o, steps, address)
	for i := range max(len(want), len(got)) {
		g, w := "", ""
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g != w {
			t.Errorf("line %d:\n  got  %s\n  want %s", i+1, g, w)
		}
	}
}

// inVirtualTime does the steps and says what came of them.
func inVirtualTime(c asker, steps [][2]string, address string) (l []string) {
	base, begun := 0.0, 0
	hear := func(messages []string) {
		for _, m := range messages {
			var e struct {
				ID     int
				Method string
				Error  struct{ Message string }
				Params struct {
					Args []struct{ Value any }
				}
				Result struct {
					Base   float64 `json:"virtualTimeTicksBase"`
					Result struct{ Value any }
				}
			}
			_ = json.Unmarshal([]byte(m), &e)
			switch {
			case e.Method == "Runtime.consoleAPICalled":
				l = append(l, fmt.Sprint("  says ", e.Params.Args[0].Value))
			case e.Method == "Emulation.virtualTimeBudgetExpired":
				l = append(l, "  "+e.Method)
			case e.Method != "":
			case e.Error.Message != "":
				l = append(l, "  error "+e.Error.Message)
			case e.Result.Base != 0:
				if base == 0 {
					base = e.Result.Base
				}
				l = slices.Insert(l, begun, fmt.Sprintf("  base %+g", e.Result.Base-base)) // the page may have been faster
			case e.Result.Result.Value != nil:
				l = append(l, fmt.Sprint("  is ", e.Result.Result.Value))
			}
		}
	}
	hear(c.do("Runtime.evaluate", `{"expression":"0"}`))
	l = nil
	for _, s := range steps {
		l = append(l, s[0]+" "+strings.ReplaceAll(s[1], address, "/"))
		begun = len(l)
		hear(c.do(s[0], s[1]))
		if s[0] == "Emulation.setVirtualTimePolicy" || s[0] == "Page.navigate" {
			wait := 400 * time.Millisecond
			if strings.Contains(s[1], "5000") || strings.HasSuffix(s[1], ":200}") {
				wait = 2 * time.Second
			}
			switch c := c.(type) {
			case *own:
				for end := time.Now().Add(wait); time.Now().Before(end); time.Sleep(time.Millisecond) { // frames don't load while time stands still
					c.b.tick()
				}
				hear(c.take())
			case *chromium:
				time.Sleep(wait)
				for more := true; more; {
					select {
					case m := <-c.in:
						hear([]string{m})
					default:
						more = false
					}
				}
			}
		}
	}
	return l
}
