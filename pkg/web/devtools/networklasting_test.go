package devtools

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestLastingBodiesShared: the sessions of a client share what it had kept, with the
// largest limit that one of them named, also after the target is gone that loaded it
// (Chromium's durable-messages-global-limits.js, there with pages of one browser).
func TestLastingBodiesShared(t *testing.T) {
	at := site(t, map[string]string{"/": `<title>One</title><div id=d></div><script>1</script>`, "/in": `<p>in`, "/a": strings.Repeat("a", 12000), "/b": strings.Repeat("b", 12000), "/c": strings.Repeat("c", 12000)})
	c := connectTargets(t, newTab(t, at+"/"))
	c.call("", "Target.setAutoAttach", attachAll)
	c.call("", "Network.enable", `{"maxTotalBufferSize":20000,"enableDurableMessages":true}`)
	c.eval(`d.innerHTML = '<iframe src="` + strings.Replace(at, "127.0.0.1", "localhost", 1) + `/in"></iframe>'; 0`)
	f := c.attached("", "iframe").SessionID
	c.call(f, "Network.enable", `{"maxTotalBufferSize":30000,"enableDurableMessages":true}`)
	c.call(f, "Runtime.runIfWaitingForDebugger", "")
	c.take("the frame", func(m targetMessage) bool { return m.Method == "Network.loadingFinished" && m.SessionID == f })
	loads := func(session, address string) (id string) {
		c.call(session, "Runtime.evaluate", `{"expression":"fetch('`+address+`').then(r => r.text()); 0"}`)
		for _, method := range []string{"Network.requestWillBeSent", "Network.loadingFinished"} {
			c.take(method, func(m targetMessage) bool {
				var e struct {
					RequestID string
					Request   struct{ URL string }
				}
				if m.Method != method || m.SessionID != session || json.Unmarshal(m.Params, &e) != nil || id == "" && !strings.HasSuffix(e.Request.URL, address) || id != "" && e.RequestID != id {
					return false
				}
				id = e.RequestID
				return true
			})
		}
		return id
	}
	a, b := loads(f, "/a"), loads(f, "/b")
	c.eval(`d.innerHTML = ''; 0`)
	c.detached("", f)
	has := func(id string) bool {
		m := c.call("", "Network.getResponseBody", `{"requestId":"`+id+`"}`)
		return m.Error == nil && len(m.Result) > 12000
	}
	if !has(a) || !has(b) {
		t.Error("the page's session has no body of what its frame loaded")
	}
	d := loads("", "/c")
	if has(a) || !has(b) || !has(d) {
		t.Error("the oldest did not go for the newest")
	}
}
