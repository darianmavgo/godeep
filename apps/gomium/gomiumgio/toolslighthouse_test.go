package gomiumgio

import (
	"encoding/json"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// The Lighthouse panel makes its report on a local page, with the scores that Chromium
// 162 gives it for the same page.
func TestToolsLighthouse(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("testdata", "lighthouse", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/a.js" {
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = io.WriteString(w, read("a.js"))
			return
		}
		w.Header().Set("Content-Type", "text/html") // robots.txt and the pictures too
		_, _ = io.WriteString(w, read("index.html"))
	}))
	defer srv.Close()
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/")
	r.press(key.NameF12, 0)
	r.toolsSay("Elements", "Styles")
	tools := r.win.tab().tools
	tools.front.Show("lighthouse")
	r.toolsSay("Analyze page load")
	run := func(script string) string {
		s, _, err := tools.tab.WebPage().Runtime.EvalText(script, "test")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	run(read("hook.js"))
	report, pressed := "", time.Time{}
	for end := time.Now().Add(90 * time.Second); report == ""; time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			shot(t, r.win, "tools-lighthouse-failed", image.Pt(1264, 892))
			t.Fatalf("no report in\n%s", r.toolsSay(""))
		}
		if time.Since(pressed) > 2*time.Second && !strings.Contains(r.toolsSay(""), "Auditing") {
			pressed = time.Now()
			run(`(() => { const find = (n) => { if (n.shadowRoot) { const r = find(n.shadowRoot); if (r) return r; }
				if (n.tagName === "DEVTOOLS-BUTTON" && n.textContent.trim().startsWith("Analyze page load")) return n;
				for (const c of n.children || []) { const r = find(c); if (r) return r; } return null; };
				find(document.body)?.click(); return ""; })()`)
		}
		r.frame(16*time.Millisecond, r.win.Frame)
		report = run(`self.result?.lhr ? JSON.stringify(self.result.lhr) : ""`)
	}
	r.toolsSay("Save as JSON")
	shot(t, r.win, "tools-lighthouse", image.Pt(1264, 892))
	if dir := os.Getenv("GOMIUM_SHOTS"); dir != "" {
		_ = os.WriteFile(filepath.Join(dir, "lighthouse.json"), []byte(report), 0o600)
	}
	var got struct {
		Categories map[string]struct{ Score float64 }
		Audits     map[string]struct {
			Mode  string `json:"scoreDisplayMode"`
			Error string `json:"errorMessage"`
			Score *float64
		}
	}
	if err := json.Unmarshal([]byte(report), &got); err != nil {
		t.Fatal(err)
	}
	// How fast the page is depends on how busy the machine is.
	for name, want := range map[string]float64{"accessibility": 0.66, "best-practices": 0.96, "seo": 0.75} {
		if s := got.Categories[name].Score; s != want {
			t.Errorf("%s has %v, not %v", name, s, want)
		}
	}
	for name, a := range got.Audits {
		if a.Mode == "error" {
			t.Errorf("%s: %s", name, a.Error)
		}
	}
	if a := got.Audits["bf-cache"]; a.Score == nil || *a.Score != 1 {
		t.Errorf("the page isn't kept for Back: %+v", a)
	}
}

// TestLighthouseBeside runs Lighthouse on the saved page of the folder GOMIUM_SAVED in the
// tools of Gomium and of the Chromium that DEVTOOLS_CHROMIUM names, and writes both reports
// to GOMIUM_SHOTS. It fails where an audit that doesn't measure time comes out different.
func TestLighthouseBeside(t *testing.T) {
	saved, chromium, dir := os.Getenv("GOMIUM_SAVED"), os.Getenv("DEVTOOLS_CHROMIUM"), os.Getenv("GOMIUM_SHOTS")
	if saved == "" || chromium == "" || dir == "" {
		t.Skip("GOMIUM_SAVED, DEVTOOLS_CHROMIUM or GOMIUM_SHOTS isn't set")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Path
		if name == "/" {
			name = "/index.html"
		}
		b, err := os.ReadFile(filepath.Join(saved, filepath.FromSlash(name)))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if name == "/index.html" { // the tools' driver waits for it
			b = append(b, "<script>var bench = () => 0;</script>"...)
		}
		w.Header().Set("Content-Type", savedType(name))
		_, _ = w.Write(b)
	}))
	defer srv.Close()
	hook, err := os.ReadFile("testdata/lighthouse/hook.js")
	if err != nil {
		t.Fatal(err)
	}
	report := func(b networkBrowser, name string) (audits map[string]lighthouseAudit, scores map[string]float64) {
		b.inTools("(async () => { " + networkUse + "; return 1 })()")
		b.inTools(strings.TrimSuffix(strings.TrimSpace(string(hook)), ";"))
		b.inTools(`use.UI.ViewManager.ViewManager.instance().showView("lighthouse").then(() => 1)`)
		text, last, start := "", "", time.Now()
		for pressed := (time.Time{}); text == ""; b.inTools("use.sleep(250).then(() => 1)") { // which goes on meanwhile
			if time.Since(start) > 3*time.Minute {
				t.Fatalf("%s: no report: %s", name, b.inTools(`use.text(document.body).slice(0, 1200) + " ||| " + self.said.slice(-6).map((s) => s.slice(0, 300)).join("\n")`))
			}
			if time.Since(pressed) > 5*time.Second && b.inTools(`!!use.all(".lighthouse-status, .lighthouse-dialog").length || /Auditing|Cancel/.test(use.text(document.body))`) != "true" {
				if b.inTools(`(() => { const e = use.all("devtools-button").find((e) => e.textContent.trim().startsWith("Analyze page load") && !e.disabled); e?.click(); return !!e; })()`) == "true" {
					t.Log(name, " is asked after ", time.Since(start).Round(time.Millisecond))
					pressed = time.Now()
				}
			}
			if s := b.inTools(`(use.text(use.all(".lighthouse-status")[0] ?? document.createElement("i")) || "no status").slice(0, 120) + " " + self.said.length`); strings.TrimRight(s, "0123456789\"") != strings.TrimRight(last, "0123456789\"") {
				t.Log(name, " ", time.Since(start).Round(100*time.Millisecond), " ", s)
				last = s
			}
			_ = json.Unmarshal([]byte(b.inTools(`self.result?.lhr ? JSON.stringify(self.result.lhr) : ""`)), &text)
		}
		t.Logf("%s: %v", name, time.Since(start).Round(time.Second))
		text = strings.ReplaceAll(text, srv.URL, "SITE")
		if err := os.WriteFile(filepath.Join(dir, "lighthouse-"+name+".json"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		var v struct {
			Categories map[string]struct{ Score float64 }
			Audits     map[string]lighthouseAudit
		}
		if err := json.Unmarshal([]byte(text), &v); err != nil {
			t.Fatal(err)
		}
		scores = map[string]float64{}
		for k, c := range v.Categories {
			scores[k] = c.Score
		}
		return v.Audits, scores
	}
	c := openChromiumTools(t, chromium, srv.URL+"/")
	c.open()
	want, wantScores := report(c, "chromium")
	g := &gomiumTools{t: t, r: openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/")}
	g.open()
	got, scores := report(g, "gomium")
	t.Log("Chromium ", wantScores, " Gomium ", scores)
	for name, w := range want {
		a, ok := got[name]
		if a.Mode == "numeric" || a.Mode == "metricSavings" {
			w.Score, a.Score = nil, nil // how fast it was
		}
		if g, w := a.String(), w.String(); !ok || g != w {
			t.Errorf("%s:\n  Gomium   %s\n  Chromium %s", name, g, w)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("only in Gomium: %s", name)
		}
	}
}

type lighthouseAudit struct {
	Mode    string   `json:"scoreDisplayMode"`
	Error   string   `json:"errorMessage"`
	Score   *float64 `json:"score"`
	Display string   `json:"displayValue"`
	Details struct {
		Items json.RawMessage
	}
}

func (a lighthouseAudit) String() string {
	s := a.Mode + " " + a.Error + " "
	if a.Score != nil {
		s += strconv.FormatFloat(*a.Score, 'f', 2, 64)
	}
	var items []json.RawMessage
	if json.Unmarshal(a.Details.Items, &items) != nil {
		return s
	}
	return s + " " + strconv.Itoa(len(items)) + " items"
}
