package devtools

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// The frontend forgets what has ended when it hears of a page, so that comes first.
func TestEndsComeAfterThePage(t *testing.T) {
	at := site(t, map[string]string{"/": `<!doctype html><link rel=stylesheet href=a.css><iframe src=/in></iframe><script src=a.js></script>`, "/a.js": `1`, "/a.css": `p { color: red }`,
		"/in": `<!doctype html><link rel=stylesheet href=b.css><script src=b.js></script>`, "/b.js": `2`, "/b.css": `p { color: red }`})
	b := newTab(t, at+"/")
	c := connect(t, b)
	c.ask("Page.enable", `{}`)
	c.ask("Network.enable", `{}`)
	b.shown = c.s.Shows
	b.Navigate(at + "/")
	b.tick()
	_, events := c.ask("Runtime.evaluate", `{"expression":"1"}`)
	named := map[string]string{}
	var order []string
	for _, line := range strings.Split(events, "\n") {
		id := func(name string) string {
			_, rest, _ := strings.Cut(line[max(0, strings.Index(line, `"request":`)):], `"`+name+`":"`)
			id, _, _ := strings.Cut(rest, `"`)
			return id
		}
		switch method, _, _ := strings.Cut(line, " "); method {
		case "Network.requestWillBeSent":
			named[id("requestId")] = strings.TrimPrefix(id("url"), at)
		case "Network.loadingFinished":
			order = append(order, named[id("requestId")])
		case "Page.frameNavigated":
			order = append(order, "shows "+strings.TrimPrefix(id("url"), at))
		}
	}
	for _, l := range [][]string{{"/", "/a.js", "/a.css"}, {"/in", "/b.js", "/b.css"}} {
		page := slices.Index(order, "shows "+l[0])
		for i, name := range l {
			if at := slices.Index(order, name); at < 0 || page < 0 || i > 0 && at < page {
				t.Errorf("%s: %q", name, order)
			}
		}
	}
}

// The request for a frame of another site begins in the page's session, and goes on in the
// frame's own, which has the body then.
func TestFrameDocumentEndsInItsSession(t *testing.T) {
	far := strings.Replace(site(t, map[string]string{"/": `<p>far`}), "127.0.0.1", "localhost", 1)
	at := site(t, map[string]string{"/": `<title>One</title><script>1</script><p>near`, "/near": `<p>in`})
	for _, waits := range []bool{true, false} {
		c := connectTargets(t, newTab(t, at+"/"))
		c.call("", "Network.enable", "")
		c.call("", "Target.setAutoAttach", fmt.Sprintf(`{"autoAttach":true,"waitForDebuggerOnStart":%v,"flatten":true}`, waits))
		c.eval(fmt.Sprintf(`document.body.innerHTML = '<iframe src="%s/"></iframe><iframe src="/near"></iframe>'; 0`, far))
		f := c.attached("", "iframe")
		id := ""
		for _, address := range []string{far + "/", at + "/near"} {
			var e struct{ RequestID string }
			_ = json.Unmarshal(c.take(address, func(m targetMessage) bool {
				return m.SessionID == "" && m.Method == "Network.responseReceived" && strings.Contains(string(m.Params), `"url":"`+address+`"`)
			}).Params, &e)
			if address == far+"/" {
				id = e.RequestID
				continue
			}
			c.take("the end of the near frame", func(m targetMessage) bool {
				return m.SessionID == "" && m.Method == "Network.loadingFinished" && strings.Contains(string(m.Params), `"`+e.RequestID+`"`)
			})
		}
		of := func(method string) func(m targetMessage) bool {
			return func(m targetMessage) bool {
				return m.Method == method && strings.Contains(string(m.Params), `"`+id+`"`)
			}
		}
		c.call(f.SessionID, "Network.enable", "")
		if c.still(); waits {
			c.mu.Lock()
			early := slices.ContainsFunc(c.got, of("Network.loadingFinished"))
			c.mu.Unlock()
			if early {
				t.Error("the end is told while the frame waits")
			}
			c.call(f.SessionID, "Runtime.runIfWaitingForDebugger", "")
		}
		for _, method := range []string{"Network.dataReceived", "Network.loadingFinished"} {
			if m := c.take(method, of(method)); m.SessionID != f.SessionID {
				t.Errorf("%s comes to %q", method, m.SessionID)
			}
		}
		if m := c.call(f.SessionID, "Network.getResponseBody", `{"requestId":"`+id+`"}`); !strings.Contains(string(m.Result), "far") {
			t.Errorf("%+v %s", m.Error, m.Result)
		}
	}
}

func TestReloadWithFarFrames(t *testing.T) {
	far := strings.Replace(site(t, map[string]string{"/": `<p>far`}), "127.0.0.1", "localhost", 1)
	at := site(t, map[string]string{"/": `<title>One</title><script>1</script>`, "/two": `<title>Two</title><iframe src="` + far + `/?1"></iframe><iframe src="` + far + `/?2"></iframe>`})
	c := connectTargets(t, newTab(t, at+"/"))
	c.call("", "Target.setAutoAttach", `{"autoAttach":true,"waitForDebuggerOnStart":false,"flatten":true}`)
	c.call("", "Network.enable", "")
	c.call("", "Page.navigate", `{"url":"`+at+`/two"}`)
	f := c.attached("", "iframe")
	c.tab.Navigate(at + "/two")
	c.detached("", f.SessionID)
	c.attached("", "iframe")
	c.attached("", "iframe")
}
