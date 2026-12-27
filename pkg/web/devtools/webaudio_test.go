package devtools

import (
	"encoding/json"
	"fmt"
	"image"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/content"
)

var someID = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f-]{27}`)

var anyID = regexp.MustCompile(`#\d+|` + someID.String())

// audioTold are the events of WebAudio among those of a session, without that word.
func audioTold(events []string) (l []string) {
	for _, e := range events {
		var m struct {
			Method string
			Params json.RawMessage
		}
		if json.Unmarshal([]byte(e), &m) == nil && strings.HasPrefix(m.Method, "WebAudio.") {
			l = append(l, m.Method[len("WebAudio."):]+" "+string(m.Params))
		}
	}
	return l
}

// numbered has the fields of each event in order, and a number for each id.
func numbered(events []string) (l []string) {
	ids := map[string]string{}
	for _, e := range events {
		name, params, _ := strings.Cut(e, " ")
		var m map[string]any
		_ = json.Unmarshal([]byte(params), &m)
		b, _ := json.Marshal(m)
		l = append(l, name+" "+anyID.ReplaceAllStringFunc(string(b), func(id string) string {
			if ids[id] == "" {
				ids[id] = fmt.Sprintf("#%d", len(ids)+1)
			}
			return ids[id]
		}))
	}
	return l
}

func TestWebAudio(t *testing.T) {
	page, err := os.ReadFile("testdata/webaudio.html")
	if err != nil {
		t.Fatal(err)
	}
	told, err := os.ReadFile("testdata/webaudio.txt") // by Chromium 162.0.8227, of the same page
	if err != nil {
		t.Fatal(err)
	}
	want := numbered(strings.Split(strings.TrimSpace(string(told)), "\n"))
	b := newTab(t, site(t, map[string]string{"/": string(page)})+"/")
	c := newTalker(t, b)
	same := func(command, params, want string) {
		t.Helper()
		if got := c.ask("WebAudio."+command, params); got != want {
			t.Errorf("%s %s\n got %s\nwant %s", command, params, got, want)
		}
	}
	same("getRealtimeData", `{"contextId":"a"}`, "error: Enable agent first.")
	same("enable", "{}", "{}")
	same("enable", "{}", "{}")
	same("getRealtimeData", `{"contextId":"a"}`, "error: Cannot find BaseAudioContext with such id.")
	c.eval(`run().then((v) => { document.title = "done" }, (e) => { document.title = "done"; console.log(String(e.stack)) }); 1`)
	b.untilDone()
	for _, e := range c.said() { // the first is that offline one
		if id := someID.FindString(e); id != "" && strings.Contains(e, "WebAudio") {
			same("getRealtimeData", `{"contextId":"`+id+`"}`, "error: ContextRealtimeData is only avaliable for an AudioContext.")
			break
		}
	}
	c.must("Page.reload", "{}")
	for end := time.Now().Add(20 * time.Second); len(audioTold(c.said())) < len(want) && time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		b.tick()
	}
	same("disable", "{}", "{}")
	same("getRealtimeData", `{"contextId":"a"}`, "error: Enable agent first.")
	got := numbered(audioTold(c.said()))
	for i := range max(len(got), len(want)) {
		g, w := "nothing", "nothing"
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g != w {
			t.Fatalf("event %d is\n%s\nwant\n%s\n%v", i, g, w, b.page.ConsoleSnapshot())
		}
	}
}

// TestWebAudioGoes has a context run without a device, and nodes that are let go.
func TestWebAudioGoes(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<!doctype html><title>x</title><script>
		window.c = new AudioContext(); c.resume(); function drop() { for (let i = 0; i < 50; i++) c.createGain() }</script>`})+"/")
	c := newTalker(t, b)
	c.must("WebAudio.enable", "{}")
	c.must("HeapProfiler.enable", "{}")
	c.eval(`c.resume().then(() => { document.title = "done" }); drop(); 1`)
	id := someID.FindString(strings.Join(c.said(), ""))
	nodes, params := 0, 0
	var now struct {
		RealtimeData struct{ CurrentTime, RenderCapacity, CallbackIntervalMean, CallbackIntervalVariance float64 }
	}
	for wait := 25 * time.Millisecond; wait < 4*time.Second; wait *= 2 {
		time.Sleep(wait)
		c.must("HeapProfiler.collectGarbage", "{}")
		all := strings.Join(c.said(), "\n")
		nodes, params = strings.Count(all, "WebAudio.audioNodeWillBeDestroyed"), strings.Count(all, "WebAudio.audioParamWillBeDestroyed")
		if err := json.Unmarshal([]byte(c.ask("WebAudio.getRealtimeData", `{"contextId":"`+id+`"}`)), &now); err != nil {
			t.Fatal(err)
		}
		if nodes >= 40 && params >= 40 && now.RealtimeData.CurrentTime > 0.05 {
			break
		}
	}
	if d := now.RealtimeData; nodes < 40 || params < 40 || d.CurrentTime < 0.05 || d.CallbackIntervalMean < 0.002 || d.CallbackIntervalMean > 0.2 || d.CallbackIntervalVariance < 0 || d.RenderCapacity < 0 {
		t.Errorf("%d nodes and %d parameters went; %+v", nodes, params, d)
	}
}

func TestWebAudioPanel(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<!doctype html><title>x</title><script>
		function go() { window.c = new AudioContext(); const o = window.o = c.createOscillator(), g = window.g = c.createGain(); o.connect(g).connect(c.destination); o.connect(g.gain) }</script>`})+"/")
	f, err := Open(t.Context(), content.Options{ViewportWidth: 1200, ViewportHeight: 700, Fetcher: b.fetcher, AsyncImages: true}, b, Window{}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b.shown = f.Session.Shows
	img, large, text, step, since := image.NewNRGBA(image.Rect(0, 0, 800, 600)), image.NewNRGBA(image.Rect(0, 0, 1200, 700)), "", 0, time.Now()
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		b.tick()
		b.page.RenderViewport(img, 1, nil)
		f.Page.Tick()
		if time.Since(since) < 100*time.Millisecond {
			continue
		}
		since = time.Now()
		if text, _, err = f.Page.Runtime.EvalText(deepText, "test"); err != nil {
			t.Fatal(err)
		}
		switch step {
		case 0:
			if strings.Contains(text, "Accessibility") {
				f.Show("web-audio")
				step++
			}
		case 1:
			if strings.Contains(text, "Web Audio API") {
				if _, err := b.page.EvalV8(t.Context(), "go()"); err != nil {
					t.Fatal(err)
				}
				step++
			}
		default:
			f.Page.RenderViewport(large, 1, nil)
			if step++; step > 12 && strings.Contains(text, "Render capacity") {
				shot(t, f.Page, "webaudio")
				if !strings.Contains(text, "AudioContext") || !strings.Contains(text, "Sample rate") {
					t.Error(text)
				}
				return
			}
		}
	}
	shot(t, f.Page, "webaudio")
	t.Errorf("stopped at step %d:\n%s", step, text)
}
