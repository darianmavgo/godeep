package devtools

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/content"
)

// What the console says of a request that failed names it as the Network domain does.
func TestNotesNameRequests(t *testing.T) {
	at := site(t, map[string]string{"/": `<link rel=stylesheet href=/no.css><script src=/no.js></script><script type=module src=/no.mjs></script><img src=/no.png><iframe src=/no.html></iframe>
<style>@font-face { font-family: f; src: url(/no.woff2) } p { font-family: f }</style><p>Text</p><script>fetch("/no.json"); new Worker("/worker.js")</script>`})
	b := newTab(t, "")
	c := connect(t, b)
	b.shown = c.s.Shows
	c.want("Network.enable", `{}`, `{}`)
	asked := map[string]string{}
	b.Navigate(at + "/")
	want := []string{"/no.css", "/no.html", "/no.js", "/no.json", "/no.mjs", "/no.png", "/no.woff2"} // Chromium says nothing of a worker's own script
	var said []string
	for end := time.Now().Add(20 * time.Second); len(said) < len(want) && time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		b.tick()
		said = nil
		notes, _, stop := b.page.WatchNotes(func(content.ConsoleEntry) {})
		stop()
		for _, e := range notes {
			if e.Source == content.FromNetwork {
				said = append(said, strings.TrimPrefix(e.URL, at))
				asked[strings.TrimPrefix(e.URL, at)] = e.Request
			}
		}
	}
	slices.Sort(said)
	if !slices.Equal(said, want) {
		t.Errorf("said of %v, want %v", said, want)
	}
	seen := 0
	for len(c.got) > 0 {
		var in struct {
			Method string
			Params struct {
				ID      string `json:"requestId"`
				Request struct{ URL string }
			}
		}
		_ = json.Unmarshal([]byte(<-c.got), &in)
		path := strings.TrimPrefix(in.Params.Request.URL, at)
		if in.Method != "Network.requestWillBeSent" || !slices.Contains(want, path) {
			continue
		}
		if seen++; in.Params.ID == "" || in.Params.ID != asked[path] {
			t.Errorf("%s is %q in Network, %q in the console", path, in.Params.ID, asked[path])
		}
	}
	if seen != len(want) {
		t.Errorf("Network told of %d, want %d", seen, len(want))
	}
}
