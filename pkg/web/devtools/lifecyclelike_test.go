package devtools

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/cookies"
)

// TestLifecycleLike compares the stages that pages and their frames come to with
// testdata/lifecyclelike.txt, from the Chromium that DEVTOOLS_CHROMIUM names.
func TestLifecycleLike(t *testing.T) {
	at := site(t, map[string]string{
		"/start":  "<title>Start</title>",
		"/plain":  "<title>Plain</title><p>text",
		"/outer":  "<title>Outer</title><iframe src=/plain></iframe>",
		"/nested": "<title>Nested</title><iframe src=/outer></iframe>",
		"/blank":  "<title>Blank</title><iframe src=about:blank></iframe>",
		"/none":   "<title>None</title><iframe></iframe>",
		"/srcdoc": "<title>Srcdoc</title><iframe srcdoc='<p>inside'></iframe>",
	})
	say := func(c asker) string {
		var b strings.Builder
		frames := map[string]int{}
		var got []string
		wait := func(least time.Duration) {
			for end := time.Now().Add(least); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
				got = append(got, c.run("0")...)
			}
		}
		note := func(step string) {
			fmt.Fprintf(&b, "== %s\n", step)
			names := map[int][]string{}
			for _, line := range got {
				var m struct {
					Method string
					Params struct{ FrameID, LoaderID, Name string }
				}
				if json.Unmarshal([]byte(line), &m) != nil || m.Method != "Page.lifecycleEvent" || strings.HasPrefix(m.Params.Name, "first") {
					continue
				}
				if frames[m.Params.FrameID] == 0 {
					frames[m.Params.FrameID] = len(frames) + 1
				}
				if m.Params.LoaderID == "" {
					t.Errorf("no loader: %s", line)
				}
				n := frames[m.Params.FrameID]
				if s := m.Params.Name; strings.HasPrefix(s, "network") && (n > 1 || slices.Contains(names[n], s)) {
					continue // an empty document may have been quiet for long enough, and Chromium may say it twice
				}
				names[n] = append(names[n], m.Params.Name)
				if s := m.Params.Name; (s == "DOMContentLoaded" || s == "load") && step != "blank" { // there Gomium goes to about:blank only after the page's DOMContentLoaded
					fmt.Fprintf(&b, "frame %d: %s\n", n, s) // these come in an order
				}
			}
			for n := 1; n <= len(frames); n++ {
				if names[n] != nil {
					slices.Sort(names[n])
					fmt.Fprintf(&b, "all of frame %d: %s\n", n, strings.Join(names[n], " "))
				}
			}
			got = nil
		}
		wait(500 * time.Millisecond) // until /start has loaded
		c.do("Page.enable", "")
		got = c.do("Page.setLifecycleEventsEnabled", `{"enabled":true}`)
		wait(time.Second)
		note("enabled") // which has the loader that /start came to
		b.Reset()
		for _, page := range []string{"plain", "outer", "nested", "blank", "none", "srcdoc"} {
			for id, n := range frames {
				if n != 1 {
					delete(frames, id)
				}
			}
			got = c.do("Page.navigate", fmt.Sprintf(`{"url":"%s/%s"}`, at, page))
			wait(2 * time.Second)
			note(page)
		}
		got = c.do("Page.setLifecycleEventsEnabled", `{"enabled":true}`)
		wait(100 * time.Millisecond)
		note("enabled again")
		return b.String()
	}
	file := filepath.Join("testdata", "lifecyclelike.txt")
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		if err := os.WriteFile(file, []byte(say(newChromium(t, chromium, at+"/start"))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	o := newOwn(t, at+"/start")
	o.b.fetcher.SetCookieJar(cookies.NewCookieJar())
	o.b.shown = o.s.Shows
	if d := lineDiff(say(o), strings.ReplaceAll(string(want), "\r\n", "\n")); d != "" {
		t.Error(d)
	}
}
