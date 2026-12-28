package devtools

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestRecordedNodes has the elements that a recording names found by another client, as
// Lighthouse and the insights of Performance do: the number is the element's backendNodeId,
// also in a frame.
func TestRecordedNodes(t *testing.T) {
	at := site(t, map[string]string{
		"/empty": "<!doctype html><title>empty</title>",
		"/":      `<!doctype html><meta name=viewport content="width=device-width"><title>x</title><p id=small>s</p><h1 id=large>The largest text of the page is here</h1><iframe width=500 height=300 src=/in></iframe>`,
		"/in":    `<!doctype html><title>in</title><b>some</b><i>more</i><div id=grows></div><div id=moves style="height:100px;background:red">moves</div><script>setTimeout(() => grows.style.height = "90px", 300)</script>`,
	})
	o := newOwn(t, at+"/empty")
	var heard []string
	s := NewSession(o.b, func(m []byte) { heard = append(heard, string(m)) })
	o.b.shown = func() { o.s.Shows(); s.Shows() }
	o.do("DOM.enable", "{}")
	o.do("DOM.getDocument", `{"depth":-1}`) // which numbers some that s hasn't
	o.do("Tracing.start", `{"transferMode":"ReportEvents","categories":"-*,devtools.timeline,disabled-by-default-devtools.timeline,loading,blink.user_timing"}`)
	o.do("Page.navigate", `{"url":"`+at+`/"}`)
	for range 40 {
		o.settle(15 * time.Millisecond)
		o.b.show()
	}
	l := append(o.do("Tracing.end", "{}"), o.take()...)
	o.settle(100 * time.Millisecond)
	ids := map[string]int{}
	for _, m := range append(l, o.take()...) {
		var v struct {
			Params struct {
				Value []struct {
					Name string
					Args struct{ Data json.RawMessage }
				}
			}
		}
		if json.Unmarshal([]byte(m), &v) != nil {
			continue
		}
		for _, e := range v.Params.Value {
			var d struct {
				DOMNodeID int
				Main      bool `json:"isMainFrame"`
				NodeID    int  `json:"node_id"`
				Moved     []struct {
					ID int `json:"node_id"`
				} `json:"impacted_nodes"`
			}
			_ = json.Unmarshal(e.Args.Data, &d)
			switch e.Name {
			case "LargestTextPaint::Candidate":
				if d.Main {
					ids["large"] = d.DOMNodeID
				}
			case "ParseMetaViewport":
				ids["META"] = d.NodeID
			case "LayoutShift":
				if len(d.Moved) > 0 {
					ids["moves"] = d.Moved[0].ID
				}
			}
		}
	}
	for _, name := range []string{"large", "META", "moves"} {
		if ids[name] == 0 {
			t.Errorf("nothing is said of %s: %v", name, ids)
			continue
		}
		heard = nil
		s.Receive([]byte(fmt.Sprintf(`{"id":5,"method":"DOM.describeNode","params":{"backendNodeId":%d}}`, ids[name])))
		o.settle(20 * time.Millisecond)
		got := strings.Join(heard, "")
		if !regexp.MustCompile(`"id","` + name + `"|"nodeName":"` + name + `"`).MatchString(got) {
			t.Errorf("%s is %.300s", name, got)
		}
	}
}
