package devtools

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestRecordedFrames has the frames of a recording by the ids that the protocol gives them, with
// the frame around each, and each request with the frame that made it. DEVTOOLS_CHROMIUM asks
// Chromium, which does the same.
func TestRecordedFrames(t *testing.T) {
	at := site(t, map[string]string{
		"/empty":   "<!doctype html><title>empty</title>",
		"/":        `<!doctype html><title>x</title><link rel=stylesheet href=/top.css><p>top</p><iframe src=/in></iframe>`,
		"/in":      `<!doctype html><link rel=stylesheet href=/in.css><p>in</p><iframe src=/deep></iframe>`,
		"/deep":    `<!doctype html><link rel=stylesheet href=/deep.css><p>deep</p>`,
		"/top.css": "p { color: red }", "/in.css": "p { color: green }", "/deep.css": "p { color: blue }",
	})
	var b asker
	var settle func() []string
	if path := os.Getenv("DEVTOOLS_CHROMIUM"); path != "" {
		c := newChromium(t, path, at+"/empty")
		b, settle = c, func() []string { time.Sleep(time.Second); return c.run("1") }
	} else {
		o := newOwn(t, at+"/empty")
		b, settle = o, func() []string { o.settle(200 * time.Millisecond); return o.take() }
	}
	b.do("Page.enable", "{}")
	b.do("Tracing.start", `{"transferMode":"ReportEvents","categories":"-*,devtools.timeline,disabled-by-default-devtools.timeline"}`)
	b.do("Page.navigate", `{"url":"`+at+`/"}`)
	settle()
	type tree struct {
		Frame struct{ ID, ParentID, URL string }
		Kids  []tree `json:"childFrames"`
	}
	var is struct{ Result struct{ FrameTree tree } }
	l := b.do("Page.getFrameTree", "{}")
	if err := json.Unmarshal([]byte(l[len(l)-1]), &is); err != nil {
		t.Fatal(err)
	}
	names := map[string]string{"": "none"}
	var walk func(f tree)
	walk = func(f tree) {
		names[f.Frame.ID] = strings.TrimPrefix(f.Frame.URL, at)
		for _, k := range f.Kids {
			walk(k)
		}
	}
	walk(is.Result.FrameTree)
	if len(names) != 4 {
		t.Fatalf("the frames are %v", names)
	}
	var got []string
	for _, m := range append(b.do("Tracing.end", "{}"), settle()...) {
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
			var d struct{ Frame, Parent, URL string }
			if json.Unmarshal(e.Args.Data, &d) != nil || !strings.HasPrefix(d.URL, at) {
				continue
			}
			switch e.Name {
			case "FrameCommittedInBrowser":
				got = append(got, fmt.Sprintf("%s is in %s, around it %s", strings.TrimPrefix(d.URL, at), names[d.Frame], names[d.Parent]))
			case "ResourceSendRequest", "CommitLoad":
				got = append(got, fmt.Sprintf("%s of %s by %s", e.Name, strings.TrimPrefix(d.URL, at), names[d.Frame]))
			}
		}
	}
	slices.Sort(got)
	want := []string{
		"/ is in /, around it none", "/deep is in /deep, around it /in", "/in is in /in, around it /",
		"CommitLoad of / by /", "CommitLoad of /deep by /deep", "CommitLoad of /in by /in",
		"ResourceSendRequest of / by /", "ResourceSendRequest of /deep by /deep", "ResourceSendRequest of /deep.css by /deep",
		"ResourceSendRequest of /in by /in", "ResourceSendRequest of /in.css by /in", "ResourceSendRequest of /top.css by /",
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s\n\nnot\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
