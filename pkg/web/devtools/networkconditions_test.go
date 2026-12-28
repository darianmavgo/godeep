package devtools

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/cookies"
)

// conditionsTab is a tab with a session that keeps its events and answers.
type conditionsTab struct {
	*tab
	t      *testing.T
	s      *Session
	id     int
	events []map[string]any
}

func newConditionsTab(t *testing.T, address string) *conditionsTab {
	b := &conditionsTab{t: t, tab: newTab(t, "")}
	b.fetcher.SetCookieJar(cookies.NewCookieJar())
	b.Navigate(address)
	b.s = NewSession(b.tab, func(m []byte) {
		var e map[string]any
		if err := json.Unmarshal(m, &e); err != nil {
			panic(err)
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		b.events = append(b.events, e)
	})
	t.Cleanup(b.s.Close)
	b.do("Network.enable", "{}")
	return b
}

// do sends a command and returns its answer.
func (b *conditionsTab) do(method, params string) string {
	b.t.Helper()
	b.id++
	b.s.Receive(fmt.Appendf(nil, `{"id":%d,"method":%q,"params":%s}`, b.id, method, params))
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		b.tick()
		b.mu.Lock()
		for _, e := range b.events {
			if e["id"] == float64(b.id) {
				b.mu.Unlock()
				if why, ok := e["error"].(map[string]any); ok {
					return fmt.Sprint(why["code"], " ", why["message"])
				}
				out, _ := json.Marshal(e["result"])
				return string(out)
			}
		}
		b.mu.Unlock()
	}
	b.t.Fatal(method, "isn't answered")
	return ""
}

// run is the text that a script's promise brings.
func (b *conditionsTab) run(script string) string {
	b.t.Helper()
	if err := b.page.Eval("window.OUT=undefined;(async()=>eval("+strconv.Quote(script)+"))().then(v=>{OUT=String(v)},e=>{OUT=\"threw \"+e})", "test"); err != nil {
		b.t.Fatal(err)
	}
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		b.tick()
		if v, _ := b.page.EvalConsole("OUT===undefined?'still':'='+OUT"); strings.Contains(v, "=") {
			_, v, _ = strings.Cut(strings.Trim(v, "\"'"), "=")
			return v
		}
	}
	b.t.Fatal("no answer to", script)
	return ""
}

// told is what the events with that name had in their parameters since the last call of
// clear, by the last part of the request's address.
func (b *conditionsTab) told(method string) map[string]map[string]any {
	b.mu.Lock()
	defer b.mu.Unlock()
	names, out := map[any]string{}, map[string]map[string]any{}
	for _, e := range b.events {
		p, _ := e["params"].(map[string]any)
		if r, ok := p["request"].(map[string]any); ok {
			address, _ := r["url"].(string)
			names[p["requestId"]] = address[strings.LastIndex(address, "/"):]
		}
	}
	for _, e := range b.events {
		if e["method"] == method {
			p := e["params"].(map[string]any)
			out[names[p["requestId"]]] = p
		}
	}
	return out
}

func (b *conditionsTab) clear() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.events = nil
}

func conditionsSite(t *testing.T) string {
	s := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/", "/frame":
			rw.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(rw, `<!doctype html><title>x</title><body><script></script>`)
		case "/cached":
			rw.Header().Set("Cache-Control", "max-age=100")
			io.WriteString(rw, "kept")
		case "/headers":
			rw.Header().Set("Cache-Control", "max-age=100")
			fmt.Fprint(rw, r.Header.Get("Cache-Control"), "|", r.Header.Get("Pragma"))
		default:
			rw.Header().Set("Content-Type", "text/plain")
			fmt.Fprintf(rw, "server %s %s %s", r.Method, r.URL.Path, body)
		}
	}))
	t.Cleanup(s.Close)
	return s.URL
}

const getter = `const l=[];const g=(u,o)=>fetch(u,o).then(r=>r.text()).then(t=>l.push(u+t.length),e=>l.push(u+e));`

// TestBlockedURLs has what the same commands and page brought in Chromium 162.
func TestBlockedURLs(t *testing.T) {
	b := newConditionsTab(t, conditionsSite(t)+"/")
	b.do("Network.setBlockedURLs", `{"urlPatterns":[{"urlPattern":"*://*:*/ok.css","block":false},{"urlPattern":"*://*:*/*.css","block":true}],"urls":["*/old*er"]}`)
	got := b.run(`(async()=>{` + getter + `await g('/b.css');await g('/ok.css');await g('/other');await g('/older');
		await new Promise(r=>{const f=new Image;f.onerror=()=>r(l.push('image'));f.onload=r;f.src='/i.css'});return l.join()})()`)
	if want := "/b.cssTypeError: Failed to fetch,/ok.css19,/other18,/olderTypeError: Failed to fetch,image"; got != want {
		t.Errorf("the page saw %s, want %s", got, want)
	}
	failed := b.told("Network.loadingFailed")
	for _, name := range []string{"/b.css", "/i.css", "/older"} {
		if p := failed[name]; p == nil || p["blockedReason"] != "inspector" || p["errorText"] != "" || p["canceled"] != false {
			t.Errorf("%s: %v", name, p)
		}
	}
	if len(failed) != 3 {
		t.Error("failed:", failed)
	}
	for bad, want := range map[string]string{
		`Network.setBlockedURLs {"urlPatterns":[{"urlPattern":"(a)","block":true}]}`:                                                                          `-32602 Pattern "(a)" failed to parse as a URLPattern.`,
		`Network.setBlockedURLs {"urlPatterns":[{"urlPattern":"ht tp://","block":true}]}`:                                                                     `-32602 Pattern "ht tp://" failed to parse as a URLPattern.`,
		`Network.setBlockedURLs {"urlPatterns":[{"urlPattern":"*.css","block":true}]}`:                                                                        `-32602 Pattern "*.css" failed to parse as a URLPattern.`,
		`Network.emulateNetworkConditionsByRule {"matchedNetworkConditions":[{"urlPattern":"/x","latency":0,"downloadThroughput":-1,"uploadThroughput":-1}]}`: `-32602 Pattern "/x" failed to parse as a URLPattern.`,
		`Network.overrideNetworkState {"offline":false,"latency":0,"downloadThroughput":-1,"uploadThroughput":-1,"connectionType":"x"}`:                       `-32000 Unknown connection type`,
	} {
		method, params, _ := strings.Cut(bad, " ")
		if got := b.do(method, params); got != want {
			t.Errorf("%s: %s, want %s", method, got, want)
		}
	}
	b.do("Network.disable", "{}")
	if got := b.run(`fetch('/b.css').then(r=>r.text())`); got != "server GET /b.css " {
		t.Error("still blocked after disable:", got)
	}
}

// TestSlowed has the conditions that Chromium 162 was measured with.
func TestSlowed(t *testing.T) {
	b := newConditionsTab(t, conditionsSite(t)+"/")
	var ids struct{ RuleIDs []string }
	out := b.do("Network.emulateNetworkConditionsByRule", `{"matchedNetworkConditions":[{"urlPattern":"*://*:*/off","latency":0,"downloadThroughput":-1,"uploadThroughput":-1,"offline":true},{"urlPattern":"","latency":200,"downloadThroughput":30000,"uploadThroughput":10000}]}`)
	if err := json.Unmarshal([]byte(out), &ids); err != nil || len(ids.RuleIDs) != 2 || len(ids.RuleIDs[0]) != 32 {
		t.Fatal(out)
	}
	got := b.run(`(async()=>{` + getter + `await g('/off');await g('/plain');await g('/cached');await g('/cached');await g('/post',{method:'POST',body:'y'.repeat(6000)});return l.join()})()`)
	if want := "/offTypeError: Failed to fetch,/plain18,/cached4,/cached4,/post6018"; got != want {
		t.Errorf("the page saw %s, want %s", got, want)
	}
	if p := b.told("Network.loadingFailed")["/off"]; p == nil || p["errorText"] != "net::ERR_INTERNET_DISCONNECTED" || p["canceled"] != false {
		t.Error("offline:", p)
	}
	extra := b.told("Network.requestWillBeSentExtraInfo")
	if extra["/off"] != nil {
		t.Error("something was sent offline:", extra["/off"])
	}
	if extra["/plain"]["appliedNetworkConditionsId"] != ids.RuleIDs[1] {
		t.Error("the rule isn't told:", extra["/plain"])
	}
	// Sooner than it may be is wrong. Later is it only if it is each time: something else
	// may keep the computer busy.
	slow := ""
	for range 8 {
		if slow = b.checkSpeed(); slow == "" {
			break
		}
		t.Log(slow)
		b.clear()
		b.run(`(async()=>{` + getter + `await g('/plain');await g('/post',{method:'POST',body:'y'.repeat(6000)})})()`)
	}
	if slow != "" {
		t.Error("too slow each time:", slow)
	}
	b.clear()
	b.do("Network.emulateNetworkConditionsByRule", `{"matchedNetworkConditions":[]}`)
	b.run(`fetch('/plain').then(r=>r.text())`)
	timing := b.told("Network.responseReceived")["/plain"]["response"].(map[string]any)["timing"].(map[string]any)
	if start := timing["receiveHeadersStart"].(float64); start >= 200 {
		t.Error("still slow at the end:", start)
	}
}

// checkSpeed compares the times of /plain and /post with those in Chromium.
func (b *conditionsTab) checkSpeed() (slow string) {
	b.t.Helper()
	answers, ends := b.told("Network.responseReceived"), b.told("Network.loadingFinished")
	timing := func(name string) (sent, head, end, whole float64) {
		a := answers[name]["response"].(map[string]any)["timing"].(map[string]any)
		return a["sendEnd"].(float64), a["receiveHeadersStart"].(float64), a["receiveHeadersEnd"].(float64), (ends[name]["timestamp"].(float64) - a["requestTime"].(float64)) * 1000
	}
	// In Chromium: 1.4, 201.4, 247; the end 248. A tick of 1500 bytes is 50 ms there.
	sent, head, end, whole := timing("/plain")
	if head-sent < 199.9 || end < head {
		b.t.Error("plain: too soon:", sent, head, end, whole)
	}
	if head-sent > 202 || end > 290 || whole-end > 30 {
		slow = fmt.Sprintln("plain:", sent, head, end, whole)
	}
	// 6000 bytes up at 150 ms for 1500; then the latency; 6019 down at 50 ms for 1500.
	// In Chromium: 695, 895, 955; the end 1148.
	sent, head, end, whole = timing("/post")
	if sent < 560 || head-sent < 199.9 || whole-head < 180 {
		b.t.Error("post: too soon:", sent, head, end, whole)
	}
	if sent > 860 || end-head > 120 || whole-end > 350 {
		slow += fmt.Sprintln("post:", sent, head, end, whole)
	}
	return slow
}

// TestNetworkState has what pages saw in Chromium 162 of the same commands. The round
// trip and speed are blurred by a tenth there, otherwise in each run.
func TestNetworkState(t *testing.T) {
	b := newConditionsTab(t, conditionsSite(t)+"/")
	b.run(`window.L=[];window.S=()=>{const c=navigator.connection;return [navigator.onLine,c.type,c.effectiveType,c.rtt,c.downlink].join()};
		const f=document.createElement("iframe");document.body.append(f);f.contentWindow.ononline=f.contentWindow.onoffline=e=>L.push("frame "+e.type);
		ononline=onoffline=e=>L.push(e.type+" "+navigator.onLine+e.bubbles+e.isTrusted);navigator.connection.onchange=()=>L.push("change");
		new Promise(r=>{const w=new Worker(URL.createObjectURL(new Blob(['ononline=onoffline=e=>postMessage(e.type);navigator.connection.onchange=()=>postMessage("change "+navigator.onLine);postMessage("up")'])));
		w.onmessage=e=>e.data==="up"?r():L.push("worker "+e.data)})`)
	before := b.run(`S()`)
	near := func(a, b, bucket float64) bool { return math.Abs(a-b) <= b*0.1+bucket*0.501 }
	for _, step := range []struct {
		do, params, events, start string
		rtt, down                 float64
	}{
		{"overrideNetworkState", `{"offline":true,"latency":0,"downloadThroughput":0,"uploadThroughput":0}`, "change|frame offline|offline falsefalsetrue|worker change false", "false,,4g,", 0, 0},
		{"overrideNetworkState", `{"offline":false,"latency":562.5,"downloadThroughput":180000,"uploadThroughput":84375,"connectionType":"cellular4g"}`, "change|frame online|online truefalsetrue|worker change true", "true,,3g,", 562, 1.373},
		{"overrideNetworkState", `{"offline":false,"latency":2000,"downloadThroughput":50000,"uploadThroughput":50000}`, "change|worker change true", "true,,2g,", 2000, 0.381},
		{"emulateNetworkConditions", `{"offline":false,"latency":150,"downloadThroughput":3000000,"uploadThroughput":50000}`, "change|worker change true", "true,,4g,", 150, 10},
	} {
		if got := b.do("Network."+step.do, step.params); got != "{}" {
			t.Error(step.do, got)
		}
		events := ""
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && strings.Count(events, "|") < strings.Count(step.events, "|"); {
			events = b.run(`new Promise(r=>setTimeout(()=>r(L.toSorted().join("|")),20))`)
		}
		b.run(`L=[];0`)
		if events != step.events {
			t.Errorf("%s: %s, want %s", step.params, events, step.events)
		}
		state := b.run(`S()`)
		var rtt, down float64
		if n, _ := fmt.Sscanf(strings.ReplaceAll(strings.TrimPrefix(state, step.start), ",", " "), "%g %g", &rtt, &down); n != 2 || !strings.HasPrefix(state, step.start) || !near(rtt, step.rtt, 50) || !near(down, step.down, 0.05) {
			t.Errorf("%s: %s, want %s%v,%v", step.params, state, step.start, step.rtt, step.down)
		}
	}
	b.do("Network.disable", "{}")
	if got := b.run(`S()`); got != before {
		t.Errorf("%s at the end, %s before", got, before)
	}
}

func TestCacheDisabled(t *testing.T) {
	b := newConditionsTab(t, conditionsSite(t)+"/")
	ask := `fetch('/headers').then(r=>r.text())`
	if first, again := b.run(ask), b.run(ask); first != "|" || again != "|" {
		t.Fatal(first, again)
	}
	b.do("Network.setCacheDisabled", `{"cacheDisabled":true}`)
	if got := b.run(ask); got != "no-cache|no-cache" {
		t.Error("with the cache off the server got", got)
	}
	b.do("Network.setCacheDisabled", `{"cacheDisabled":false}`)
	b.clear()
	if b.run(ask); b.told("Network.responseReceived")["/headers"]["response"].(map[string]any)["fromDiskCache"] != true {
		t.Error("nothing kept is used after it")
	}
}
