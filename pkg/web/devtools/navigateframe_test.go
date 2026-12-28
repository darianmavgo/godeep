package devtools

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// TestNavigateFrames has Page.navigate send frames somewhere, and not the page around them.
func TestNavigateFrames(t *testing.T) {
	pages := map[string]string{
		"/":      `<title>One</title><iframe id=a src="/outer"></iframe>`,
		"/outer": `<p>outer</p><iframe id=b src="/inner"></iframe>`,
		"/inner": `<p>inner</p>`, "/next": `<p>next</p>`,
	}
	at := site(t, pages)
	far := strings.Replace(site(t, pages), "127.0.0.1", "localhost", 1)
	c := connectTargets(t, newTab(t, at+"/"))
	c.call("", "Page.enable", "")
	c.call("", "Target.setAutoAttach", `{"autoAttach":true,"waitForDebuggerOnStart":false,"flatten":true}`)
	type tree struct {
		Frame       struct{ ID, URL string }
		ChildFrames []tree
	}
	frames := func() tree {
		t.Helper()
		var r struct{ FrameTree tree }
		if err := json.Unmarshal(c.call("", "Page.getFrameTree", "").Result, &r); err != nil {
			t.Fatal(err)
		}
		return r.FrameTree
	}
	c.until("the inner frame", func() bool {
		f := frames()
		return len(f.ChildFrames) == 1 && len(f.ChildFrames[0].ChildFrames) == 1 && f.ChildFrames[0].ChildFrames[0].Frame.URL == at+"/inner"
	})
	first := frames()
	a, b := first.ChildFrames[0].Frame.ID, first.ChildFrames[0].ChildFrames[0].Frame.ID
	goes := func(frame, to, failed string) {
		t.Helper()
		var r struct{ FrameID, LoaderID, ErrorText string }
		m := c.call("", "Page.navigate", fmt.Sprintf(`{"url":%q,"frameId":%q}`, to, frame))
		if err := json.Unmarshal(m.Result, &r); err != nil || m.Error != nil {
			t.Fatalf("%s: %+v %v", to, m.Error, err)
		}
		if r.FrameID != frame || r.LoaderID == "" || r.ErrorText != failed {
			t.Errorf("%s: %+v, want %q", to, r, failed)
		}
	}
	goes(b, at+"/next", "")
	if f := frames(); f.Frame.URL != at+"/" || f.ChildFrames[0].Frame.URL != at+"/outer" || f.ChildFrames[0].ChildFrames[0].Frame.URL != at+"/next" {
		t.Errorf("after the inner one: %+v", f)
	}
	goes(a, far+"/next", "")
	apart := c.attached("", "iframe")
	if apart.Info.TargetID != a {
		t.Errorf("another target than the frame: %+v", apart.Info)
	}
	goes(a, at+"/next", "")
	c.detached("", apart.SessionID)
	if f := frames(); f.Frame.URL != at+"/" || f.ChildFrames[0].Frame.ID != a || f.ChildFrames[0].Frame.URL != at+"/next" {
		t.Errorf("after coming back: %+v", f)
	}
	goes(a, "http://127.0.0.1:1/", "net::ERR_UNSAFE_PORT")
	if m := c.call("", "Page.navigate", fmt.Sprintf(`{"url":%q,"frameId":"none"}`, at)); m.Error == nil || m.Error.Message != "No frame with given id found" {
		t.Errorf("a frame that there isn't: %+v", m)
	}
}
