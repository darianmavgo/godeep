package devtools

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Which requests say Save-Data while the tools have the data saver on: what Chromium
// 162.0.8227.0 sent for the same page.
func TestSaveData(t *testing.T) {
	var mu sync.Mutex
	got := map[string]string{}
	pages := map[string]string{
		"/":     `<!doctype html><link rel=stylesheet href=/a.css><img src=/b.png><script src=/c.js></script><iframe src=/in></iframe><script>fetch("/d"); fetch("/own", {headers: {"Save-Data": "mine"}}); const w = new Worker("/w.js"); const x = new XMLHttpRequest(); x.open("GET", "/x"); x.send()</script>`,
		"/in":   `<!doctype html><script src=/e.js></script>`,
		"/w.js": `fetch("/f")`,
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got[r.URL.Path] = strings.Join(r.Header.Values("Save-Data"), "|")
		mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, ".js"):
			w.Header().Set("Content-Type", "text/javascript")
		case strings.HasSuffix(r.URL.Path, ".css"):
			w.Header().Set("Content-Type", "text/css")
		default:
			w.Header().Set("Content-Type", "text/html")
		}
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(pages[r.URL.Path]))
	}))
	defer s.Close()
	all := func() string {
		mu.Lock()
		defer mu.Unlock()
		out := []string{}
		for _, k := range slices.Sorted(maps.Keys(got)) {
			if k != "/favicon.ico" {
				out = append(out, k+"="+got[k])
			}
		}
		got = map[string]string{}
		return strings.Join(out, " ")
	}
	const on = "/= /a.css=on /b.png=on /c.js=on /d=on /e.js=on /f= /in= /own=on /w.js= /x=on"
	const off = "/= /a.css= /b.png= /c.js= /d= /e.js= /f= /in= /own=mine /w.js= /x="
	if path := os.Getenv("SAVE_CHROMIUM"); path != "" {
		c := newChromium(t, path, s.URL+"/")
		time.Sleep(2 * time.Second)
		all()
		c.do("Page.enable", "{}")
		c.do("Emulation.setDataSaverOverride", `{"dataSaverEnabled":true}`)
		c.do("Page.reload", "{}")
		time.Sleep(2 * time.Second)
		t.Log("on ", all())
		c.do("Emulation.setDataSaverOverride", `{"dataSaverEnabled":false}`)
		c.do("Page.reload", "{}")
		time.Sleep(2 * time.Second)
		t.Log("off", all())
		return
	}
	b := newTab(t, "about:blank")
	c := newTalker(t, b)
	load := func() string {
		b.Navigate(s.URL + "/")
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			b.tick()
			mu.Lock()
			n := len(got)
			mu.Unlock()
			if n >= strings.Count(on, "=") {
				break
			}
		}
		return all()
	}
	c.must("Emulation.setDataSaverOverride", `{"dataSaverEnabled":true}`)
	if got := load(); got != on {
		t.Errorf("on: %s\nwant %s", got, on)
	}
	b.show()
	c.must("Emulation.setDataSaverOverride", `{"dataSaverEnabled":false}`)
	if got := load(); got != off {
		t.Errorf("off: %s\nwant %s", got, off)
	}
}
