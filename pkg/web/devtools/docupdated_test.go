package devtools

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/content"
)

// The client hears that the document is another one when the page comes, and once more when
// it is parsed, before Page.domContentEventFired; not of a frame's, and not while the domain
// is off. The order is Chromium 162's after Page.reload.
func TestDocumentUpdated(t *testing.T) {
	at0 := site(t, map[string]string{
		"/":   `<!doctype html><title>One</title><p>one</p><iframe src=/in></iframe>`,
		"/in": `<p>in</p>`,
	})
	for _, early := range []bool{true, false} { // the tab shows the page while it loads, or after
		o := newOwn(t, at0+"/")
		heard := func() (l []string) {
			for _, m := range o.take() {
				var e struct {
					Method string
					Params struct {
						Frame struct{ ParentID string }
					}
				}
				if json.Unmarshal([]byte(m), &e); e.Params.Frame.ParentID == "" && slices.Contains([]string{"Page.frameNavigated", "DOM.documentUpdated", "Page.domContentEventFired", "Page.loadEventFired"}, e.Method) {
					l = append(l, e.Method)
				}
			}
			return l
		}
		again := func() string {
			o.take()
			o.b.early = nil
			if early {
				o.b.early = func(p *content.Page) { o.s.Goes(p) }
			}
			o.b.Reload(false)
			o.b.shown = nil
			o.s.Shows()
			var l []string
			for end := time.Now().Add(10 * time.Second); !slices.Contains(l, "Page.loadEventFired") && time.Now().Before(end); time.Sleep(time.Millisecond) {
				o.b.tick()
				l = append(l, heard()...)
			}
			return strings.Join(l, " ")
		}
		o.do("Page.enable", "")
		o.do("DOM.enable", "")
		o.do("DOM.getDocument", "")
		if got, want := again(), "Page.frameNavigated DOM.documentUpdated DOM.documentUpdated Page.domContentEventFired Page.loadEventFired"; early && got != want {
			t.Errorf("shown early: %s", got)
		} else if strings.Count(got, "DOM.documentUpdated") != 2 {
			t.Errorf("shown late: %s", got)
		}
		o.do("DOM.disable", "")
		if got := again(); strings.Contains(got, "DOM.") {
			t.Errorf("off: %s", got)
		}
	}
}
