package gomiumgio

import (
	"encoding/json"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
