package devtools

import (
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/content"
)

// TestLighthouse has the Lighthouse panel make its report on a local page.
func TestLighthouse(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("testdata", "lighthouse", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/a.js" {
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = io.WriteString(w, read("a.js"))
			return
		}
		w.Header().Set("Content-Type", "text/html") // robots.txt and the pictures too
		_, _ = io.WriteString(w, read("index.html"))
	}))
	defer s.Close()
	b := newTab(t, s.URL+"/")
	f, err := Open(t.Context(), content.Options{ViewportWidth: 1200, ViewportHeight: 700, Fetcher: b.fetcher, AsyncImages: true}, b, Window{}, "lighthouse")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b.shown = f.Session.Shows
	run := func(script string) string {
		s, _, err := f.Page.Runtime.EvalText(script, "test")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	last, drawn := "", image.NewNRGBA(image.Rect(0, 0, 800, 600))
	until := func(what string, done func() bool, limit time.Duration) {
		t.Helper()
		for end := time.Now().Add(limit); !done(); time.Sleep(2 * time.Millisecond) {
			if time.Now().After(end) {
				if dir := os.Getenv("DEVTOOLS_SHOTS"); dir != "" {
					_ = os.WriteFile(filepath.Join(dir, "lighthouse.said"), []byte(run(`globalThis.said?.join("\n") || ""`)), 0o600)
				}
				shot(t, f.Page, "lighthouse-failed")
				for _, c := range f.Page.ConsoleSnapshot() {
					t.Log(c.Level + ": " + c.Text)
				}
				t.Fatalf("no %s in\n%s", what, run(deepText))
			}
			b.tick()
			b.page.RenderViewport(drawn, 1, nil) // Lighthouse waits for the first paint
			f.Page.Tick()
			if s := run(deepText); s != last {
				if i := strings.Index(s, "Auditing"); i >= 0 {
					t.Log(time.Now().Format("05.000 "), strings.ReplaceAll(s[i:], "\n", " "))
				}
				last = s
			}
		}
	}
	until("panel", func() bool { return strings.Contains(last, "Analyze page load") }, 20*time.Second)
	run(read("hook.js"))
	until("start", func() bool {
		return strings.Contains(last, "Auditing") || run(`(() => { const find = (n) => { if (n.shadowRoot) { const r = find(n.shadowRoot); if (r) return r; }
		if (n.tagName === "DEVTOOLS-BUTTON" && n.textContent.trim().startsWith("Analyze page load")) return n;
		for (const c of n.children || []) { const r = find(c); if (r) return r; } return null; };
		const b = find(document.body); if (!b) return "gone"; if (b.disabled) return "disabled"; globalThis.tried = (globalThis.tried || 0) + 1; if (tried % 200 === 1) b.click(); return "pressed" })()`) == ""
	}, 15*time.Second)
	until("report", func() bool { return strings.Contains(last, "Save as JSON") }, 90*time.Second)
	if dir := os.Getenv("DEVTOOLS_SHOTS"); dir != "" {
		_ = os.WriteFile(filepath.Join(dir, "lighthouse.said"), []byte(run(`self.said.join("\n")`)), 0o600)
		_ = os.WriteFile(filepath.Join(dir, "lighthouse.json"), []byte(run(`JSON.stringify(self.result?.lhr || self.result, null, 1)`)), 0o600)
	}
	shot(t, f.Page, "lighthouse")
}
