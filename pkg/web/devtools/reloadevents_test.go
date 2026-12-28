package devtools

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/content"
	"godeep/pkg/web/cookies"
)

// TestReloadEvents compares how often each event comes as a page is loaded and reloaded
// with testdata/reloadevents.txt, from the Chromium that DEVTOOLS_CHROMIUM names.
func TestReloadEvents(t *testing.T) {
	t.Parallel() // it mostly waits
	at := site(t, map[string]string{
		"/start": "<title>Start</title>",
		"/plain": "<title>Plain</title><p>text",
		"/page":  "<title>Page</title><script>var good = 1</script>\n<script>var = bad</script>\n<script src=/gone.js></script>\n<div style='height: 40px; overflow: auto'><p style='height: 200px'>long</div>",
		"/ahead": `<title>Ahead</title><script type=speculationrules>{"prefetch": [{"source": "list", "urls": ["/plain"], "eagerness": "conservative"}]}</script><a href=/plain>plain</a>`,
		"/gone":  "<title>Gone</title><link rel=stylesheet href=/no.css><link rel=prefetch href=/no.html><script type=module src=/no.mjs></script><style>@font-face { font-family: F; src: url(/no.woff2) } p { font-family: F }</style><p>text<img src=/no.png><video muted><track default src=/no.vtt></video><script>fetch('/no.json')</script>",
		"/outer": "<title>Outer</title><iframe src=/plain></iframe>",
	})
	say := func(c asker) string {
		var b strings.Builder
		for _, d := range []string{"Network", "Page", "Log", "Runtime", "Debugger", "Preload", "DOM", "CSS"} {
			c.do(d+".enable", "")
		}
		count := func(step string, got []string) {
			for range 8 {
				time.Sleep(100 * time.Millisecond)
				got = append(got, c.run("0")...)
			}
			n, of := map[string]int{}, map[string]string{}
			for _, line := range got {
				name, _, _ := strings.Cut(line, " ")
				var m struct {
					Method string
					Params struct {
						RequestID, ErrorText string
						Request              struct{ URL string }
					}
				}
				if json.Unmarshal([]byte(line), &m) == nil {
					name = m.Method
				}
				switch p := m.Params; name {
				case "Network.requestWillBeSent":
					of[p.RequestID] = strings.TrimPrefix(p.Request.URL, at)
					name += " " + of[p.RequestID]
				case "Network.loadingFinished", "Network.loadingFailed", "Network.responseReceived":
					name = strings.TrimSpace(name + " " + of[p.RequestID] + " " + p.ErrorText)
				}
				if strings.Contains(name, ".") && !strings.Contains(name, "/no.vtt") { // Chromium's end of it is now one, now the other
					n[name]++
				}
			}
			fmt.Fprintf(&b, "== %s\n", step)
			for _, name := range slices.Sorted(maps.Keys(n)) {
				switch name {
				case "Network.dataReceived", "Page.lifecycleEvent", "Runtime.executionContextsCleared": // as time will have it
				case "Debugger.scriptParsed", "Debugger.scriptFailedToParse": // this test's own scripts, and the page comes to the client when it has loaded
				case "DOM.documentUpdated": // Chromium tells of the document once more when it has been read; ours is told of as it changes
				case "Runtime.executionContextDestroyed": // this test ends the page before the client has the next one
				case "Network.resourceChangedPriority": // Gomium asks for all with the priority that they get
				case "CSS.styleSheetAdded", "CSS.fontsUpdated", "DOM.shadowRootPushed", "CSS.mediaQueryResultChanged", "DOM.scrollableFlagUpdated", "DOM.childNodeCountUpdated", "DOM.childNodeInserted", "DOM.childNodeRemoved": // of the document before that
				default:
					fmt.Fprintf(&b, "%s %d\n", name, n[name])
				}
			}
		}
		count("start", c.do("Page.navigate", fmt.Sprintf(`{"url":"%s/plain"}`, at))) // for the icon, which Chromium has asked for already
		b.Reset()
		for _, page := range []string{"plain", "page", "gone", "ahead", "outer"} {
			count(page, append(c.do("Page.navigate", fmt.Sprintf(`{"url":"%s/%s"}`, at, page)), c.do("DOM.getDocument", `{"depth":-1}`)...))
			count(page+" again", append(c.do("Page.reload", ""), c.do("DOM.getDocument", `{"depth":-1}`)...))
			count(page+" without cache", append(c.do("Page.reload", `{"ignoreCache":true}`), c.do("DOM.getDocument", `{"depth":-1}`)...))
		}
		return b.String()
	}
	file := filepath.Join("testdata", "reloadevents.txt")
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
	o.b.icons = content.NewIcons(nil)
	o.b.fetcher.SetCookieJar(cookies.NewCookieJar())
	o.b.shown = o.s.Shows
	got := say(o)
	if path := os.Getenv("RELOAD_OWN"); path != "" {
		_ = os.WriteFile(path, []byte(got), 0o644)
	}
	if d := lineDiff(got, strings.ReplaceAll(string(want), "\r\n", "\n")); d != "" {
		t.Error(d)
	}
}
