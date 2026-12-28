package devtools

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestNetworkFiles: a page that is a file of this computer, with its files, is told to
// Network and held by Fetch. testdata/networkfiles.txt is what Chromium 162 told
// (DEVTOOLS_CHROMIUM records it).
func TestNetworkFiles(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"page.html": `<!doctype html><title>f</title><link rel=icon href="data:,"><link rel=stylesheet href=a.css><script src=a.js></script><img src=a.svg><img src=none.png><iframe src=in.html></iframe>`,
		"a.css":     "p{color:red}", "a.js": "var ran=1", "in.html": "<!doctype html><p>in", "outer.html": "<!doctype html><link rel=icon href='data:,'><p>out",
		"a.svg": `<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"/>`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	at := "file:///" + strings.TrimPrefix(filepath.ToSlash(dir), "/")
	at = at[:8] + strings.ToUpper(at[8:9]) + at[9:]
	ask := func(o asker, held bool) string {
		send := func(method, params string) { // waits for no answer: there is none while the page is held
			switch o := o.(type) {
			case *chromium:
				o.send(method, params)
			case *own:
				o.id++
				o.s.Receive([]byte(fmt.Sprintf(`{"id":%d,"method":%q,"params":%s}`, o.id, method, params)))
			}
		}
		come := func() (l []string) {
			switch o := o.(type) {
			case *chromium:
				for len(o.in) > 0 {
					l = append(l, <-o.in)
				}
			case *own:
				o.b.tick()
				l = o.take()
			}
			return l
		}
		if held {
			send("Page.navigate", `{"url":"`+at+`/outer.html"}`)
			for end := time.Now().Add(time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
				come()
			}
		}
		o.do("Page.enable", "")
		o.do("Network.enable", "")
		if held {
			o.do("Fetch.enable", `{"patterns":[{"requestStage":"Request"},{"requestStage":"Response"}]}`)
		}
		names := map[string]string{}
		said := map[string][]string{}
		see := func(all []string) {
			for _, m := range all {
				var e struct {
					Method string
					Params map[string]any
				}
				if json.Unmarshal([]byte(m), &e) != nil {
					continue
				}
				p := e.Params
				id, _ := p["requestId"].(string)
				if l, ok := p["responseHeaders"].([]any); ok {
					for _, h := range l {
						if h := h.(map[string]any); h["name"] == "Last-Modified" {
							h["value"] = "TIME"
						}
					}
				}
				if e.Method == "Network.resourceChangedPriority" {
					continue // when a picture is laid out
				}
				if r, ok := p["request"].(map[string]any); ok {
					name := strings.TrimPrefix(fmt.Sprint(r["url"]), at)
					if e.Method == "Fetch.requestPaused" {
						name += " by Fetch" // in Chromium that comes before or after what Network tells
						said[name] = append(said[name], fmt.Sprintf("paused %v %v %v %v %v", r["method"], p["resourceType"], p["responseStatusCode"], p["responseErrorReason"], clean(r["headers"])), fmt.Sprintf("  answer %v", clean(p["responseHeaders"])))
						send("Fetch.continueRequest", `{"requestId":"`+id+`"}`)
						continue
					}
					names[id] = name
					said[name] = append(said[name], fmt.Sprintf("%s %v %v %v %v", e.Method, p["type"], r["method"], r["initialPriority"], clean(r["headers"])))
					continue
				}
				if !strings.HasPrefix(e.Method, "Network.") || names[id] == "" || strings.HasPrefix(names[id], "data:") {
					continue
				}
				line := e.Method
				if r, ok := p["response"].(map[string]any); ok {
					h, _ := r["headers"].(map[string]any)
					for k := range h {
						if strings.EqualFold(k, "Last-Modified") {
							h[k] = "TIME"
						}
					}
					line += fmt.Sprintf(" %v %v %q %v %v %v %v %v %v", p["type"], r["status"], r["statusText"], r["mimeType"], clean(h), r["protocol"], r["securityState"], r["encodedDataLength"], p["hasExtraInfo"])
				}
				for _, k := range []string{"dataLength", "encodedDataLength", "encodedBodyLength", "errorText", "canceled", "blockedReason"} {
					if v, ok := p[k]; ok {
						line += fmt.Sprintf(" %s=%v", k, v)
					}
				}
				said[names[id]] = append(said[names[id]], line)
			}
		}
		if held { // in a frame: the page of the tab comes while this test's own tab does nothing else
			send("Runtime.evaluate", `{"expression":"document.body.append(Object.assign(document.createElement('iframe'),{src:'page.html'}));0"}`)
		} else {
			send("Page.navigate", `{"url":"`+at+`/page.html"}`)
		}
		for last := time.Now(); time.Since(last) < 2*time.Second; time.Sleep(10 * time.Millisecond) {
			if l := come(); len(l) > 0 {
				last = time.Now()
				see(l)
			}
		}
		var b strings.Builder
		var keys []string
		for k := range said {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			if !strings.HasPrefix(k, "data:") {
				fmt.Fprintf(&b, "=== held %v %s\n%s\n", held, k, strings.Join(said[k], "\n"))
			}
		}
		return strings.ReplaceAll(b.String(), "HeadlessChrome", "Chrome")
	}
	const file = "testdata/networkfiles.txt"
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		said := ask(newChromium(t, chromium, "about:blank"), false)
		said += ask(newChromium(t, chromium, "about:blank"), true)
		if err := os.WriteFile(file, []byte(said), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	got := ""
	for _, held := range []bool{false, true} {
		o := &own{t: t, b: newTab(t, "about:blank")}
		o.s = NewSession(o.b, func(m []byte) { o.got = append(o.got, string(m)) })
		o.b.shown = o.s.Shows
		got += ask(o, held)
		if held { // and a client can answer in place of the file
			answered := false
			if _, _, err := o.b.page.Runtime.EvalText(`document.body.append(Object.assign(document.createElement("script"),{src:"a.js?2"}));0`, "test"); err != nil {
				t.Fatal(err)
			}
			for end := time.Now().Add(10 * time.Second); !answered && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
				o.b.tick()
				for _, m := range o.take() {
					if id := regexp.MustCompile(`"method":"Fetch\.requestPaused".*?"requestId":"([^"]+)"`).FindStringSubmatch(m); id != nil {
						o.do("Fetch.fulfillRequest", `{"requestId":"`+id[1]+`","responseCode":200,"responseHeaders":[{"name":"Content-Type","value":"text/javascript"}],"body":"`+base64.StdEncoding.EncodeToString([]byte("var ran=2"))+`"}`)
						answered = true
					}
				}
			}
			ran := ""
			for end := time.Now().Add(10 * time.Second); ran != "2" && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
				o.b.tick()
				ran, _, _ = o.b.page.Runtime.EvalText("String(window.ran)", "test")
			}
			if ran != "2" {
				t.Errorf("a script that a client gives runs as %q", ran)
			}
		}
		o.s.Close()
	}
	if want := strings.ReplaceAll(string(b), "\r", ""); got != want {
		t.Errorf("--- got\n%s--- in Chromium\n%s", got, want)
	}
}

func clean(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
