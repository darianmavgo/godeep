package devtools

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// TestTargetInside attaches to workers in the older way, in which the messages of their
// sessions go inside of those of the one that attached them.
func TestTargetInside(t *testing.T) {
	at := site(t, map[string]string{
		"/":         `<title>One</title><script>var said = []; w = new Worker("/w.js"); w.onmessage = e => said.push(e.data)</script>`,
		"/w.js":     `const inner = new Worker("/inner.js"); inner.onmessage = e => postMessage(e.data)`,
		"/inner.js": `postMessage("inner")`,
	})
	c := connectTargets(t, newTab(t, at+"/"))
	c.until("both workers", func() bool { return c.eval("said.join()") == "inner" })
	c.call("", "Target.setAutoAttach", `{"autoAttach":true,"waitForDebuggerOnStart":false,"flatten":false}`)
	w := c.attached("", "worker")

	// said is the next message from the session id inside of those of the client's own.
	said := func(id, has string) string {
		t.Helper()
		var in struct{ SessionID, TargetID, Message string }
		c.take(has+" inside", func(m targetMessage) bool {
			return m.Method == "Target.receivedMessageFromTarget" && m.SessionID == "" && json.Unmarshal(m.Params, &in) == nil && in.SessionID == id && strings.Contains(in.Message, has)
		})
		if in.TargetID != w.Info.TargetID {
			t.Errorf("it is from %q, not %q", in.TargetID, w.Info.TargetID)
		}
		return in.Message
	}
	send := func(to, message string) targetMessage {
		t.Helper()
		return c.call("", "Target.sendMessageToTarget", fmt.Sprintf(`{%s,"message":%q}`, to, message))
	}
	in := fmt.Sprintf(`"sessionId":%q`, w.SessionID)
	for _, v := range [][2]string{
		{`{"id":7,"method":"Runtime.evaluate","params":{"expression":"6*7"}}`, `"value":42`},
		{`42`, `{"error":{"code":-32600,"message":"Message must be an object"}}`},
		{`{}`, `{"error":{"code":-32600,"message":"Message must have integer 'id' property"}}`},
		{`{"id":8,"method":"Runtime.enable","sessionId":"none"}`, `"message":"Session with given id not found."`},
	} {
		if m := send(in, v[0]); m.Error != nil {
			t.Errorf("%s: %+v", v[0], m.Error)
		}
		if got := said(w.SessionID, v[1]); strings.Contains(got, "sessionId") {
			t.Errorf("%s names its session", got)
		}
	}
	if m := c.call(w.SessionID, "Runtime.enable", ""); m.Error == nil || m.Error.Code != noSession {
		t.Errorf("it is also a session of the connection: %+v", m)
	}

	// A session in that one has its messages with an id, inside of the same ones.
	send(in, `{"id":9,"method":"Target.setAutoAttach","params":`+attachAll+`}`)
	var inner struct{ Params attachedEvent }
	if err := json.Unmarshal([]byte(said(w.SessionID, "Target.attachedToTarget")), &inner); err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprintf(`"sessionId":%q`, inner.Params.SessionID)
	send(in, `{"id":10,"method":"Runtime.evaluate","params":{"expression":"location.pathname"},`+id+`}`)
	if got := said(w.SessionID, "/inner.js\"}"); !strings.Contains(got, id) {
		t.Errorf("%s has no %s", got, id)
	}
	if m := c.call(inner.Params.SessionID, "Runtime.enable", ""); m.Error == nil || m.Error.Code != noSession {
		t.Errorf("the inner one is a session of the connection: %+v", m)
	}

	// Another one with the same worker, in the newer way.
	flat := c.call("", "Target.attachToTarget", fmt.Sprintf(`{"targetId":%q,"flatten":true}`, w.Info.TargetID))
	var of attachedEvent
	if err := json.Unmarshal(flat.Result, &of); err != nil {
		t.Fatal(err)
	}
	for to, want := range map[string]string{
		`"a":1`:              "Session id must be specified",
		`"sessionId":"none"`: "No session with given id",
		`"targetId":"none"`:  "No session for given target id",
		fmt.Sprintf(`"targetId":%q`, w.Info.TargetID): "Multiple sessions attached, specify id.",
		fmt.Sprintf(`"sessionId":%q`, of.SessionID):   "When using flat protocol, messages are routed to the target via the sessionId attribute.",
	} {
		if m := send(to, "{}"); m.Error == nil || m.Error.Message != want {
			t.Errorf("%s: %+v, want %s", to, m.Error, want)
		}
	}

	c.eval("w.terminate(); 0")
	c.detached("", w.SessionID)
}
