package devtools

import (
	"strings"
	"testing"

	"godeep/pkg/web/content"
)

// Page.frameStartedNavigating tells a reload from one past the cache.
func TestReloadType(t *testing.T) {
	addr := site(t, map[string]string{"/": "one"})
	b := newTab(t, addr+"/")
	c := connect(t, b)
	b.shown = c.s.Shows
	c.ask("Page.enable", `{}`)
	for params, want := range map[string]string{`{}`: "reload", `{"ignoreCache":true}`: "reloadBypassingCache"} {
		_, events := c.ask("Page.reload", params)
		_, more := c.ask("Runtime.evaluate", `{"expression":"1"}`)
		if events += more; !strings.Contains(events, `"navigationType":"`+want+`"`) {
			t.Errorf("%s: no %s in %s", params, want, events)
		}
	}
}

// A frame that would be a secure context but for the page around it says so.
func TestSecureContextType(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": "one"})+"/")
	c := connect(t, b)
	c.ask("Page.enable", `{}`)
	for _, f := range []struct {
		origin string
		secure bool
		want   string
	}{
		{"https://a.test", true, "Secure"}, {"https://a.test", false, "InsecureAncestor"}, {"http://a.test", false, "InsecureScheme"},
		{"http://localhost:8000", true, "SecureLocalhost"}, {"http://localhost:8000", false, "InsecureAncestor"}, {"://", false, "InsecureScheme"},
	} {
		if got := c.s.frameOf(content.FrameInfo{ID: "x", URL: f.origin + "/", Origin: f.origin, Secure: f.secure}).SecureContext; got != f.want {
			t.Errorf("%s, secure %v: %s, want %s", f.origin, f.secure, got, f.want)
		}
	}
}
