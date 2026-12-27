package gomiumgio

import (
	"context"
	"fmt"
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

// recorderRig is a window with the Recorder panel beside a page of testdata/recorder.
type recorderRig struct {
	*settingsRig
	at, dir string
	tab     *Tab
	tools   *toolsView
	top     float32 // of the page in the window
}

// recorder begins to record what is done on the page of a folder.
func recorder(t *testing.T, folder string) *recorderRig {
	t.Helper()
	dir := filepath.Join("testdata", "recorder", folder)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := map[string]string{"/": "index.html", "/frame": "frame.html", "/two": "two.html"}[r.URL.Path]
		if name == "" {
			http.NotFound(w, r)
			return
		}
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write(b)
	}))
	t.Cleanup(srv.Close)
	r := &recorderRig{settingsRig: openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/"), at: srv.URL, dir: dir}
	r.press(key.NameF12, 0)
	r.toolsSay("Elements", "Styles")
	r.tab = r.win.tab()
	r.tools = r.tab.tools
	r.tools.front.Show("chrome-recorder")
	r.push("Create recording")
	r.toolsSay("Start recording")
	r.run1(`import("./panels/recorder/recorder.js").then((m) => { globalThis.recorder = m; }, (e) => { console.error(String(e)); }); globalThis.recorder = null; ""`)
	r.wait("module", func() bool { return r.run1(`String(!!globalThis.recorder)`) == "true" })
	r.push("Start recording")
	r.wait("recording", func() bool { return strings.Contains(r.flow(), `"navigate"`) })
	r.pause(30)
	r.top = float32(r.tab.viewY)
	return r
}

// run1 runs a script in the page of the tools.
func (r *recorderRig) run1(script string) string {
	r.t.Helper()
	s, _, err := r.tools.tab.WebPage().Runtime.EvalText(script, "test")
	if err != nil {
		r.t.Fatal(err)
	}
	return s
}

func (r *recorderRig) wait(what string, done func() bool) {
	r.t.Helper()
	for end := time.Now().Add(30 * time.Second); !done(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			shot(r.t, r.win, "tools-recorder-failed", image.Pt(1264, 892))
			for _, c := range r.tools.tab.WebPage().ConsoleSnapshot() {
				if c.Level == "error" {
					r.t.Log(c.Text)
				}
			}
			r.t.Fatalf("no %s in %s", what, r.run1(toolsText))
		}
		r.frame(16*time.Millisecond, r.win.Frame)
	}
}

func (r *recorderRig) pause(frames int) {
	for range frames {
		r.frame(16*time.Millisecond, r.win.Frame)
		time.Sleep(10 * time.Millisecond)
	}
}

// push presses a button of the panel.
func (r *recorderRig) push(what string) {
	r.t.Helper()
	r.wait(what, func() bool {
		return r.run1(`(() => { const find = (n) => { if (n.shadowRoot) { const r = find(n.shadowRoot); if (r) return r; }
			if (/^(DEVTOOLS-)?BUTTON$/.test(n.tagName) && (n.textContent.trim() === `+strconv.Quote(what)+` || n.title === `+strconv.Quote(what)+`)) return n;
			for (const c of n.children || []) { const r = find(c); if (r) return r; } return null; };
			const n = find(document.body); if (!n || n.disabled) return ""; n.click(); return "clicked"; })()`) == "clicked"
	})
}

func (r *recorderRig) flow() string {
	return r.run1(`JSON.stringify(globalThis.recorder?.RecorderPanel.RecorderPanel.instance().currentRecording?.flow, null, 1) || ""`)
}

func (r *recorderRig) steps(n int) {
	r.t.Helper()
	r.wait(strconv.Itoa(n)+" steps", func() bool {
		f := r.flow()
		return strings.Count(f, `"type": "`)-strings.Count(f, `"type": "navigation"`) >= n
	})
}

// ends stops the recording and compares it with Chromium's own of the same: the size is that
// of the window there, and the title has the time.
func (r *recorderRig) ends() {
	r.t.Helper()
	r.push("End recording")
	r.toolsSay("Replay")
	recorded := strings.ReplaceAll(r.flow(), r.at, "http://local")
	if dir := os.Getenv("GOMIUM_SHOTS"); dir != "" {
		_ = os.WriteFile(filepath.Join(dir, "recorded.json"), []byte(recorded), 0o600)
	}
	var lines []string
	for _, l := range strings.Split(recorded, "\n") {
		if !strings.Contains(l, `"width"`) && !strings.Contains(l, `"height"`) && !strings.Contains(l, `"title": "Recording`) {
			lines = append(lines, l)
		}
	}
	want, err := os.ReadFile(filepath.Join(r.dir, "chromium162.json"))
	if err != nil {
		r.t.Fatal(err)
	}
	if got, want := strings.Join(lines, "\n"), strings.TrimSpace(strings.ReplaceAll(string(want), "\r\n", "\n")); got != want {
		r.t.Errorf("it has recorded\n%s, not\n%s", got, want)
	}
}

// exports compares the files that the recording is exported to with Chromium's own.
func (r *recorderRig) exports() {
	r.t.Helper()
	var asked string
	files := make(chan string, 1)
	r.tab.opt.SaveAs = func(_ context.Context, path string) (string, error) {
		if asked = filepath.Base(path); strings.HasSuffix(path, "no.json") {
			files <- ""
			return "", nil
		}
		return filepath.Join(r.t.TempDir(), asked), nil
	}
	r.tab.opt.WriteFile = func(_ context.Context, _ string, data []byte, _ bool) error {
		files <- string(data)
		return nil
	}
	export := func(what string) (data string) {
		r.push("Export recording")
		r.wait(what, func() bool {
			return r.run1(`(() => { const find = (n) => { if (n.shadowRoot) { const r = find(n.shadowRoot); if (r) return r; }
				if (n.tagName === "DEVTOOLS-MENU-ITEM" && n.textContent.trim() === `+strconv.Quote(what)+`) return n;
				for (const c of n.children || []) { const r = find(c); if (r) return r; } return null; };
				const n = find(document.body); if (!n) return ""; n.click(); return "clicked"; })()`) == "clicked"
		})
		r.wait("file", func() bool {
			select {
			case data = <-files:
				return true
			default:
				return false
			}
		})
		return data
	}
	for i, what := range []string{"JSON", "@puppeteer/replay", "Puppeteer", "Puppeteer (for Firefox)", "Puppeteer (including Lighthouse analysis)"} {
		data := export(what)
		if !strings.HasPrefix(asked, "Recording ") || !strings.HasSuffix(asked, map[bool]string{true: ".json", false: ".js"}[i == 0]) || strings.ContainsAny(asked, "/:") {
			r.t.Errorf("%s is to be saved as %q", what, asked)
		}
		var lines []string
		for l := range strings.Lines(strings.ReplaceAll(data, r.at, "http://local")) {
			if !strings.Contains(l, "width") && !strings.Contains(l, "height") && !strings.Contains(l, "Recording 1") {
				lines = append(lines, l)
			}
		}
		want, err := os.ReadFile(filepath.Join(r.dir, "export"+strconv.Itoa(i+1)+".txt"))
		if err != nil {
			r.t.Fatal(err)
		}
		if got, want := strings.TrimSpace(strings.Join(lines, "")), strings.TrimSpace(strings.ReplaceAll(string(want), "\r\n", "\n")); got != want {
			r.t.Errorf("%s:\n%s, not\n%s", what, got, want)
		}
	}
	// Who changes their mind has no file, and no error.
	r.run1(`globalThis.failed = ""; addEventListener("unhandledrejection", (e) => { failed = String(e.reason); });
		showSaveFilePicker({ suggestedName: "no.json" }).then((h) => h.createWritable()).then(async (w) => { await w.write("a"); await w.close(); }).catch((e) => { globalThis.no = e.name; }); ""`)
	r.wait("end of the dialog", func() bool { return r.run1(`String(globalThis.no)`) == "AbortError" })
	<-files
}

// The Recorder panel records what is done on a page and does it again.
func TestToolsRecorder(t *testing.T) {
	r := recorder(t, "")
	tab, top := r.tab, r.top
	r.mouse(60, top+35, pointer.ButtonPrimary) // Add one
	r.steps(3)
	r.mouse(60, top+85, pointer.ButtonPrimary) // the name
	r.steps(4)
	for _, c := range "Ada" {
		r.router.Queue(key.EditEvent{Text: string(c)})
		r.run()
	}
	r.steps(5)
	r.mouse(60, top+135, pointer.ButtonPrimary) // I agree
	r.steps(7)
	r.mouse(60, top+235, pointer.ButtonPrimary) // Inside
	r.steps(8)
	r.mouse(60, top+310, pointer.ButtonPrimary) // the second page
	r.wait("second page", func() bool { return tab.web.page != nil && tab.web.page.Title == "Second" })
	r.wait("title of the second page", func() bool { return strings.Contains(r.flow(), `"Second"`) })
	r.mouse(60, top+35, pointer.ButtonPrimary) // Done
	r.steps(10)
	did := r.eval(`sessionStorage.did`)
	r.ends()
	shot(t, r.win, "tools-recorder", image.Pt(1264, 892))
	r.do(`sessionStorage.did = ""`)
	r.push("Replay")
	r.wait("end of the replay", func() bool {
		return tab.web.page != nil && strings.Contains(r.eval(`String(sessionStorage.did)`), "done;")
	})
	r.toolsSay("Normal speed") // while it plays there is "Cancel replay"
	shot(t, r.win, "tools-replayed", image.Pt(1264, 892))
	// It has begun with a history of its own.
	if n := r.eval(`history.length`); n != "3" {
		t.Errorf("the history has %s entries after the replay", n)
	}
	// The click on the label has a second one on the checkbox, and both are recorded.
	if again, want := r.eval(`sessionStorage.did`), strings.Replace(did, "agree true;", "agree true;agree false;", 1); again != want {
		t.Errorf("the replay did\n%s, not\n%s", again, want)
	}
}

// It knows double clicks, other buttons, keys, what is in shadow trees, and the windows that
// the page opens.
func TestToolsRecorderMore(t *testing.T) {
	r := recorder(t, "more")
	top := r.top
	r.pointer(pointer.Move, 60, top+35, 0)
	for range 2 {
		r.pointer(pointer.Press, 60, top+35, pointer.ButtonPrimary)
		r.pointer(pointer.Release, 60, top+35, 0)
	}
	r.pause(30)
	r.steps(3)
	r.mouse(30, top+80, pointer.ButtonPrimary) // in the shadow tree
	r.steps(4)
	r.mouse(60, top+130, pointer.ButtonPrimary) // the field
	r.steps(5)
	press := func(name key.Name) {
		r.router.Queue(key.Event{Name: name, State: key.Press}, key.Event{Name: name, State: key.Release})
		r.pause(20)
	}
	r.router.Queue(key.Event{Name: "Q", State: key.Press}, key.EditEvent{Text: "q"}, key.Event{Name: "Q", State: key.Release})
	r.steps(6)
	press(key.NameReturn)
	r.steps(8)
	r.mouse(60, top+185, pointer.ButtonSecondary)
	r.steps(9)
	r.mouse(60, top+130, pointer.ButtonPrimary)
	r.steps(10)
	press(key.NameTab)
	press(key.NameDownArrow)
	r.steps(13)
	r.run1(`globalThis.with = 0; addEventListener("recorderAttachedToTarget", () => globalThis.with++); ""`)
	r.mouse(60, top+285, pointer.ButtonPrimary) // the window
	r.wait("window", func() bool {
		return r.win.tab() != r.tab && r.win.tab().web.page != nil && r.win.tab().web.page.Title == "Second"
	})
	r.wait("session with the window", func() bool { return r.run1(`String(globalThis.with)`) == "1" })
	r.mouse(60, float32(r.win.tab().viewY)+35, pointer.ButtonPrimary) // Done
	r.pause(30)
	r.win.setCur(0)
	r.steps(15)
	did := r.eval(`localStorage.did`)
	if want := "click 1;click 2;double;inner;up q;sent q;up Enter;aux 2;menu;size m;open;done;"; did != want {
		t.Errorf("the page has heard\n%s, not\n%s", did, want)
	}
	r.ends()
	shot(t, r.win, "tools-recorder-more", image.Pt(1264, 892))
	r.exports()
	r.do(`localStorage.did = ""`)
	r.push("Replay")
	r.wait("end of the replay", func() bool {
		return r.tab.web.page != nil && strings.Contains(r.eval(`String(localStorage.did)`), "done;")
	})
	r.toolsSay("Normal speed")
	if again := r.eval(`localStorage.did`); again != did {
		t.Errorf("the replay did\n%s, not\n%s", again, did)
	}
	// The Application panel has the windows that a frame has opened, and marks those that close.
	opened := func() string {
		return r.run1(`(() => { const rows = []; const find = (n) => { if (n.tagName === "LI") rows.push(n); if (n.shadowRoot) find(n.shadowRoot); for (const c of n.children || []) find(c); }; find(document.body);
			for (const n of rows) if (/^(top|Opened windows)$/.test(n.textContent.trim()) && n.getAttribute("aria-expanded") === "false") n.dispatchEvent(new MouseEvent("dblclick", { bubbles: true, cancelable: true }));
			const l = rows.map((n) => n.textContent.trim() + (n.classList.contains("window-closed") ? " closed" : "")); return l.slice(l.indexOf("top")).join(); })()`)
	}
	r.tools.front.Show("resources")
	r.wait("opened windows", func() bool { return strings.HasPrefix(opened(), "top,Opened windows,Second,Second") })
	shot(t, r.win, "tools-opened", image.Pt(1264, 892))
	r.win.closeTab(1)
	r.wait("a closed one", func() bool { return strings.Count(opened(), "Second closed") == 1 })
}

// With "Force touch" of the Sensors panel it records taps (the device toolbar goes when a recording
// begins, as in Chromium), and the slow replay waits between the steps.
func TestToolsRecorderTouch(t *testing.T) {
	r := recorder(t, "touch")
	r.run1(`Promise.all([import("./core/common/common.js"), import("./core/sdk/sdk.js")]).then(([c, s]) => { c.Settings.Settings.instance().resolve(s.SDKSettings.touchSettingDescriptor).set("force"); }); ""`)
	r.wait("touch screen", func() bool { return r.eval(`String(navigator.maxTouchPoints)`) == "1" })
	tap := func(x, y float64) {
		k := r.tab.web.cacheScale
		r.mouse(float32(r.tab.viewX)+float32(x*k), float32(r.tab.viewY)+float32(y*k), pointer.ButtonPrimary)
		r.pause(10)
	}
	tap(60, 40)
	r.steps(3)
	tap(60, 100)
	r.steps(4)
	tap(60, 160)
	r.steps(5)
	r.router.Queue(key.Event{Name: "A", State: key.Press}, key.EditEvent{Text: "a"}, key.Event{Name: "A", State: key.Release})
	r.steps(6)
	tap(60, 220)
	r.steps(7)
	const taps = "pointerdown one touch 0;touchstart one 1 0;touchend one 0 0;mousedown one 1;click one touch 1;" +
		"pointerdown two touch 0;touchstart two 1 0;touchend two 0 0;mousedown two 1;click two touch 1;" +
		"pointerdown name touch 0;touchstart name 1 0;touchend name 0 0;mousedown name 1;click name touch 1;up a;" +
		"pointerdown last touch 0;touchstart last 1 0;touchend last 0 0;mousedown last 1;click last touch 1;done;"
	if did := r.eval(`localStorage.did`); did != taps {
		t.Errorf("the page has heard\n%s, not\n%s", did, taps)
	}
	r.ends()
	shot(t, r.win, "tools-recorder-touch", image.Pt(1264, 892))
	r.do(`localStorage.did = ""; localStorage.gaps = ""`)
	r.wait("speed", func() bool {
		return r.run1(`(() => { const find = (n) => { if (n.shadowRoot) { const r = find(n.shadowRoot); if (r) return r; }
			if (n.tagName === "SELECT" && [...n.options].some((o) => o.value === "slow")) return n;
			for (const c of n.children || []) { const r = find(c); if (r) return r; } return null; };
			const n = find(document.body); if (!n) return ""; n.value = "slow"; n.dispatchEvent(new Event("change", { bubbles: true })); return "set"; })()`) == "set"
	})
	r.toolsSay("Slow speed")
	r.run1(`Promise.all([import("./core/common/common.js"), import("./core/sdk/sdk.js")]).then(([c, s]) => { c.Settings.Settings.instance().resolve(s.SDKSettings.touchSettingDescriptor).set("none"); }); ""`)
	r.wait("no touch screen", func() bool { return r.eval(`String(navigator.maxTouchPoints)`) == "0" })
	r.push("Replay")
	r.wait("end of the replay", func() bool {
		return r.tab.web.page != nil && strings.Contains(r.eval(`String(localStorage.did)`), "done;")
	})
	// Chromium's replay has a mouse for what was tapped.
	const again = "pointerdown one mouse 0;mousedown one 1;click one mouse 1;pointerdown two mouse 0;mousedown two 1;click two mouse 1;" +
		"pointerdown name mouse 0;mousedown name 1;click name mouse 1;up a;pointerdown last mouse 0;mousedown last 1;click last mouse 1;done;"
	if did := r.eval(`localStorage.did`); did != again {
		t.Errorf("the replay did\n%s, not\n%s", did, again)
	}
	// Half a second for each step, in tenths. Chromium has 0 6 6 11.
	var gaps [4]int
	if _, err := fmt.Sscan(r.eval(`localStorage.gaps`), &gaps[0], &gaps[1], &gaps[2], &gaps[3]); err != nil {
		t.Fatal(err)
	}
	if gaps[1] < 5 || gaps[2] < 5 || gaps[3] < 10 {
		t.Errorf("between the steps there is %v", gaps)
	}
}
