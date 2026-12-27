package gomiumgio

import (
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// The Recorder panel records what is done on a page and does it again.
func TestToolsRecorder(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := map[string]string{"/": "index.html", "/frame": "frame.html", "/two": "two.html"}[r.URL.Path]
		if name == "" {
			http.NotFound(w, r)
			return
		}
		b, err := os.ReadFile(filepath.Join("testdata", "recorder", name))
		if err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write(b)
	}))
	defer srv.Close()
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/")
	r.press(key.NameF12, 0)
	r.toolsSay("Elements", "Styles")
	tab := r.win.tab()
	tools := tab.tools
	tools.front.Show("chrome-recorder")
	run := func(script string) string {
		t.Helper()
		s, _, err := tools.tab.WebPage().Runtime.EvalText(script, "test")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	wait := func(what string, done func() bool) {
		t.Helper()
		for end := time.Now().Add(30 * time.Second); !done(); time.Sleep(2 * time.Millisecond) {
			if time.Now().After(end) {
				shot(t, r.win, "tools-recorder-failed", image.Pt(1264, 892))
				for _, c := range tools.tab.WebPage().ConsoleSnapshot() {
					if c.Level == "error" {
						t.Log(c.Text)
					}
				}
				t.Fatalf("no %s in %s", what, run(toolsText))
			}
			r.frame(16*time.Millisecond, r.win.Frame)
		}
	}
	press := func(what string) {
		t.Helper()
		wait(what, func() bool {
			return run(`(() => { const find = (n) => { if (n.shadowRoot) { const r = find(n.shadowRoot); if (r) return r; }
				if (/^(DEVTOOLS-)?BUTTON$/.test(n.tagName) && (n.textContent.trim() === `+strconv.Quote(what)+` || n.title === `+strconv.Quote(what)+`)) return n;
				for (const c of n.children || []) { const r = find(c); if (r) return r; } return null; };
				const n = find(document.body); if (!n || n.disabled) return ""; n.click(); return "clicked"; })()`) == "clicked"
		})
	}
	flow := func() string {
		return run(`JSON.stringify(recorder?.RecorderPanel.RecorderPanel.instance().currentRecording?.flow, null, 1) || ""`)
	}
	press("Create recording")
	r.toolsSay("Start recording")
	run(`import("./panels/recorder/recorder.js").then((m) => { globalThis.recorder = m; }, (e) => { console.error(String(e)); }); globalThis.recorder = null; ""`)
	wait("module", func() bool { return run(`String(!!globalThis.recorder)`) == "true" })
	press("Start recording")
	wait("recording", func() bool { return strings.Contains(flow(), `"navigate"`) })
	for range 30 {
		r.frame(16*time.Millisecond, r.win.Frame)
		time.Sleep(10 * time.Millisecond)
	}
	top := float32(tab.viewY)
	steps := func(n int) {
		t.Helper()
		wait(strconv.Itoa(n)+" steps, but "+flow(), func() bool { return strings.Count(flow(), `"type": "`)-strings.Count(flow(), `"type": "navigation"`) >= n })
	}
	r.mouse(60, top+35, pointer.ButtonPrimary) // Add one
	steps(3)
	r.mouse(60, top+85, pointer.ButtonPrimary) // the name
	steps(4)
	for _, c := range "Ada" {
		r.router.Queue(key.EditEvent{Text: string(c)})
		r.run()
	}
	steps(5)
	r.mouse(60, top+135, pointer.ButtonPrimary) // I agree
	steps(7)
	r.mouse(60, top+235, pointer.ButtonPrimary) // Inside
	steps(8)
	r.mouse(60, top+310, pointer.ButtonPrimary) // the second page
	wait("second page", func() bool { return tab.web.page != nil && tab.web.page.Title == "Second" })
	wait("title of the second page", func() bool { return strings.Contains(flow(), `"Second"`) })
	r.mouse(60, top+35, pointer.ButtonPrimary) // Done
	steps(10)
	did := r.eval(`sessionStorage.did`)
	press("End recording")
	r.toolsSay("Replay")
	shot(t, r.win, "tools-recorder", image.Pt(1264, 892))
	recorded := strings.ReplaceAll(flow(), srv.URL, "http://local")
	if dir := os.Getenv("GOMIUM_SHOTS"); dir != "" {
		_ = os.WriteFile(filepath.Join(dir, "recorded.json"), []byte(recorded), 0o600)
		_ = os.WriteFile(filepath.Join(dir, "recorded.did"), []byte(did), 0o600)
	}
	// Chromium's own of the same: the size is that of the window there, and the title has
	// the time.
	var lines []string
	for _, l := range strings.Split(recorded, "\n") {
		if !strings.Contains(l, `"width"`) && !strings.Contains(l, `"height"`) && !strings.Contains(l, `"title": "Recording`) {
			lines = append(lines, l)
		}
	}
	want, err := os.ReadFile(filepath.Join("testdata", "recorder", "chromium162.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(lines, "\n"), strings.TrimSpace(strings.ReplaceAll(string(want), "\r\n", "\n")); got != want {
		t.Errorf("it has recorded\n%s, not\n%s", got, want)
	}
	r.do(`sessionStorage.did = ""`)
	press("Replay")
	wait("end of the replay", func() bool {
		return tab.web.page != nil && strings.Contains(r.eval(`String(sessionStorage.did)`), "done;")
	})
	r.toolsSay("Normal speed") // while it plays there is "Cancel replay"
	shot(t, r.win, "tools-replayed", image.Pt(1264, 892))
	// The click on the label has a second one on the checkbox, and both are recorded.
	// It has begun with a history of its own.
	if n := r.eval(`history.length`); n != "3" {
		t.Errorf("the history has %s entries after the replay", n)
	}
	if again, want := r.eval(`sessionStorage.did`), strings.Replace(did, "agree true;", "agree true;agree false;", 1); again != want {
		t.Errorf("the replay did\n%s, not\n%s", again, want)
	}
}
